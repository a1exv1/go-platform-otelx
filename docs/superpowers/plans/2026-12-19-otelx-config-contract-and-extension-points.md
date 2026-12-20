# otelx v0.2.0: контракт конфига и точки расширения — план

Статус: выполнен, выпуск `v0.2.0`.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `otelx.Config` по контракту ADR 0016 `core`, опции расширения `Setup`, `ForceFlush`, режим без глобальной регистрации; выпуск v0.2.0.

**Architecture:** Умолчания экспортёров подставляет внутренняя `resolve` в `Setup`; опции копятся в `options` и применяются при сборке провайдеров (`traces.go`, `metrics.go`, `resource.go`); глобальная регистрация — в `setGlobal`, пропускается по `WithoutGlobal`.

**Tech Stack:** Go 1.26, `go.opentelemetry.io/otel` v1.48.0, `sdk/metric` v1.48.0, `exporters/prometheus` v0.70.0, `go-platform-core` v0.3.0.

**Spec:** [docs/superpowers/specs/2026-12-19-otelx-config-contract-and-extension-points-design.md](../specs/2026-12-19-otelx-config-contract-and-extension-points-design.md)

## Global Constraints

- Публичный API меняется только добавлением; переменные `OTEL_*` не переименовываются и не префиксуются.
- Теги `env` — только имена; `Validate` называет поле Go; `ErrGRPCProtocol` остаётся сторожевой.
- nil в опции = отсутствие опции.
- Тесты, меняющие глобальное состояние OTel или окружение, — без `t.Parallel` и с `restoreGlobals(t)`.
- Из `core` импортируется только `buildinfo` (depguard `local-otelx`, archtest).
- После каждой задачи — `task lint test`; перед выпуском — `task tidy-check vuln`.
- Коммиты, push, PR, выпуск — только после «да» пользователя.

## Review Focus

1. `Config{}` (без загрузчика) — `Setup` работает как с env по умолчанию: otlp-трейсы и prometheus-метрики. Тест `TestZeroConfigEqualsLoadDefaults` (задача 1).
2. `OTEL_TRACES_EXPORTER=none` + свой процессор: корневые спаны доходят до процессора. Тест `TestTracesNoneWithProcessorRecords` (задача 2).
3. `OTEL_METRICS_EXPORTER=none` + свой reader: провайдер не noop, метрика читается. Тест `TestMetricsNoneWithReader` (задача 3).
4. View, переименовывающий инструмент, при prometheus: `/metrics` отдаёт 200 и новое имя в трансляции. Тест `TestViewRenameWithPrometheus` (задача 3).
5. `Disabled` + `WithPropagator` + `WithoutGlobal`: глобальное состояние нетронуто, `Propagator()` — переданный. Тест `TestDisabledWithoutGlobal` (задача 4).

---

### Task 1: Контракт конфига и core v0.3.0

**Files:** Modify `config.go`, `otelx.go`, `traces.go`, `metrics.go`, `go.mod`, `go.sum`, `otelx_test.go`, `example_service_test.go` (если нужно). Test: `config_test.go` (создать).

**Interfaces:** Produces `func (c Config) resolve() Config` — пустые `TracesExporter`→`"otlp"`, `MetricsExporter`→`"prometheus"`; `Setup` и `newTracerProvider`/`newMeterProvider` работают с результатом.

- [x] Step 1: `go get github.com/a1exv1/go-platform-core@v0.3.0 && go mod tidy`; `task test` — PASS (API `buildinfo` не изменился).
- [x] Step 2: тесты в `config_test.go`: `TestValidateAcceptsZero` (`Config{}.Validate()==nil`); `TestValidateNamesField` (`TracesExporter:"jaeger"` → текст содержит `TracesExporter`, не содержит `OTEL_`; `MetricsExporter:"x"` → `MetricsExporter`; `Protocol:"http/json"` при пустом `TracesExporter` → ошибка с `Protocol`; `TracesProtocol:"grpc"` → `errors.Is(err, ErrGRPCProtocol)`); `TestZeroConfigEqualsLoadDefaults` (`config.Load[Config](config.WithEnvironment(map[string]string{}))` даёт `Config{}`; `Setup` с `Config{}` и `WithSpanExporter(spy)` экспортирует спан и отдаёт 200 на `/metrics`). `config` импортируется только в тесте.
- [x] Step 3: убрать `envDefault`, документировать умолчания в doc `Config`; `Validate` принимает `""`, проверяет протокол по `resolve()`, тексты называют поле Go; `Setup` вызывает `resolve()` после `Validate`. Обновить `TestConfigValidate`/`TestProtocolValidation` под новые тексты.
- [x] Step 4: `task lint test` — PASS.

