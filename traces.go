package otelx

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// newTracerProvider создаёт провайдер трейсов. Sampler по умолчанию не
// задаётся: SDK читает OTEL_TRACES_SAMPLER сам (parentbased_always_on), а
// WithSampler важнее всего. Без экспортёра и своих процессоров провайдер по
// умолчанию не записывает корневые спаны: trace_id в логах остаётся.
func newTracerProvider(ctx context.Context, cfg Config, res *resource.Resource, o *options) (*sdktrace.TracerProvider, error) {
	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if cfg.TracesExporter == exporterOTLP {
		exp := o.spanExporter
		if exp == nil {
			var err error
			if exp, err = otlptracehttp.New(ctx); err != nil {
				return nil, fmt.Errorf("otelx: otlp trace exporter: %w", err)
			}
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	}
	for _, p := range o.spanProcessors {
		opts = append(opts, sdktrace.WithSpanProcessor(p))
	}
	switch {
	case o.sampler != nil:
		opts = append(opts, sdktrace.WithSampler(o.sampler))
	case cfg.TracesExporter != exporterOTLP && len(o.spanProcessors) == 0 && os.Getenv("OTEL_TRACES_SAMPLER") == "":
		// Записывать спаны некуда: для trace_id в логах хватает нерабочего
		// спана с валидным SpanContext. Решение вышестоящего сервиса (флаг
		// sampled) сохраняется. Явный OTEL_TRACES_SAMPLER важнее.
		opts = append(opts, sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.NeverSample())))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	o.tracesOwned = true
	o.spanExporterUsed = cfg.TracesExporter == exporterOTLP
	return tp, nil
}
