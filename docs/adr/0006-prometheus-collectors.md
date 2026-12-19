# 0006. Сторонние коллекторы Prometheus в `/metrics`

Статус: принято · 2026-12-19

Согласовано с сессией `go-platform-template`. План — [2026-12-19-otelx-prometheus-collectors](../superpowers/plans/2026-12-19-otelx-prometheus-collectors.md).

## Контекст

- `otelx` при `OTEL_METRICS_EXPORTER=prometheus` (умолчание) создаёт собственный `prometheus.Registry` с экспортёром OTel и `process_*`. Реестр наружу не отдаётся, `prometheus.DefaultRegisterer` не используется (соглашения платформы, «Наблюдаемость» и «Глобальное состояние»). Метрику можно завести только через OTel `Meter`.
- Библиотеки, которые пишут метрики через `client_golang`, подключить некуда. Одни отдают `prometheus.Collector`, другие принимают `prometheus.Registerer`. Сервис со своими метриками `client_golang` при переезде на платформу должен был переписать их все сразу.

Проверено по исходникам `exporters/prometheus` v0.70.0, `client_golang` v1.25.0 и опытом:

- Коллектор экспортёра OTel непроверяемый: `Describe` ничего не отдаёт. `Register` стороннего коллектора с тем же именем, что у метрики OTel, проходит без ошибки, конфликт виден только при сборе.
- `prometheus.Gatherers{a, b}.Gather()` при совпадении имён оставляет семейство первого источника, второе отбрасывает и возвращает ошибку с именем: `gathered metric family jobs_total has help "third" but should have ""`.
- Инструменты OTel модули и сервис создают после `Setup`. В момент `Setup` известны только runtime-метрики OTel, `process_*` и `target_info`.
- `Registry.Gather` перехватывает панику в `Collect` (`safeCollect`) и превращает её в ошибку сбора. `Registry.Register` вызывает `Describe` в отдельной горутине, поэтому паника там роняет процесс, и снаружи её не перехватить.
- `collectors.NewGoCollector()` (29 семейств: `go_goroutines`, `go_memstats_*` и др.) по имени не пересекается с runtime-метриками OTel (`go_goroutine_count`, `go_memory_*` и др.). `collectors.NewProcessCollector` совпадает с `process_*` `otelx`. `collectors.NewDBStatsCollector` отдаёт `go_sql_*`.
- Экспортёр OTel не добавляет метки ресурса к сторонним метрикам: они в своих реестрах. Метка `service_name` сторонней метрики отдаётся как есть (тест `TestPrometheusCollectorsExposed`).

## Решения

### 1. Две опции `Setup`

```go
func WithPrometheusCollectors(cs ...prometheus.Collector) Option
func WithPrometheusGatherer(g prometheus.Gatherer) Option
```

- Несколько вызовов складываются по порядку, `nil` равен отсутствию опции.
- `WithPrometheusCollectors` — частый случай: библиотека отдаёт коллектор, лишний реестр сервису не нужен. Каждый коллектор регистрируется в своём внутреннем реестре `otelx`, поэтому конфликт между коллекторами находит общая проверка имён и называет метрику. Ошибку `Register` (несогласованные `Desc` внутри коллектора) `Setup` возвращает.
- `WithPrometheusGatherer` — библиотеки, которые принимают `Registerer`, и переезд целиком: реестр сервиса передаётся одной строкой. Сюда же — коллектор, которому не доверяют: `Register` вызывает сервис.

```go
reg := prometheus.NewRegistry() // реестр сервиса, не глобальный
queue := queuelib.New(queuelib.WithRegisterer(reg))
tel, err := otelx.Setup(ctx, cfg.OTel, info, otelx.WithPrometheusGatherer(reg))
```

Отвергнуто:

- Только `Gatherer`: частый случай «есть коллектор» требовал бы от сервиса лишнего реестра.
- Только `Collector`: библиотеку с `Registerer` пришлось бы подключать через собственную обёртку реестра в коллектор (вне задания).
- Отдать реестр `otelx` наружу: нарушает соглашения и смешивает чужие метрики с реестром экспортёра.

### 2. Выдача `/metrics`

Обработчик собирает источники по порядку: реестр `otelx`, внутренние реестры коллекторов, gatherer'ы сервиса. Режим — `promhttp.ContinueOnError`, как раньше. Метрики OTel и `process_*` идут первыми и при конфликте выигрывают. Имена и метки сторонних метрик не переводятся и не получают префиксов.

