package otelx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Option настраивает Setup.
//
// Владение: процессоры, reader и экспортёры, переданные опциями, с вызова
// Setup принадлежат ему. После успешного Setup их останавливает
// [Telemetry.Shutdown] (и сбрасывает [Telemetry.ForceFlush]); если Setup
// вернул ошибку, они уже остановлены. Вызывающий сам их не останавливает.
// nil в опции означает то же, что отсутствие опции.
type Option func(*options)

type options struct {
	log            *slog.Logger
	spanExporter   sdktrace.SpanExporter
	metricExporter sdkmetric.Exporter
	spanProcessors []sdktrace.SpanProcessor
	metricReaders  []sdkmetric.Reader
	views          []sdkmetric.View
	sampler        sdktrace.Sampler
	propagator     propagation.TextMapPropagator
	resourceAttrs  []attribute.KeyValue
	noGlobal       bool
	promCollectors []prometheus.Collector
	promGatherers  []prometheus.Gatherer

	// Что из переданного опциями уже отдано провайдеру: его остановит
	// Shutdown провайдера. Остальное закрывает closeUnused.
	// closeMu защищает флаги: Shutdown могут вызвать одновременно.
	closeMu                                                         sync.Mutex
	spanExporterUsed, tracesOwned, metricExporterUsed, metricsOwned bool

	// errLog — общий обработчик ошибок телеметрии с ограничением частоты.
	errLog *errorLogger
	// newMetrics создаёт провайдер метрик; подменяется во внутренних тестах.
	newMetrics func(ctx context.Context, cfg Config, res *resource.Resource, o *options) (*sdkmetric.MeterProvider, http.Handler, error)
}

// closeUnused останавливает переданное опциями, что не досталось ни одному
// провайдеру (SDK выключен, экспортёр не выбран, Setup прервался).
func (o *options) closeUnused(ctx context.Context) error {
	o.closeMu.Lock()
	defer o.closeMu.Unlock()
	var errs []error
	if o.spanExporter != nil && !o.spanExporterUsed {
		errs = append(errs, o.spanExporter.Shutdown(ctx))
	}
	if !o.tracesOwned {
		for _, p := range o.spanProcessors {
			errs = append(errs, p.Shutdown(ctx))
		}
	}
	if o.metricExporter != nil && !o.metricExporterUsed {
		errs = append(errs, o.metricExporter.Shutdown(ctx))
	}
	if !o.metricsOwned {
		for _, r := range o.metricReaders {
			errs = append(errs, r.Shutdown(ctx))
		}
	}
	// Повторный вызов ничего не закрывает второй раз.
	o.spanExporterUsed, o.tracesOwned, o.metricExporterUsed, o.metricsOwned = true, true, true, true
	return errors.Join(errs...)
}

// WithLogger задаёт логгер для ошибок экспорта и предупреждений.
// По умолчанию slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		if l != nil { // nil — значение по умолчанию
			o.log = l
		}
	}
}

// WithSpanExporter задаёт экспортёр трейсов вместо OTLP-экспортёра из
// окружения. Используется при TracesExporter otlp (по умолчанию). Это
// штатный способ задать адрес, заголовки и TLS OTLP из кода
// (otlptracehttp.New с опциями) и подменить экспортёр в тестах.
func WithSpanExporter(e sdktrace.SpanExporter) Option {
	return func(o *options) { o.spanExporter = e }
}

// WithMetricExporter задаёт экспортёр метрик вместо OTLP-экспортёра из
// окружения. Используется при MetricsExporter otlp. Это штатный способ
// задать адрес, заголовки и TLS OTLP из кода (otlpmetrichttp.New с опциями)
// и подменить экспортёр в тестах.
func WithMetricExporter(e sdkmetric.Exporter) Option {
	return func(o *options) { o.metricExporter = e }
}

// WithSpanProcessor добавляет процессор спанов после процессора экспортёра;
// несколько вызовов добавляют процессоры по порядку. Работает и при
// TracesExporter none: тогда спаны получают только свои процессоры, а
// правило «без экспортёра корневые спаны не записываются» не действует.
// Так же задаются свои настройки пакетной отправки вместо OTEL_BSP_*:
// TracesExporter none и sdktrace.NewBatchSpanProcessor(exp, ...).
func WithSpanProcessor(p sdktrace.SpanProcessor) Option {
	return func(o *options) {
		if p != nil {
			o.spanProcessors = append(o.spanProcessors, p)
		}
	}
}

// WithMetricReader добавляет reader метрик к reader экспортёра; несколько
// вызовов добавляют reader по порядку. При MetricsExporter none провайдер
// работает только со своими reader (и не становится noop). Так же задаются
// свои интервал и тайм-аут отправки вместо OTEL_METRIC_EXPORT_*:
// MetricsExporter none и sdkmetric.NewPeriodicReader(exp, ...).
func WithMetricReader(r sdkmetric.Reader) Option {
	return func(o *options) {
		if r != nil {
			o.metricReaders = append(o.metricReaders, r)
		}
	}
}