### Task 2: Трейсы — WithSpanProcessor, WithSampler, владение экспортёрами

**Files:** Modify `options.go`, `traces.go`, `otelx.go`. Test: `traces_test.go` (создать).

**Interfaces:** Produces `func WithSpanProcessor(p sdktrace.SpanProcessor) Option`, `func WithSampler(s sdktrace.Sampler) Option`, поля `options.spanProcessors []sdktrace.SpanProcessor`, `options.sampler sdktrace.Sampler`; `func (t *Telemetry) ForceFlush(ctx context.Context) error`.

- [x] Step 1: тесты: `TestSamplerOverridesEnv` (`OTEL_TRACES_SAMPLER=always_off`, `WithSampler(AlwaysSample())` → спан записан); `TestSamplerOverridesNoneRule` (`TracesExporter:"none"`, `WithSampler(AlwaysSample())`, `WithSpanProcessor(rec)` → корневой спан `IsRecording()`); `TestTracesNoneWithProcessorRecords` (без sampler, env пуст → процессор получил спан); существующие `TestTracesNoneDoesNotRecord` и `TestTracesNoneRespectsExplicitSampler` не меняются (поведение v0.1.0); `TestOwnedProcessorFlushAndShutdown` (`ForceFlush` вызывает `ForceFlush` процессора, `Shutdown` — `Shutdown`); `TestForceFlushDisabled` (`Disabled` → `nil`); `TestPartialSetupClosesOptionProcessors` (подменённый `newMetrics` возвращает ошибку → `Shutdown` процессора вызван). Процессор-шпион — `sdktrace.NewSimpleSpanProcessor(tracetest.NewInMemoryExporter())` или свой тип со счётчиками.
- [x] Step 2: реализация. Процессоры после batcher экспортёра, в порядке опций. Правило `none→ParentBased(NeverSample)` — только если нет экспортёра и `len(spanProcessors)==0` и env-sampler пуст; `WithSampler` ставится последним и выигрывает. `ForceFlush`: tp и mp параллельно (`sync.WaitGroup`, как `Shutdown`), `errors.Join`, префикс `otelx: force flush:`; без вызова `errs.flush`. Doc `WithSpanExporter`/`WithMetricExporter`: штатный способ задать OTLP из кода, после `Setup` принадлежат `Telemetry`.
- [x] Step 3: `task lint test` — PASS.

### Task 3: Метрики — WithMetricReader, WithView

**Files:** Modify `options.go`, `metrics.go`. Test: `metrics_test.go`.

**Interfaces:** Produces `func WithMetricReader(r sdkmetric.Reader) Option`, `func WithView(views ...sdkmetric.View) Option`; поля `options.metricReaders []sdkmetric.Reader`, `options.views []sdkmetric.View`.

- [x] Step 1: тесты: `TestMetricsNoneWithReader` (`MetricsExporter:"none"`, `WithMetricReader(sdkmetric.NewManualReader())` → `MeterProvider()` не noop, после `Add` на счётчике `reader.Collect` видит метрику; `MetricsHandler` 404); `TestMetricReaderAddsToPrometheus` (prometheus + manual reader → оба видят метрику); `TestViewAppliesToAllReaders` (view меняет границы гистограммы → видно в manual reader и в `/metrics`); `TestViewsAccumulate` (два `WithView` → оба применены); `TestViewRenameWithPrometheus` (view `Name:"x.renamed"`, unit `s` → `/metrics` 200 и содержит `x_renamed_seconds`); `TestOwnedReaderShutdown` (`Shutdown` → `reader.Collect` возвращает `sdkmetric.ErrReaderShutdown`).
- [x] Step 2: реализация. При `none` и пустых reader — noop, как сейчас; иначе провайдер с reader экспортёра (если есть), затем свои, и `sdkmetric.WithView(views...)`. Ограничение трансляции имён (если тест его найдёт) — в doc `WithView`.
- [x] Step 3: `task lint test` — PASS.

