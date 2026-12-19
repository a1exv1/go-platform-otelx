# go-platform-otelx

Модуль телеметрии платформы `go-platform`: провайдеры трейсов и метрик OpenTelemetry, propagator W3C (tracecontext + baggage), resource сервиса, Prometheus-хендлер `/metrics` и вывод ошибок экспорта в slog. Настройка — стандартными переменными `OTEL_*`.

Модуль зависит от ядра [go-platform-core](https://github.com/a1exv1/go-platform-core) (только пакет `buildinfo`). Остальные модули платформы от `otelx` не зависят: они инструментируются через OTel API (`TracerProvider`, `MeterProvider`), поэтому сервис может не вызывать `otelx.Setup` и поставить свои провайдеры.

| Пакет | Назначение |
|---|---|
| `otelx` | `Setup`, `Telemetry` (`Shutdown`, `ForceFlush`, `MetricsHandler`, `TracerProvider`, `MeterProvider`, `Propagator`), `Config`, опции `With*` |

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

`otelx.Config` следует контракту конфига платформы ([ADR 0016 go-platform-core](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0016-config-defaults-in-code.md)): нулевое значение поля — значение по умолчанию, его подставляет `Setup`. Поэтому `otelx.Config{}`, заполненный не из окружения, работает так же, как пустое окружение. После `config.Load` незаданные поля остаются пустыми.

| Переменная | Поле `Config` | По умолчанию (подставляет `Setup`) | Значения |
|---|---|---|---|
| `OTEL_SDK_DISABLED` | `Disabled` | `false` | `true` — noop-провайдеры |
| `OTEL_TRACES_EXPORTER` | `TracesExporter` | `otlp` | `otlp` \| `none` |
| `OTEL_METRICS_EXPORTER` | `MetricsExporter` | `prometheus` (стандарт OTel — `otlp`) | `prometheus` \| `otlp` \| `none` |
| `OTEL_EXPORTER_OTLP_PROTOCOL`, `..._TRACES_PROTOCOL`, `..._METRICS_PROTOCOL` | `Protocol`, `TracesProtocol`, `MetricsProtocol` | `http/protobuf` | только `http/protobuf` |

OTLP поддерживается только по `http/protobuf`. Если у сигнала с экспортёром `otlp` итоговый протокол другой (протокол сигнала, а при пустом — общий), `otelx.Config.Validate` возвращает ошибку уже при `config.Load`; для `grpc` — `errors.Is(err, otelx.ErrGRPCProtocol)`. Ошибка называет поле Go (`TracesProtocol`), а не переменную. При `OTEL_TRACES_EXPORTER=none` спаны по умолчанию не записываются, `trace_id` в логах остаётся. Локально без коллектора задавайте `OTEL_TRACES_EXPORTER=none`.

### Переменные, которые читает не `Config`

Правило платформы — библиотека читает конфиг только из переданной структуры. Исключение — стандартные `OTEL_*`: их читают SDK и экспортёры из окружения процесса сами ([ADR 0005](docs/adr/0005-config-contract-and-extension-points.md)). Каждую, кроме перечисленных пробелов, можно перекрыть из кода:

| Переменная | Кто читает | Перекрытие из кода |
|---|---|---|
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | SDK; `otelx` смотрит `OTEL_TRACES_SAMPLER` для правила `none` | `WithSampler` |
| `OTEL_SERVICE_NAME` | SDK; `otelx` предупреждает о расхождении с `SERVICE_NAME` | всегда перекрыта `buildinfo` |
| `OTEL_RESOURCE_ATTRIBUTES` | SDK | `WithResourceAttributes` |
| `OTEL_EXPORTER_OTLP_*` (endpoint, headers, timeout, compression, сертификаты, по сигналам) | экспортёры OTLP | `WithSpanExporter`, `WithMetricExporter` |
| `OTEL_BSP_*` | SDK, batch-процессор | `OTEL_TRACES_EXPORTER=none` + `WithSpanProcessor(sdktrace.NewBatchSpanProcessor(exp, ...))` |
| `OTEL_METRIC_EXPORT_*` | SDK, periodic reader | `OTEL_METRICS_EXPORTER=none` + `WithMetricReader(sdkmetric.NewPeriodicReader(exp, ...))` |
| `OTEL_SPAN_*_LIMIT`, `OTEL_ATTRIBUTE_*_LIMIT`, `OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT`, `OTEL_LINK_ATTRIBUTE_COUNT_LIMIT` | SDK | нет (пробел) |
| `OTEL_METRICS_EXEMPLAR_FILTER` | SDK | нет (пробел) |
| `OTEL_GO_X_*` | SDK, экспортёры | нет, намеренно: экспериментальные флаги |
| `OTEL_PROPAGATORS` | не читается | `WithPropagator` |

## Точки расширения

| Опция | Что делает |
|---|---|
| `WithSpanProcessor(p)` | добавляет процессор спанов после процессора экспортёра; при `none` спаны идут только в свои процессоры |
| `WithMetricReader(r)` | добавляет reader метрик; при `none` провайдер работает со своими reader |
| `WithView(views...)` | views для всех reader (границы гистограмм, атрибуты, имена) |
| `WithSampler(s)` | sampler; важнее `OTEL_TRACES_SAMPLER` и правила `none` |
| `WithPropagator(p)` | propagator вместо tracecontext + baggage; действует и при `OTEL_SDK_DISABLED` |
| `WithResourceAttributes(attrs...)` | атрибуты ресурса; важнее `OTEL_RESOURCE_ATTRIBUTES`, но `service.*` всегда из `buildinfo` (с предупреждением) |
| `WithSpanExporter(e)`, `WithMetricExporter(e)` | свой экспортёр OTLP: адрес, заголовки, TLS из кода |
| `WithPrometheusCollectors(cs...)`, `WithPrometheusGatherer(g)` | метрики `client_golang` в `/metrics` рядом с OTel — см. «Переезд с `client_golang`» |
| `WithoutGlobal()` | не регистрировать глобальные провайдеры, propagator и обработчик ошибок |
| `WithLogger(l)` | логгер ошибок экспорта и предупреждений |

Процессоры, reader и экспортёры из опций принадлежат `Telemetry`: их останавливает `tel.Shutdown`, а если `Setup` вернул ошибку — они уже остановлены. Сами их не останавливайте.

Доля выборки, когда конфиг загружается не из окружения (поля в `Config` для неё нет):

```go
tel, err := otelx.Setup(ctx, cfg.OTel, info,
	otelx.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))))
```

### Переезд с `client_golang` и сторонние коллекторы

Цель — метрики через OTel `Meter`. `WithPrometheusCollectors(cs...)` и `WithPrometheusGatherer(g)` — мост на время переезда и способ подключить библиотеку, которая пишет метрики через `client_golang`. Их метрики отдаются в `tel.MetricsHandler()` рядом с метриками OTel под исходными именами и с исходными метками. Реестр `otelx` наружу не отдаётся, `prometheus.DefaultRegisterer` не используется. Решения — [ADR 0006](docs/adr/0006-prometheus-collectors.md).

1. **Уберите `collectors.NewProcessCollector` из своего реестра.** `otelx` уже отдаёт `process_*`, совпадение имён — ошибка `Setup` с подсказкой. По той же причине не передавайте свой реестр в `promhttp.HandlerOpts.Registry`: `/metrics` теперь отдаёт `otelx`, и `promhttp_metric_handler_errors_total` у него свой. `collectors.NewGoCollector` можно оставить на время переезда: его старые имена не совпадают с runtime-метриками OTel и живут рядом с ними. Уберите его после перевода дашбордов:

   | `client_golang` | OTel (`otelx`) |
   |---|---|
   | `go_goroutines` | `go_goroutine_count` |
   | `go_memstats_alloc_bytes_total` | `go_memory_allocated_bytes_total` |
   | `go_memstats_mallocs_total` | `go_memory_allocations_total` |
   | `go_sched_gomaxprocs_threads` | `go_processor_limit` |

2. **Свой реестр сервиса или библиотека, которая принимает `Registerer`:**

   ```go
   reg := prometheus.NewRegistry() // не prometheus.DefaultRegisterer
   queue := queuelib.New(queuelib.WithRegisterer(reg))
   tel, err := otelx.Setup(ctx, cfg.OTel, info, otelx.WithPrometheusGatherer(reg))
   ```

   **Библиотека отдаёт коллектор:** `otelx.WithPrometheusCollectors(collectors.NewDBStatsCollector(db, "main"))`.

3. **Конфликт имён.** Совпадение имени с метрикой `otelx` (`process_*`, runtime-метрики OTel, `target_info`) или между источниками — ошибка `Setup` с именем метрики. Инструмент OTel, созданный после `Setup`, может совпасть со старой метрикой (переносите метрику — уберите старую в том же изменении). В этом случае в выдаче остаётся метрика OTel, а ошибка с именем метрики пишется в лог с ограничением частоты.
4. **`Setup` вызывает чужой код:** `Describe` при регистрации коллектора и один пробный сбор. Ошибка или паника при сборе не роняет ни `Setup`, ни `/metrics`, причина уходит в лог. Паника в `Describe` коллектора из `WithPrometheusCollectors` роняет процесс при старте. Коллектор, которому не доверяете, регистрируйте в своём реестре и передавайте `WithPrometheusGatherer`.
5. **Без обработчика Prometheus** (`OTEL_METRICS_EXPORTER=otlp` или `none`, `OTEL_SDK_DISABLED=true`) источники не собираются, `Setup` пишет одно предупреждение с числом источников, `/metrics` отвечает 404. Метрики `client_golang` в OTLP не попадают.

Пример — `ExampleWithPrometheusGatherer` в [example_prometheus_test.go](example_prometheus_test.go).

### Приложения-задачи

Задача (`lifecycle.Task`) может отправить телеметрию сразу, как работа сделана, не дожидаясь остановки остальных компонентов: `tel.ForceFlush(ctx)`. Провайдеры продолжают работать, `tel.Shutdown` в `defer` остаётся. Пример — `ExampleTelemetry_ForceFlush` в [example_extension_test.go](example_extension_test.go).

### Без глобальной регистрации

```go
tel, err := otelx.Setup(ctx, cfg.OTel, info, otelx.WithoutGlobal())
// ...
// Модули платформы принимают провайдеры опциями (соглашения, «Стиль API»);
// mod — любой из них.
x := mod.New(cfg.Mod,
	mod.WithTracerProvider(tel.TracerProvider()),
	mod.WithMeterProvider(tel.MeterProvider()))
```

Propagator модулям передаётся так же: `tel.Propagator()`. Ошибки экспорта SDK в этом режиме идут в глобальный обработчик OTel (по умолчанию — stderr), а не в логгер `otelx`.

### Без `Setup`

Модули платформы инструментируются через OTel API и получают провайдеры опциями (`WithTracerProvider`, `WithMeterProvider`); ни один из них не импортирует `otelx`. Поэтому сервис может не вызывать `otelx.Setup` и поставить свои провайдеры — собранные вручную или полученные от другой библиотеки:

```go
tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
defer func() { _ = tp.Shutdown(context.WithoutCancel(ctx)) }()

x := mod.New(cfg.Mod, mod.WithTracerProvider(tp)) // mod — любой модуль платформы
```

Без опции модуль берёт глобальные провайдеры (`otel.GetTracerProvider()`), поэтому достаточно и `otel.SetTracerProvider(tp)` в `main`. Тогда resource, registry Prometheus, трансляцию имён метрик и вывод ошибок экспорта в slog сервис настраивает сам.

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
- [Решения (ADR)](docs/adr/); контракт конфига и опции — [ADR 0005](docs/adr/0005-config-contract-and-extension-points.md), сторонние коллекторы Prometheus — [ADR 0006](docs/adr/0006-prometheus-collectors.md)
- [CHANGELOG](CHANGELOG.md)
