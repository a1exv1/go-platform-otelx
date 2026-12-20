# Changelog

Формат — [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии — [SemVer](https://semver.org/lang/ru/).

## [Unreleased]

### Изменено

- Общий CI `go-platform-ci` поднят с `v0.6.0` до `v0.7.0`: общая задача `generate`, настраиваемый срок интеграционных тестов, `.go-arch-lint.yml` в эталоне `.gitignore`. Код модуля и `go.mod` это обновление не затрагивает.
- Общий CI `go-platform-ci` поднят с `v0.7.0` до `v0.8.1`: аннотации замечаний линтера даёт `lint-report`, скачивание инструментов печатает размер и итог, Renovate прибирает `go.sum` вложенных модулей (`gomodTidyAll`).
- Общий CI `go-platform-ci` поднят с `v0.5.0` до `v0.6.0`: линтер проверяет файлы с тегом `integration`, запрещён `http.DefaultServeMux`, `release-check` ждёт конца CI на коммите, итоговая задача `ci-ok` идёт на `ubuntu-slim`. Код модуля и `go.mod` это обновление не затрагивает.
- Проверка уязвимостей по расписанию — ежедневно (было еженедельно), как в соглашениях платформы.

### Что сделать руками

Ничего.

## [0.3.0] - 2026-12-19

Сторонние метрики `client_golang` в `/metrics` ([ADR 0006](docs/adr/0006-prometheus-collectors.md)). Требует `github.com/a1exv1/go-platform-core` v0.4.0. Изменение добавляющее.

### Добавлено

- Опции `Setup` `WithPrometheusCollectors(cs...)` и `WithPrometheusGatherer(g)`: метрики `client_golang` отдаются в `Telemetry.MetricsHandler()` рядом с метриками OTel, под исходными именами и с исходными метками. Это мост на время переезда с `client_golang` и способ подключить библиотеки, которые отдают `prometheus.Collector` или принимают `prometheus.Registerer`.
  - Совпадение имени с метрикой `otelx` или другого источника — ошибка `Setup` с именем метрики.
  - Совпадение с инструментом OTel, созданным после `Setup`: в выдаче остаётся OTel, ошибка уходит в лог.
  - Ошибка или паника источника при сборе не ломает выдачу.
  - При `OTEL_METRICS_EXPORTER=otlp`/`none` и `OTEL_SDK_DISABLED` источники не собираются, `Setup` пишет одно предупреждение.
- README: раздел «Переезд с `client_golang` и сторонние коллекторы». Пример `ExampleWithPrometheusGatherer`.

### Изменено

- Требование `github.com/a1exv1/go-platform-core` v0.3.0 → v0.4.0. Тексты ошибок разбора `config.Load` в ядре изменились; тесты `otelx` на них не опираются.
- Общий CI `go-platform-ci` v0.3.0 → v0.5.0: инструменты скачиваются готовыми бинарниками с проверкой sha256 (нужен исходящий доступ к `github.com`).
- `.gitignore` приведён к эталону платформы; отслеживаемые `.DS_Store` убраны из репозитория.
- `github.com/prometheus/client_model` перешёл из indirect в direct (тип `dto.MetricFamily` из API `prometheus.Gatherer`). Новых модулей в графе нет.

### Что сделать руками

Ничего. При переезде с `client_golang` уберите `collectors.NewProcessCollector` из реестра, который передаёте в `WithPrometheusGatherer` (`otelx` уже отдаёт `process_*`), и не передавайте этот реестр в `promhttp.HandlerOpts.Registry`.

## [0.2.0] - 2026-12-19

Контракт конфига платформы и точки расширения `Setup` ([ADR 0005](docs/adr/0005-config-contract-and-extension-points.md)). Требует `github.com/a1exv1/go-platform-core` v0.3.0. Сигнатуры не изменились, новое API — только добавления; поведение полей `Config` и тексты ошибок `Validate` изменились — см. «Что сделать руками».

### Добавлено

- Опции `Setup`: `WithSpanProcessor`, `WithMetricReader`, `WithView`, `WithSampler`, `WithPropagator`, `WithResourceAttributes`, `WithoutGlobal`.
- `Telemetry.ForceFlush`: сброс трейсов и метрик без остановки провайдеров — для приложений-задач (`lifecycle.Task`) и воркеров.
- `Telemetry.Propagator`: действующий propagator, чтобы передавать его модулям при `WithoutGlobal`.
- README: таблица переменных `OTEL_*`, которые читают SDK и экспортёры, с перекрытием из кода; разделы «Точки расширения», «Без глобальной регистрации», «Без `Setup`». Примеры `ExampleWithSampler`, `ExampleWithoutGlobal`, `ExampleTelemetry_ForceFlush`.

### Изменено

- **Умолчания `Config` — в коде, а не в тегах.** Из `Config` убраны `envDefault`. Нулевое значение поля — умолчание, его подставляет `Setup`: пустой `TracesExporter` — `otlp`, пустой `MetricsExporter` — `prometheus`. `Config{}`, заполненный не из окружения, работает так же, как пустое окружение, и проходит `Validate` (раньше отвергался). Работа `Setup` при загрузке из окружения не изменилась, но сами поля после `config.Load` теперь пустые.
- `Config.Validate` принимает пустые значения и называет поле Go, а не переменную: `otelx: TracesExporter "jaeger": want otlp or none`, `TracesProtocol`, `Protocol`. Тексты ошибок — не контракт; `ErrGRPCProtocol` по-прежнему находится через `errors.Is`.
- `WithSpanExporter` и `WithMetricExporter` — штатный способ задать OTLP из кода (адрес, заголовки, TLS), а не только тестовая подмена.
- Владение: процессоры, reader и экспортёры из опций останавливает `Telemetry.Shutdown`, в том числе неиспользованные (SDK выключен, экспортёр не выбран); если `Setup` вернул ошибку, они уже остановлены.
- При `OTEL_TRACES_EXPORTER=none` со своими процессорами спанов (`WithSpanProcessor`) корневые спаны записываются: правило «без экспортёра не записывать» действует, только когда спанам некуда идти.
- Пустые `Version` и `Environment` в `buildinfo.Info` (собранном литералом, а не `buildinfo.New`) больше не записывают пустые `service.version` и `deployment.environment.name` в resource и не перекрывают их.
- Требование `github.com/a1exv1/go-platform-core` v0.2.0 → v0.3.0.

### Исправлено

- Лог ошибок экспорта: таймер окна, сработавший одновременно с `Shutdown`, мог закрыть новое окно той же ошибки и вывести итоговую строку с числом повторов раньше времени. Теперь таймер закрывает только своё окно.

### Что сделать руками

Потребителям `otelx.Config`:

1. **Действующие значения не читайте из `Config`.** После `config.Load` без `OTEL_TRACES_EXPORTER` поле `cfg.OTel.TracesExporter` теперь `""`, а не `"otlp"`; без `OTEL_METRICS_EXPORTER` поле `cfg.OTel.MetricsExporter` — `""`, а не `"prometheus"`. Код, который сравнивает эти поля (например, решает, вешать ли `/metrics`), должен считать `""` умолчанием или не зависеть от них: `tel.MetricsHandler()` отвечает 404, если метрики не в Prometheus.
2. **Проверки текста ошибок `Validate` убрать:** достаточно `err != nil`, для gRPC — `errors.Is(err, otelx.ErrGRPCProtocol)`. Ошибки называют поле (`TracesExporter`), а не переменную (`OTEL_TRACES_EXPORTER`).
3. **Конфиг, заполненный не через `config.Load`,** проверяйте `config.Validate(&cfg)`; пустой `otelx.Config` теперь допустим.
4. Поднять ядро: `go get github.com/a1exv1/go-platform-core@v0.3.0` (его «Что сделать руками» — в CHANGELOG `go-platform-core` v0.3.0).

## [0.1.0] - 2026-12-18

Первый выпуск отдельного модуля. Пакет `otelx` перенесён из `github.com/a1exv1/go-platform-core` v0.1.0 без изменений API и поведения ([ADR 0004](docs/adr/0004-separate-module.md)). Требует `github.com/a1exv1/go-platform-core` v0.2.0.

### Добавлено

- `otelx` (как в `core` v0.1.0):
  - `Setup`, `Telemetry` (`Shutdown`, `MetricsHandler`, `TracerProvider`, `MeterProvider`), опции `WithLogger`, `WithSpanExporter`, `WithMetricExporter`, `ErrGRPCProtocol`.
  - OTLP работает только по `http/protobuf`. Протокол проверяется для каждого сигнала с экспортёром `otlp` по полям `Config` (`OTEL_EXPORTER_OTLP_PROTOCOL`, `..._TRACES_PROTOCOL`, `..._METRICS_PROTOCOL`).
  - Метрики Prometheus собираются в собственный registry, трансляция имён метрик и меток закреплена golden-тестом.
  - При `OTEL_TRACES_EXPORTER=none` корневые спаны не записываются, если `OTEL_TRACES_SAMPLER` не задан.
  - Трейсы и метрики закрываются параллельно.
  - Одинаковая ошибка экспорта пишется в лог один раз в минуту, число повторов — итоговой строкой по окончании минуты или при `Shutdown`.
  - `/metrics` при ошибке одного коллектора отдаёт остальные метрики (200), причину пишет в лог, счётчик — `promhttp_metric_handler_errors_total`.
  - Конфликт schema URL и частично собранный resource — предупреждение, а не ошибка запуска.
- Пример полного сервиса `Example_service` (из `core` `lifecycle/example_app_test.go`).
- `internal/archtest`: из `core` пакет импортирует только `buildinfo`, других модулей платформы в графе нет, gRPC — только через `otlptracehttp`.
- ADR 0001–0003 перенесены из `core` (0002, 0010, 0011), ADR 0004 — модуль отдельно от ядра.
- Инфраструктура как у `core`: общий CI [go-platform-ci](https://github.com/a1exv1/go-platform-ci) `v0.3.0` (workflows `ci` и `release`, удалённый Taskfile, `.golangci.local.yml`, пресет Renovate `library`), `LICENSE` (MIT).

### Что сделать руками

Сервисам, которые использовали `github.com/a1exv1/go-platform-core/otelx` (на `core` v0.1.0 — `gitlab.com/platform-go/core/otelx`):

1. Заменить импорт и подключить модуль:

   ```sh
   grep -rlE '(github.com/a1exv1/go-platform-core|gitlab.com/platform-go/core)/otelx' --include='*.go' . | xargs sed -i.bak -E 's#(github.com/a1exv1/go-platform-core|gitlab.com/platform-go/core)/otelx#github.com/a1exv1/go-platform-otelx#g'
   find . -name '*.go.bak' -delete
   go get github.com/a1exv1/go-platform-otelx@v0.1.0
   go mod tidy
   ```

   Последний элемент пути (`go-platform-otelx`) не совпадает с именем пакета, поэтому goimports (`golangci-lint fmt`) запишет импорт с явным именем: `otelx "github.com/a1exv1/go-platform-otelx"`.

2. Имя пакета (`otelx`), API и переменные `OTEL_*` не изменились. Переход ядра на новый путь — в разделе «Что сделать руками» CHANGELOG `go-platform-core` v0.2.0.
3. В конфигурации линтеров (depguard) заменить разрешённый путь на `github.com/a1exv1/go-platform-otelx`.

[Unreleased]: https://github.com/a1exv1/go-platform-otelx/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/a1exv1/go-platform-otelx/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/a1exv1/go-platform-otelx/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/a1exv1/go-platform-otelx/releases/tag/v0.1.0
