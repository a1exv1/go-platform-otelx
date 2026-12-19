# otelx v0.2.0: контракт конфига и точки расширения — дизайн

Дата: 2026-12-19 · Статус: согласовано с сессией `go-platform-template` 2026-12-19

Основание: ADR 0016 и 0017 `go-platform-core` (v0.3.0), соглашения платформы («Стиль API», «Наблюдаемость»). Изменения совместимые для API; поведение меняется только у прямых читателей полей `Config` (см. «CHANGELOG»).

## Зачем

1. Контракт конфига платформы (ADR 0016 `core`): умолчания в коде, а не в тегах. `otelx.Config` пока держит их в `envDefault`, поэтому структура из файла или теста остаётся без умолчаний, а `Validate` её отвергает.
2. Сейчас `Setup` — чёрный ящик: из кода можно подменить только экспортёры (для тестов) и логгер. Сервис не может добавить свой процессор спанов или reader, задать sampler, propagator, атрибуты ресурса, не может сбросить телеметрию без остановки (задачи из ADR 0017 `core`) и не может отказаться от глобальной регистрации.
3. Критерий платформы — цена замены технологии. Остальные модули получают провайдеры опциями; `otelx` — один из способов их построить, и README показывает, как обойтись без него.

## Цели и не-цели

Цели: правило ADR 0016 для `Config` без исключений; опции из списка задания; `ForceFlush`; режим без глобальной регистрации; сценарий без `Setup` в README; полный список переменных окружения с перекрытием из кода.

Не-цели: gRPC-экспортёры и autoexport; свои переменные рядом со стандартными `OTEL_*`; чтение `OTEL_PROPAGATORS`; поле доли выборки в `Config`; изменение поведения без новых опций (кроме пустых полей `Config` после загрузки).

Анти-цели: опция, меняющая смысл стандартной переменной; второй способ задать одно и то же с неочевидным приоритетом.

## Решено

### 1. Доля выборки (согласовано с сессией template, вопрос 1)

Поля в `Config` нет. Из окружения sampler строит SDK по стандарту (`OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG`), из кода — `WithSampler`. Приоритет: `WithSampler` > окружение > встроенное «`OTEL_TRACES_EXPORTER=none` → `ParentBased(NeverSample)`». Тесты: опция важнее env; опция важнее правила для `none`; без опции поведение v0.1.0. README показывает `otelx.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(r)))` для загрузчика не из окружения. Указатель не вводится. B (поле `*float64` на `OTEL_TRACES_SAMPLER_ARG`) отклонён: другая семантика стандартной переменной; C (своё имя) — дубль стандарта.

### 2. Контракт конфига

```go
type Config struct {
	Disabled        bool   `env:"OTEL_SDK_DISABLED"`
	TracesExporter  string `env:"OTEL_TRACES_EXPORTER"`  // "" = otlp | otlp | none
	MetricsExporter string `env:"OTEL_METRICS_EXPORTER"` // "" = prometheus | prometheus | otlp | none
	Protocol        string `env:"OTEL_EXPORTER_OTLP_PROTOCOL"`
	TracesProtocol  string `env:"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"`
	MetricsProtocol string `env:"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"`
}
```

- `envDefault` уходят. Нулевое значение — умолчание: `Disabled` уже инвертирован, пустой экспортёр трейсов — `otlp`, метрик — `prometheus`. Подставляет `Setup` (внутренняя функция разрешения), `Validate` принимает `""`.
- Проверка протокола сигнала выполняется по действующему экспортёру: пустой `TracesExporter` = `otlp`, значит протокол проверяется и при пустом поле (сейчас тоже, через `envDefault`).
- `Validate` называет поле Go: `otelx: TracesExporter "jaeger": want otlp or none`, `otelx: TracesProtocol "http/json" is not supported, use http/protobuf`. Сторожевая `ErrGRPCProtocol` остаётся (`errors.Is` работает), меняется только текст вокруг неё — тексты не контракт (ADR 0016 п.9).
- Действующие значения у объекта не публикуются: `Telemetry` не отдаёт имя экспортёра. Умолчания описаны в документации `Config` (ADR 0016 п.5). Добавить геттер позже можно совместимо.
- Тест эквивалентности как в `core`: `Config` через `config.Load` (env пуст) и `Config{}` вручную дают одинаковый `Setup` и одинаковые ошибки `config.Validate`.

