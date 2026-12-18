# Changelog

Формат — [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии — [SemVer](https://semver.org/lang/ru/).

## [Unreleased]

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

[Unreleased]: https://github.com/a1exv1/go-platform-otelx/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/a1exv1/go-platform-otelx/releases/tag/v0.1.0
