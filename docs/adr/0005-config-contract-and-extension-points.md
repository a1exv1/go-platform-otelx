# 0005. Контракт конфига и точки расширения `Setup`

Статус: принято · 2026-12-19

Основание: [ADR 0016 go-platform-core](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0016-config-defaults-in-code.md) (контракт конфига) и [ADR 0017 go-platform-core](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0017-lifecycle-workers-and-tasks.md) (приложения-задачи). Дизайн — [спецификация 2026-12-19](../superpowers/specs/2026-12-19-otelx-config-contract-and-extension-points-design.md), согласована с сессией `go-platform-template`.

## Контекст

- Умолчания `otelx.Config` жили в тегах `envDefault` (`OTEL_SDK_DISABLED`, `OTEL_TRACES_EXPORTER=otlp`, `OTEL_METRICS_EXPORTER=prometheus`). Структура, заполненная не из окружения, оставалась без них, и `Validate` её отвергал.
- `Setup` был закрытым: из кода подменялись только экспортёры (для тестов) и логгер, глобальные провайдеры регистрировались всегда, сбросить телеметрию без остановки было нельзя.

## Решения

### Контракт конфига

1. Теги `env` в `Config` — только имена стандартных переменных; имена не меняются и не префиксуются.
2. Нулевое значение — умолчание, его подставляет `Setup`: пустой `TracesExporter` — `otlp`, пустой `MetricsExporter` — `prometheus`, пустые протоколы — `http/protobuf`. `Disabled` уже инвертирован, нуль — «включено». `Validate` принимает нулевые значения и проверяет протокол по действующему экспортёру.
3. `Validate` называет поле Go (`otelx: TracesExporter "jaeger": want otlp or none`, `TracesProtocol`, `Protocol`). `ErrGRPCProtocol` остаётся сторожевой; тексты вокруг неё не контракт.
4. Действующие значения у `Telemetry` не публикуются: умолчания описаны в документации `Config`. Геттер можно добавить совместимо.

### Доля выборки

Поля в `Config` нет. Из окружения sampler строит SDK по стандарту (`OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG`); значимый нуль решён стандартом, указатель не нужен. Из кода — `WithSampler`. Приоритет: `WithSampler` > окружение > правило «`OTEL_TRACES_EXPORTER=none` → `ParentBased(NeverSample)`».

Отвергнуто: поле `*float64` на `OTEL_TRACES_SAMPLER_ARG` (меняет смысл стандартной переменной: без `OTEL_TRACES_SAMPLER` она по стандарту игнорируется; конфликт с `always_off`); своя переменная вне `OTEL_*` (дубль стандарта).

### Исключение: переменные, которые читает не `Config`

Правило платформы — библиотека читает конфиг только из переданной структуры. Стандартные `OTEL_*` — контракт экосистемы, их читают SDK и экспортёры из окружения процесса сами; это исключение действует только для них. Проверено по исходникам otel v1.48.0, `sdk/metric` v1.48.0, `otlptracehttp`/`otlpmetrichttp` v1.48.0, `exporters/prometheus` v0.70.0, `contrib/instrumentation/runtime` v0.73.0 и `otelx` v0.1.0.

| Переменная | Кто читает | Перекрытие из кода |
|---|---|---|
| `OTEL_SDK_DISABLED`, `OTEL_TRACES_EXPORTER`, `OTEL_METRICS_EXPORTER`, `OTEL_EXPORTER_OTLP_PROTOCOL`, `..._TRACES_PROTOCOL`, `..._METRICS_PROTOCOL` | `Config` | поле `Config` |
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | SDK; `otelx` смотрит `OTEL_TRACES_SAMPLER` для правила `none` | `WithSampler` |
| `OTEL_SERVICE_NAME` | SDK; `otelx` сравнивает с `SERVICE_NAME` для предупреждения | всегда перекрыта `buildinfo` |
| `OTEL_RESOURCE_ATTRIBUTES` | SDK | `WithResourceAttributes` |
| `OTEL_EXPORTER_OTLP_*` (endpoint, headers, timeout, compression, сертификаты, по сигналам, temporality и агрегация гистограмм метрик) | `otlptracehttp`, `otlpmetrichttp` | `WithSpanExporter`, `WithMetricExporter` |
| `OTEL_BSP_*` | SDK, batch-процессор | `OTEL_TRACES_EXPORTER=none` + `WithSpanProcessor(sdktrace.NewBatchSpanProcessor(exp, ...))` |
| `OTEL_METRIC_EXPORT_INTERVAL`, `..._TIMEOUT`, `..._MAX_BATCH_SIZE` | SDK, periodic reader | `OTEL_METRICS_EXPORTER=none` + `WithMetricReader(sdkmetric.NewPeriodicReader(exp, ...))` |
| `OTEL_SPAN_*_LIMIT`, `OTEL_ATTRIBUTE_*_LIMIT`, `OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT`, `OTEL_LINK_ATTRIBUTE_COUNT_LIMIT` | SDK | нет — пробел |
| `OTEL_METRICS_EXEMPLAR_FILTER` | SDK | нет — пробел |
| `OTEL_GO_X_*` | SDK, экспортёры | нет, намеренно: экспериментальные флаги Go SDK |
| `OTEL_PROPAGATORS` | никто | `WithPropagator` |

Пробелы (лимиты спанов, exemplar filter) остаются на окружении: опции для них добавляются совместимо, когда понадобятся.

### Опции и методы