Ошибка стороннего источника при сборе не ломает выдачу. Исправные метрики отдаются, причина уходит в лог ошибок `otelx` с ограничением частоты (как ошибки экспорта, ADR 0002), счётчик — `promhttp_metric_handler_errors_total`. Паника в `Collect` перехвачена `client_golang`. Паника в `Gather` стороннего `Gatherer` перехвачена `recover` вокруг вызова в `otelx` и становится ошибкой этого источника.

### 3. Конфликт имён

- **В `Setup`:** после запуска runtime-метрик `otelx` один раз собирает каждый источник и сравнивает имена семейств. Совпадение — ошибка `Setup`: `otelx: prometheus metric "legacy_jobs_total" from WithPrometheusGatherer #1 conflicts with WithPrometheusCollectors #1`. Это касается двух сторонних источников, а также стороннего источника с `process_*`, runtime-метриками OTel или `target_info`. Если в источнике сервиса нашёлся `process_*`, ошибка подсказывает убрать `collectors.NewProcessCollector`. Если нашёлся `promhttp_metric_handler_errors_total`, она подсказывает не передавать реестр в `promhttp.HandlerOpts.Registry`. Ошибки и паники сбора в этот момент `Setup` не роняют (сбой может быть временным), они уходят в лог.
- **После `Setup`:** инструмент OTel, созданный позже, может совпасть по имени со сторонней метрикой. Типичный случай переезда: `jobs` в OTel и `jobs_total` в `client_golang` одновременно. Ошибкой `Setup` это не поймать: таких инструментов в момент `Setup` ещё нет. При сборе выигрывает метрика OTel, сторонняя отбрасывается, а ошибка с именем метрики уходит в лог с ограничением частоты. Молчаливой потери и паники нет.

Отвергнуто:

- Проверять при каждом сборе и отвечать 500: одна метрика ломала бы весь `/metrics`.
- Обёртка `Meter`, которая проверяет имена при создании инструмента: это собственная обёртка над OTel, вне задания, и в ней пришлось бы повторять перевод имён OTel → Prometheus.
- Зарезервировать за `otelx` префиксы `go_` и `process_`. Под `go_` есть законные сторонние метрики (`go_sql_*` из `collectors.NewDBStatsCollector`). Кроме того, `GoCollector` в реестре сервиса на время переезда держит старые имена для дашбордов (`go_goroutines`, `go_memstats_*`), и запрет ломал бы их в день переезда. Дубль под другими именами временный и описан в README. Правило одно — совпадение имён.

### 4. Без обработчика Prometheus (`otlp`, `none`, `OTEL_SDK_DISABLED`)

`Setup` пишет одно предупреждение `otelx: prometheus collectors ignored: no Prometheus metrics handler` с полями `metrics_exporter`, `sdk_disabled` и `sources` (число источников). Источники не собираются, `MetricsHandler()` отвечает 404, как раньше. Сервис запускается, причина пропажи метрик видна в логе.

Отвергнуто:

- Ошибка `Setup`: смена `OTEL_METRICS_EXPORTER` роняла бы сервис при старте.
- Мост в OTLP (`go.opentelemetry.io/contrib/bridges/prometheus`): это новая зависимость и перевод сторонних имён в OTel, оба пункта вне задания. Мост можно добавить позже совместимо: те же опции станут для него источником.

Коллекторы и gatherer'ы `otelx` не останавливает: у них нет жизненного цикла, ими владеет библиотека или сервис.

### 5. Повторный `Setup`

Внутренние реестры создаются на каждый `Setup`. Один и тот же коллектор и реестр сервиса можно передать двум `Setup` одного процесса (тесты), паники нет. Глобальный реестр не используется.

### 6. Зависимости

Новых модулей в графе нет. `client_golang` v1.25.0 уже был прямой зависимостью. `github.com/prometheus/client_model` v0.6.3 перешёл из indirect в direct: тип `dto.MetricFamily` входит в API `prometheus.Gatherer` и нужен для `recover` вокруг `Gather` стороннего источника. Версию этого модуля ведёт `client_golang`.

## Последствия

- Изменение добавляющее: две опции, версия 0.3.0.
- README: раздел «Переезд с `client_golang` и сторонние коллекторы». Пример — `ExampleWithPrometheusGatherer`.
- Тесты (`collectors_test.go`) проверяют:
  - сторонний счётчик рядом с метриками OTel, с исходными именем и метками, включая `service_name`;
  - конфликты в `Setup`;
  - `process_*` из реестра сервиса и `GoCollector`, `go_sql_*`;
  - поздний конфликт;
  - ошибку и панику коллектора и `Gatherer`;
  - режимы `otlp`, `none` и `OTEL_SDK_DISABLED`;
  - повторный `Setup`.

  Golden-тест имён не изменился.
