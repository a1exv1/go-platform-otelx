# go-platform-otelx

Модуль телеметрии платформы `go-platform`: провайдеры трейсов и метрик OpenTelemetry, propagator W3C (tracecontext + baggage), resource сервиса, Prometheus-хендлер `/metrics` и вывод ошибок экспорта в slog. Настройка — стандартными переменными `OTEL_*`.

Модуль зависит от ядра [go-platform-core](https://github.com/a1exv1/go-platform-core) (только пакет `buildinfo`). Остальные модули платформы от `otelx` не зависят: они инструментируются через OTel API (`TracerProvider`, `MeterProvider`), поэтому сервис может не вызывать `otelx.Setup` и поставить свои провайдеры.

| Пакет | Назначение |
|---|---|
| `otelx` | `Setup`, `Telemetry` (`Shutdown`, `MetricsHandler`, `TracerProvider`, `MeterProvider`), `Config` |

## Установка

```sh
go get github.com/a1exv1/go-platform-otelx@latest
```

Требуется Go 1.26 или новее.

## Пример

Сервис на ядре платформы с телеметрией. `Setup` регистрирует глобальные провайдеры OTel, поэтому вызывается один раз из `main`.

```go
type Config struct {
	Service buildinfo.Config
	Log     logx.Config
	OTel    otelx.Config // OTEL_* без префикса
}

func run(ctx context.Context) (err error) {
	cfg, err := config.Load[Config]()
	if err != nil {
		return err
	}
	info := buildinfo.New(cfg.Service)
	log := logx.New(cfg.Log, info)
	logx.SetDefault(log)

	tel, err := otelx.Setup(ctx, cfg.OTel, info, otelx.WithLogger(log))
	if err != nil {
		return err
	}
	// Телеметрия — не компонент App: сбрасывается даже при ошибке до Run.
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = errors.Join(err, tel.Shutdown(sctx))
	}()

	hl := health.New(health.WithLogger(log))
	app := lifecycle.New(
		lifecycle.WithLogger(log),
		lifecycle.OnStarted(hl.MarkStarted),
		lifecycle.OnShutdown(hl.MarkShuttingDown), // хуки должны возвращаться сразу
	)
	// app.Add("debug", debugSrv)    // httpserver: пробы, /metrics (tel.MetricsHandler()), pprof
	// app.Add("postgres", pool, lifecycle.StopTimeout(5*time.Second))
	// app.Add("http", srv)
	return app.Run(ctx)
}
```

Компилируемая версия — `Example_service` в [example_service_test.go](example_service_test.go); `main` с `lifecycle.NotifyContext` — в README [go-platform-core](https://github.com/a1exv1/go-platform-core).

## Переменные окружения

`OTEL_*` — стандарт OpenTelemetry и никогда не префиксуются: сервис встраивает `otelx.Config` без `envPrefix`.

| Переменная | По умолчанию | Значения |
|---|---|---|
| `OTEL_SDK_DISABLED` | `false` | `true` — noop-провайдеры |
| `OTEL_TRACES_EXPORTER` | `otlp` | `otlp` \| `none` |
| `OTEL_METRICS_EXPORTER` | `prometheus` (стандарт OTel — `otlp`) | `prometheus` \| `otlp` \| `none` |
| прочие стандартные `OTEL_*` | по спецификации OTel | читают экспортёры и SDK |

OTLP поддерживается только по `http/protobuf`. Если у сигнала с экспортёром `otlp` итоговый протокол другой (`OTEL_EXPORTER_OTLP_TRACES_PROTOCOL`/`..._METRICS_PROTOCOL`, а при пустом — `OTEL_EXPORTER_OTLP_PROTOCOL`), `otelx.Config.Validate` возвращает ошибку уже при `config.Load`. При `OTEL_TRACES_EXPORTER=none` спаны по умолчанию не записываются, `trace_id` в логах остаётся. Локально без коллектора задавайте `OTEL_TRACES_EXPORTER=none`.

## Требования к сервису и чарту

- **Остановка.** `tel.Shutdown` сбрасывает накопленные спаны и метрики; на это нужно до 5s сверх бюджета остановки `lifecycle` (расчёт `terminationGracePeriodSeconds` — в README `go-platform-core`).
- **Метрики.** При `OTEL_METRICS_EXPORTER=prometheus` сервис отдаёт `tel.MetricsHandler()` на debug-порту; при ошибке одного коллектора хендлер отдаёт остальные метрики (200), причину пишет в лог.

## Зависимость от gRPC

`go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp` v1 транзитивно линкует `google.golang.org/grpc`. Это временное исключение из правил платформы, и действует оно только в этом модуле ([ADR 0001](docs/adr/0001-grpc-via-otlptracehttp.md)). `internal/archtest` не даёт gRPC появиться другим путём ([ADR 0003](docs/adr/0003-archtest-grpc-exporters.md)). Пересматривается при выходе `otlptracehttp` v2 или аналога на `proto/slim`.

## Разработка

Нужен [Task](https://taskfile.dev) v3.55.0 или новее (без установки: `go run github.com/go-task/task/v3/cmd/task@v3.55.0 <задача>`).

```sh
task lint test   # после каждого изменения
task cover vuln  # перед релизом (cover читает .ci-out/coverage.out от test)
task --list      # все задачи
```

Общие задачи, версии инструментов и эталон конфига golangci-lint живут в [go-platform-ci](https://github.com/a1exv1/go-platform-ci): `Taskfile.yml` подключает его `taskfiles/go.yml` по тегу, CI вызывает его reusable workflow той же версии. При первом запуске Task спросит, доверять ли удалённому Taskfile; затем он берётся из кеша `.task/` (`task --offline` — без сети). `.golangci.yml` собирается задачей `lint-config` из эталона и [.golangci.local.yml](.golangci.local.yml) (направление импортов из `core`) и не коммитится.

Одновременная правка с `go-platform-core` — через `go.work` (не коммитится).

Renovate (пресет `library` из go-platform-ci) обновляет версию go-platform-ci, а в `go.mod` открывает только PR `[SECURITY]` для уязвимых прямых зависимостей. Остальные зависимости поднимаются вручную (`task deps-outdated`, затем `go get <модуль>@<версия>` и `task tidy`), потому что каждая версия в `go.mod` становится минимальной для всех сервисов.

## Выпуск

Раздел `## [X.Y.Z] - <дата UTC>` и ссылки внизу `CHANGELOG.md` попадают в `main` через PR; когда CI на этом коммите зелёный, выпуск запускается кнопкой: Actions → `release` → Run workflow на `main` с `version: vX.Y.Z`. Тег и GitHub Release создаёт только этот workflow.

## Документы

- [Спецификация](https://github.com/a1exv1/go-platform-core/blob/main/docs/superpowers/specs/2026-12-16-platform-core-design.md) (репозиторий `go-platform-core`, раздел `otelx`)
- [Соглашения платформы](https://github.com/a1exv1/go-platform-template/blob/main/docs/platform/conventions.md) (репозиторий `go-platform-template`)
- [Решения (ADR)](docs/adr/)
- [CHANGELOG](CHANGELOG.md)