// WithView добавляет views провайдеру метрик (границы гистограмм, отбор
// атрибутов, переименование). Views действуют на все reader, включая свои;
// несколько вызовов складываются по порядку.
//
// При MetricsExporter prometheus имя после view проходит ту же трансляцию,
// что и исходное (точки — в подчёркивания, суффиксы единицы и _total):
// view с Name "app.renamed" и единицей s даёт app_renamed_seconds.
func WithView(views ...sdkmetric.View) Option {
	return func(o *options) {
		for _, v := range views {
			if v != nil {
				o.views = append(o.views, v)
			}
		}
	}
}

// WithSampler задаёт sampler трейсов. Он важнее OTEL_TRACES_SAMPLER и
// OTEL_TRACES_SAMPLER_ARG и важнее правила «без экспортёра корневые спаны не
// записываются». Долю выборки из кода задают так:
// WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(r))).
func WithSampler(s sdktrace.Sampler) Option {
	return func(o *options) {
		if s != nil {
			o.sampler = s
		}
	}
}

// WithPropagator заменяет propagator по умолчанию (W3C tracecontext +
// baggage). Действует и при Disabled: контекст трассировки передаётся дальше
// и без SDK.
func WithPropagator(p propagation.TextMapPropagator) Option {
	return func(o *options) {
		if p != nil {
			o.propagator = p
		}
	}
}

// WithResourceAttributes добавляет атрибуты ресурса; несколько вызовов
// складываются по порядку. Они важнее детекторов и OTEL_RESOURCE_ATTRIBUTES.
// service.name, service.version и deployment.environment.name всегда берутся
// из buildinfo: такие ключи в опции перекрываются, о чём Setup пишет
// предупреждение.
func WithResourceAttributes(attrs ...attribute.KeyValue) Option {
	return func(o *options) { o.resourceAttrs = append(o.resourceAttrs, attrs...) }
}

// WithoutGlobal отключает регистрацию глобального состояния OTel: Setup не
// меняет глобальные провайдеры, propagator и обработчик ошибок. Сервис
// передаёт [Telemetry.TracerProvider], [Telemetry.MeterProvider] и
// [Telemetry.Propagator] модулям опциями. Ошибки экспорта SDK тогда идут в
// глобальный обработчик OTel, а не в логгер otelx.
func WithoutGlobal() Option {
	return func(o *options) { o.noGlobal = true }
}

// WithPrometheusCollectors добавляет коллекторы client_golang в
// [Telemetry.MetricsHandler] рядом с метриками OTel; несколько вызовов
// складываются. Это мост на время переезда с client_golang (цель — метрики
// через OTel Meter) и способ подключить библиотеку, которая отдаёт
// prometheus.Collector. Имена и метки отдаются как есть: без перевода,
// префиксов и меток ресурса. Реестр otelx наружу не отдаётся,
// prometheus.DefaultRegisterer не используется.
//
// Работает только при MetricsExporter prometheus; иначе (otlp, none,
// OTEL_SDK_DISABLED) коллекторы не вызываются, а Setup пишет одно
// предупреждение.
//
// Setup вызывает чужой код: Describe при регистрации и Collect при пробном
// сборе. Совпадение имени метрики с метрикой otelx (process_*, runtime-метрики
// OTel) или другого источника — ошибка Setup. Ошибка или паника в Collect не
// роняет ни Setup, ни выдачу: причина уходит в лог. Паника в Describe роняет
// процесс при Setup — client_golang вызывает Describe в своей горутине;
// коллектор, которому не доверяют, подключайте через [WithPrometheusGatherer]
// со своим реестром: там Register вызывает сервис.
//
// Коллекторы не останавливаются: у prometheus.Collector нет жизненного цикла.
func WithPrometheusCollectors(cs ...prometheus.Collector) Option {
	return func(o *options) {
		for _, c := range cs {
			if c != nil {
				o.promCollectors = append(o.promCollectors, c)
			}
		}
	}
}

// WithPrometheusGatherer добавляет в [Telemetry.MetricsHandler] метрики
// prometheus.Gatherer, которым владеет сервис, — обычно своего
// prometheus.NewRegistry(); несколько вызовов складываются. Так подключают
// библиотеку, которая принимает prometheus.Registerer, и весь реестр сервиса
// при переезде с client_golang. Условия и проверки — как у
// [WithPrometheusCollectors]: Setup один раз вызывает Gather, совпадение имён
// — ошибка Setup, ошибка и паника Gather не роняют ни Setup, ни выдачу.
func WithPrometheusGatherer(g prometheus.Gatherer) Option {
	return func(o *options) {
		if g != nil {
			o.promGatherers = append(o.promGatherers, g)
		}
	}
}
