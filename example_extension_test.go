package otelx_test

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/a1exv1/go-platform-core/buildinfo"
	"github.com/a1exv1/go-platform-core/lifecycle"
	otelx "github.com/a1exv1/go-platform-otelx"
)

// Доля выборки из кода, когда конфиг загружается не из окружения: поля в
// Config для неё нет, WithSampler важнее OTEL_TRACES_SAMPLER.
func ExampleWithSampler() {
	ratio := 0.0 // из файла конфигурации сервиса; 0 — не выбирать корневые спаны
	tel, err := otelx.Setup(context.Background(), otelx.Config{MetricsExporter: "none"},
		buildinfo.Info{Name: "orders"},
		otelx.WithSpanExporter(tracetest.NewInMemoryExporter()),
		otelx.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		otelx.WithoutGlobal())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	_, span := tel.TracerProvider().Tracer("t").Start(context.Background(), "s")
	defer span.End()
	fmt.Println("recording:", span.IsRecording())
	// Output: recording: false
}

// Без глобальной регистрации провайдеры и propagator передаются модулям
// опциями (WithTracerProvider, WithMeterProvider, WithPropagator модуля).
func ExampleWithoutGlobal() {
	tel, err := otelx.Setup(context.Background(), otelx.Config{TracesExporter: "none", MetricsExporter: "none"},
		buildinfo.Info{Name: "orders"}, otelx.WithoutGlobal())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	fmt.Println("global changed:", otel.GetTracerProvider() == tel.TracerProvider())
	fields := tel.Propagator().Fields()
	slices.Sort(fields) // порядок полей составного propagator не определён
	fmt.Println("propagator fields:", fields)
	// Output:
	// global changed: false
	// propagator fields: [baggage traceparent tracestate]
}

// Приложение-задача отправляет телеметрию, как только работа сделана, не
// дожидаясь остановки остальных компонентов; Shutdown в defer остаётся.
func ExampleTelemetry_ForceFlush() {
	ctx := context.Background()
	exp := tracetest.NewInMemoryExporter() // в задаче — OTLP из окружения
	tel, err := otelx.Setup(ctx, otelx.Config{MetricsExporter: "none"}, buildinfo.Info{Name: "nightly-report"},
		otelx.WithSpanExporter(exp), otelx.WithoutGlobal())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(sctx)
	}()

	app := lifecycle.New(lifecycle.WorkerPreset())
	app.Add("report", lifecycle.Task(func(ctx context.Context) error {
		_, span := tel.TracerProvider().Tracer("report").Start(ctx, "build report")
		span.End()
		return tel.ForceFlush(ctx)
	}))
	fmt.Println("run:", app.Run(ctx))
	fmt.Println("exported spans:", len(exp.GetSpans()))
	// Output:
	// run: <nil>
	// exported spans: 1
}
