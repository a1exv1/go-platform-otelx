package otelx

import (
	"context"
	"log/slog"
	"net/http"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Option настраивает Setup.
type Option func(*options)

type options struct {
	log            *slog.Logger
	spanExporter   sdktrace.SpanExporter
	metricExporter sdkmetric.Exporter
	// errLog — общий обработчик ошибок телеметрии с ограничением частоты.
	errLog *errorLogger
	// newMetrics создаёт провайдер метрик; подменяется во внутренних тестах.
	newMetrics func(ctx context.Context, cfg Config, res *resource.Resource, o *options) (*sdkmetric.MeterProvider, http.Handler, error)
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

// WithSpanExporter подменяет OTLP-экспортёр трейсов (для тестов).
// Используется при OTEL_TRACES_EXPORTER=otlp.
func WithSpanExporter(e sdktrace.SpanExporter) Option {
	return func(o *options) { o.spanExporter = e }
}

// WithMetricExporter подменяет OTLP-экспортёр метрик (для тестов).
// Используется при OTEL_METRICS_EXPORTER=otlp.
func WithMetricExporter(e sdkmetric.Exporter) Option {
	return func(o *options) { o.metricExporter = e }
}
