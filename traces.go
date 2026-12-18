package otelx

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// newTracerProvider создаёт провайдер трейсов. Sampler не задаётся явно:
// SDK читает OTEL_TRACES_SAMPLER сам, по умолчанию parentbased_always_on.
// При none провайдер работает без экспортёра и по умолчанию не записывает
// корневые спаны: trace_id в логах остаётся.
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
	} else if os.Getenv("OTEL_TRACES_SAMPLER") == "" {
		// Без экспортёра записывать спаны незачем: для trace_id в логах хватает
		// нерабочего спана с валидным SpanContext. Решение вышестоящего
		// сервиса (флаг sampled) сохраняется. Явный OTEL_TRACES_SAMPLER важнее.
		opts = append(opts, sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.NeverSample())))
	}
	return sdktrace.NewTracerProvider(opts...), nil
}