### 3. Переменные окружения: кто читает и чем перекрыть из кода

Исключение из правила «библиотека читает конфиг только из переданной структуры» называется явно в ADR 0005 и README: стандартные `OTEL_*` — контракт экосистемы, их читают SDK и экспортёры сами. Проверено по исходникам otel v1.48.0, `sdk/metric` v1.48.0, `otlptracehttp`/`otlpmetrichttp` v1.48.0, `exporters/prometheus` v0.70.0, `contrib/.../runtime` v0.73.0 и `otelx` v0.1.0.

| Переменная | Кто читает | Перекрытие из кода |
|---|---|---|
| `OTEL_SDK_DISABLED`, `OTEL_TRACES_EXPORTER`, `OTEL_METRICS_EXPORTER`, `OTEL_EXPORTER_OTLP_PROTOCOL`, `..._TRACES_PROTOCOL`, `..._METRICS_PROTOCOL` | `Config` (загрузчик) | поле `Config` |
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | SDK; `otelx` смотрит `OTEL_TRACES_SAMPLER` (`traces.go`) для правила `none` | `WithSampler` |
| `OTEL_SERVICE_NAME` | SDK (`resource.WithFromEnv`); `otelx` сравнивает с `SERVICE_NAME` для предупреждения (`resource.go`) | всегда перекрыта `buildinfo` |
| `OTEL_RESOURCE_ATTRIBUTES` | SDK (`resource.WithFromEnv`) | `WithResourceAttributes` (код важнее env, `service.*` из `buildinfo` важнее всего) |
| `OTEL_EXPORTER_OTLP_*` (endpoint, headers, timeout, compression, certificate, client key/cert, по сигналам; `..._METRICS_TEMPORALITY_PREFERENCE`, `..._METRICS_DEFAULT_HISTOGRAM_AGGREGATION`) | экспортёры `otlptracehttp`, `otlpmetrichttp` | `WithSpanExporter`/`WithMetricExporter` с экспортёром, собранным своими опциями |
| `OTEL_BSP_*` (schedule delay, export timeout, queue, batch size) | SDK, batch-процессор | `OTEL_TRACES_EXPORTER=none` + `WithSpanProcessor(sdktrace.NewBatchSpanProcessor(exp, ...))` |
| `OTEL_METRIC_EXPORT_INTERVAL`, `..._TIMEOUT`, `..._MAX_BATCH_SIZE` | SDK, periodic reader | `OTEL_METRICS_EXPORTER=none` + `WithMetricReader(sdkmetric.NewPeriodicReader(exp, ...))` |
| `OTEL_SPAN_*_LIMIT`, `OTEL_ATTRIBUTE_*_LIMIT`, `OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT`, `OTEL_LINK_ATTRIBUTE_COUNT_LIMIT` | SDK | **нет** (пробел 1) |
| `OTEL_METRICS_EXEMPLAR_FILTER` | SDK metric | **нет** (пробел 2) |
| `OTEL_GO_X_*` | SDK, экспортёры | **нет**, намеренно: экспериментальные флаги Go SDK |
| `OTEL_PROPAGATORS` | никто: `otelx` autoprop не использует | `WithPropagator` |

Пробелы 1 и 2 остаются на окружении (ADR 0005). Views (границы гистограмм) env не задаются; из кода — `WithView`.

### 4. Опции