| API | Поведение |
|---|---|
| `WithSpanProcessor(p)` | добавляет процессор после процессора экспортёра, по порядку; при `none` спаны идут только в свои процессоры, и правило `none → NeverSample` не действует |
| `WithMetricReader(r)` | добавляет reader к reader экспортёра; при `none` провайдер работает со своими reader и не становится noop |
| `WithView(views...)` | views на все reader, включая свои; вызовы складываются; при prometheus новое имя проходит ту же трансляцию (`app.renamed`, единица `s` → `app_renamed_seconds`) |
| `WithSampler(s)` | см. «Доля выборки» |
| `WithPropagator(p)` | заменяет tracecontext + baggage; действует и при `Disabled` |
| `WithResourceAttributes(attrs...)` | слои ресурса: детекторы → `OTEL_RESOURCE_ATTRIBUTES` → опция → `buildinfo`; пустые версия и среда `buildinfo` не перекрывают; перекрытые ключи `service.*`/`deployment.environment.name` — одно предупреждение `otelx: resource attributes overridden by buildinfo` со списком ключей |
| `WithoutGlobal()` | `Setup` не меняет глобальные провайдеры, propagator и обработчик ошибок; ошибки SDK тогда идут в глобальный обработчик OTel. Сам обработчик наружу пока не отдаётся |
| `WithSpanExporter`, `WithMetricExporter` | штатный способ задать OTLP из кода (адрес, заголовки, TLS), а не только тестовая подмена |
| `Telemetry.ForceFlush(ctx)` | сбрасывает трейсы и метрики параллельно, провайдеры продолжают работать; для задач (`lifecycle.Task`) и воркеров; итоговые строки лога ошибок не печатает — это делает `Shutdown` |
| `Telemetry.Propagator()` | действующий propagator, для передачи модулям при `WithoutGlobal` |

nil в опции — то же, что отсутствие опции.

**Владение.** Процессоры, reader и экспортёры из опций с вызова `Setup` принадлежат ему. После успешного `Setup` их останавливает `Telemetry.Shutdown`: отданное провайдеру — через `Shutdown` провайдера, неиспользованное (SDK выключен, экспортёр не выбран) — напрямую, один раз. Если `Setup` вернул ошибку, всё переданное уже остановлено. Вызывающий сам их не останавливает. `MeterProvider.ForceFlush` вызывает `ForceFlush` только у reader, которые его реализуют (у `ManualReader` его нет).

### Подходы к опциям провайдеров

- **Именованные опции (выбрано).** Каждая — одна точка расширения с описанным приоритетом относительно окружения и встроенной логики.
- **Сквозные `WithTracerProviderOptions`/`WithMeterProviderOptions` (отвергнуто).** Закрывают все пробелы сразу, но приоритеты неявные (`WithResource` в SDK сливается, `WithSampler` — последний выигрывает), правило `none` и порядок слоёв ресурса ломаются чужими опциями без возможности это проверить; API `otelx` становится зеркалом SDK.
- **Только `WithoutGlobal` и «собирай сам» (отвергнуто).** Сервису с одной своей настройкой пришлось бы повторить всё, что делает `Setup`: resource, registry Prometheus, трансляцию имён, лог ошибок.

## Последствия

- После `config.Load` без переменных `TracesExporter` и `MetricsExporter` пусты, а не `otlp`/`prometheus`. Раздел «Что сделать руками» — в CHANGELOG v0.2.0.
- Сервис может не вызывать `Setup` вовсе: модули платформы получают провайдеры опциями и от `otelx` не зависят (README, «Без `Setup`»).

## Проверено

- Конфиг: `TestValidateAcceptsZero`, `TestValidateNamesField`, `TestZeroConfigEqualsLoadDefaults` (`config.Load` из пустого окружения даёт `Config{}`, а он — otlp-трейсы), `TestZeroConfigServesPrometheus`.
- Sampler: `TestSamplerOverridesEnv`, `TestSamplerOverridesNoneRule`; поведение v0.1.0 без опции — `TestTracesNoneDoesNotRecord`, `TestTracesNoneRespectsExplicitSampler` без изменений.
- Процессоры и reader: `TestTracesNoneWithProcessorRecords`, `TestSpanProcessorAfterExporter`, `TestMetricsNoneWithReader`, `TestMetricReaderAddsToPrometheus`.
- Владение и сброс: `TestOwnedProcessorFlushAndShutdown`, `TestOwnedReaderFlushAndShutdown`, `TestForceFlushExportsSpans`, `TestForceFlushDisabled`, `TestShutdownClosesUnusedOptions`, `TestSetupErrorClosesOptions`, `TestConcurrentShutdown`, `TestPartialSetupCleanup`.
- Views: `TestViewAppliesToAllReaders`, `TestViewsAccumulate`, `TestViewRenameWithPrometheus`.
- Propagator, ресурс, глобальное состояние: `TestPropagatorOption`, `TestDefaultPropagatorAccessor`, `TestDisabledAppliesPropagator`, `TestResourceAttributesOverrideEnv`, `TestResourceAttributesServiceKeysWarn`, `TestEmptyBuildinfoDoesNotOverride`, `TestWithoutGlobal`, `TestDisabledWithoutGlobal` (провайдеры, propagator и обработчик ошибок после `Setup` прежние).
- Примеры: `ExampleWithSampler`, `ExampleWithoutGlobal`, `ExampleTelemetry_ForceFlush` (задача на `lifecycle.Task`).
- Проверка мутацией: если правило `none` применить при своих процессорах, падает `TestTracesNoneWithProcessorRecords`.