### Task 4: Propagator, ресурс, WithoutGlobal

**Files:** Modify `options.go`, `otelx.go`, `resource.go`. Test: `resource_test.go`, `otelx_test.go`.

**Interfaces:** Produces `func WithPropagator(p propagation.TextMapPropagator) Option`, `func WithResourceAttributes(attrs ...attribute.KeyValue) Option`, `func WithoutGlobal() Option`, `func (t *Telemetry) Propagator() propagation.TextMapPropagator`; `newResource(ctx, info, log, attrs []attribute.KeyValue, extra ...resource.Option)`.

- [x] Step 1: тесты: `TestPropagatorOption` (`WithPropagator(propagation.TraceContext{})` → `otel.GetTextMapPropagator().Fields()` == `["traceparent","tracestate"]`, `tel.Propagator()` тот же); `TestDefaultPropagatorAccessor` (без опции `Propagator().Fields()` содержит `baggage`); `TestResourceAttributesOverrideEnv` (`OTEL_RESOURCE_ATTRIBUTES=team=a`, опция `team=b` → `b`); `TestResourceAttributesServiceKeysWarn` (опция `service.name=x`, `service.version=y` → ресурс из `buildinfo`, в логе одна строка `otelx: resource attributes overridden by buildinfo` с `keys=[service.name service.version]`); `TestWithoutGlobal` (зафиксировать `otel.GetTracerProvider()`, `GetMeterProvider()`, `GetTextMapPropagator()`, error handler через `otel.Handle` в шпион → после `Setup(..., WithoutGlobal())` всё прежнее, шпион получает ошибку от `otel.Handle`); `TestDisabledWithoutGlobal` (Review Focus 5).
- [x] Step 2: реализация. Атрибуты опции — между `WithFromEnv`/`extra` и атрибутами `buildinfo`. Предупреждение — по образцу `OTEL_SERVICE_NAME`. `setGlobal` пропускается целиком при `WithoutGlobal`. Propagator по умолчанию — composite tracecontext+baggage, хранится в `Telemetry`.
- [x] Step 3: `task lint test` — PASS.

### Task 5: Документы

**Files:** Create `docs/adr/0005-config-contract-and-extension-points.md`. Modify `README.md`, `CHANGELOG.md`, `doc.go`, `example_test.go` (пример `WithSampler`, `ForceFlush`), `CLAUDE.md` (ссылка на ADR 0005 при необходимости).

- [x] Step 1: ADR 0005: контракт конфига; исключение для `OTEL_*` с таблицей из спецификации п.3; доля выборки (A, отвергнуты B, C); опции, владение, `WithoutGlobal`, `ForceFlush`; пробелы: лимиты спанов, `OTEL_METRICS_EXEMPLAR_FILTER`, `OTEL_GO_X_*`; отвергнутые подходы B и C к опциям; раздел «Проверено» с именами тестов.
- [x] Step 2: README: таблица пакета с новыми методами; таблица переменных (колонка «по умолчанию» — что подставляет `Setup`) и таблица «кто читает/чем перекрыть»; раздел «Точки расширения» с примером `WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(r)))`; раздел «Без `Setup`» и пример `WithoutGlobal`; `ForceFlush` для задач.
- [x] Step 3: CHANGELOG `[0.2.0] - <дата UTC>`: Добавлено, Изменено, «Что сделать руками» (поля `Config` пусты после `Load`; тексты ошибок; `core` v0.3.0); ссылки внизу.
- [x] Step 4: `task lint test tidy-check vuln` — PASS.
- [x] Step 5: проверка чистоты (`git diff` по `/Users/` и именам из `CLAUDE.local.md`), затем с согласия пользователя — ветка `feat/v0.2-config-contract-and-extension-points` от `origin/main`, коммит, push, PR; выпуск v0.2.0 workflow `release` после слияния.