Все — в `options.go`; nil-значение означает то же, что отсутствие опции (соглашения, «Стиль API» п.3).

```go
func WithSpanProcessor(p sdktrace.SpanProcessor) Option     // добавляет; можно несколько
func WithMetricReader(r sdkmetric.Reader) Option            // добавляет; можно несколько
func WithSampler(s sdktrace.Sampler) Option                 // заменяет env и правило none
func WithPropagator(p propagation.TextMapPropagator) Option // заменяет tracecontext+baggage
func WithResourceAttributes(attrs ...attribute.KeyValue) Option // добавляет; можно несколько
func WithView(views ...sdkmetric.View) Option               // ко всем reader; складываются по порядку
func WithoutGlobal() Option                                 // не трогать глобальное состояние OTel
```

- **Владение.** Процессоры, reader и экспортёры, переданные опциями, после `Setup` принадлежат `Telemetry`: их останавливает `Shutdown` провайдера, вызывающий их сам не останавливает. Тест: `Shutdown` и `ForceFlush` доходят до своего процессора и reader. `WithSpanExporter`/`WithMetricExporter` — штатный способ задать адрес и заголовки OTLP из кода, а не только тестовая подмена (если `Setup` вернул ошибку, переданное опциями закрывается вместе с созданным).
- **`WithView`.** Views применяются ко всем reader провайдера, включая свои; несколько вызовов складываются в порядке опций. Взаимодействие с трансляцией имён Prometheus проверяется тестом; ограничение, если есть, — в doc-комментарии.

Поведение:

- **`WithSpanProcessor`.** Процессоры регистрируются после batch-процессора экспортёра, в порядке опций. При `OTEL_TRACES_EXPORTER=none` провайдер работает только с ними. Правило `none → ParentBased(NeverSample)` действует, только если нет ни экспортёра, ни своих процессоров: иначе свой процессор не увидел бы ни одного корневого спана. При `Disabled` игнорируется (провайдер noop), как и остальные опции провайдеров.
- **`WithMetricReader`.** Reader добавляется к reader экспортёра. При `OTEL_METRICS_EXPORTER=none` и наличии своих reader провайдер создаётся с ними и runtime-метриками, а не noop. `MetricsHandler` отвечает 404, если экспортёр не `prometheus`.
- **`WithSampler`.** См. п.1.
- **`WithPropagator`.** Возвращается `Telemetry.Propagator()` и регистрируется глобально (если не `WithoutGlobal`). При `Disabled` тоже применяется: propagator нужен и без SDK, чтобы контекст шёл дальше.
- **`WithResourceAttributes`.** Порядок слоёв ресурса: детекторы → `OTEL_RESOURCE_ATTRIBUTES` → атрибуты опции → `service.name`, `service.version`, `deployment.environment.name` из `buildinfo`. Ключи `service.name`/`service.version`/`deployment.environment.name` в опции перекрываются `buildinfo`, и `Setup` пишет одно предупреждение в логгер `otelx` с перечнем перекрытых ключей (по образцу предупреждения о расхождении `OTEL_SERVICE_NAME`). Не паника: атрибуты часто собирают из внешних источников.
- **`WithoutGlobal`.** `Setup` не вызывает `otel.SetTracerProvider`, `SetMeterProvider`, `SetTextMapPropagator`, `SetErrorHandler`. Сервис передаёт `tel.TracerProvider()`, `tel.MeterProvider()`, `tel.Propagator()` опциями модулей. Ошибки SDK тогда идут в глобальный обработчик OTel (по умолчанию `log` в stderr); ошибки `/metrics` по-прежнему пишутся в логгер `otelx`. Отдать сам обработчик (`Telemetry.ErrorHandler()`) можно позже совместимо — сейчас не добавляется. Тест: глобальные провайдеры, propagator и обработчик ошибок после `Setup` прежние; тесты глобального состояния не параллельные и восстанавливают его. `runtime.Start` глобального состояния не трогает (у него `WithMeterProvider(mp)`), меняться не нужно.

Новые методы `Telemetry`:

```go
func (t *Telemetry) ForceFlush(ctx context.Context) error // трейсы и метрики параллельно, как Shutdown
func (t *Telemetry) Propagator() propagation.TextMapPropagator
```

- **`ForceFlush`** отправляет накопленное, провайдеры продолжают работать. Нужен задаче, которая завершается сама (`lifecycle.Task`, ADR 0017 `core`), чтобы отчитаться до долгой остановки остальных компонентов, и воркеру — после каждой порции работы. Для `Shutdown` не нужен: он сбрасывает сам. При `Disabled` и noop — `nil`. Ошибка с префиксом `otelx: force flush:`. Итоговые строки `errorLogger` не выводит: это делает `Shutdown`.

### 5. README: «без `Setup`»

Раздел с примером: сервис строит `sdktrace.NewTracerProvider`/`sdkmetric.NewMeterProvider` сам (или берёт у другой библиотеки) и передаёт их модулям платформы опциями `WithTracerProvider`/`WithMeterProvider`; ни один модуль не импортирует `otelx`; `archtest` `core` это гарантирует для ядра. Плюс пример `WithoutGlobal`, пример `WithSampler` (п.1) и таблица из п.3.

## Подходы к опциям провайдеров

- **A (выбран, рекомендация):** именованные опции из п.4. Каждая — одна точка расширения с описанным приоритетом относительно env и встроенной логики. Минус: пробелы 1–3 закрываются новыми опциями по мере надобности.
- **B:** сквозные `WithTracerProviderOptions(...sdktrace.TracerProviderOption)` и `WithMeterProviderOptions(...sdkmetric.Option)` вместо процессора, reader и sampler. Закрывает все пробелы сразу. Минус: приоритеты неявные (`WithResource` в SDK сливается, `WithSampler` — последний выигрывает), правило `none` и порядок слоёв ресурса ломаются чужими опциями без возможности это проверить; API `otelx` становится зеркалом SDK.
- **C:** только `WithoutGlobal` + README «собирай сам». Минус: каждому сервису с одной своей настройкой придётся повторить всё, что делает `Setup` (resource, Prometheus registry, трансляция имён, лог ошибок).

## Документы и выпуск

- ADR 0005 otelx: контракт конфига, исключение для `OTEL_*` со списком из п.3, доля выборки (п.1), опции и `WithoutGlobal`, отвергнутые B и C.
- CHANGELOG `[Unreleased]` → `[0.2.0]`: «Добавлено» (опции, `ForceFlush`, `Propagator`), «Изменено» (`envDefault` убраны, тексты `Validate` называют поле, требование `core` v0.3.0), «Что сделать руками»: `cfg.OTel.TracesExporter`/`MetricsExporter` после `config.Load` без переменных теперь `""`, а не `otlp`/`prometheus`; проверки текста ошибок `Validate` заменить на `err != nil` или `errors.Is(err, otelx.ErrGRPCProtocol)`.
- `go.mod`: `go-platform-core` v0.3.0. `Example_service` переходит на текущее API `core` при необходимости.
- Выпуск `otelx` v0.2.0 workflow `release` после согласия пользователя.

## Решено при согласовании

1. Пробелы: `WithView` добавляется в v0.2.0; лимиты спанов и `OTEL_METRICS_EXEMPLAR_FILTER` остаются на окружении и записываются пробелами в ADR 0005.
2. Имя опции — `WithoutGlobal()`.
3. Самостоятельные решения автора подтверждены: правило `none` не действует при своих процессорах; `WithPropagator` применяется и при `Disabled`; при `WithoutGlobal` обработчик ошибок не регистрируется и наружу не отдаётся; `ForceFlush` не печатает итоговые строки; перекрытие `service.*` — с предупреждением (см. выше).
