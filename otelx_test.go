package otelx

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/a1exv1/go-platform-core/buildinfo"
)

// Тесты меняют глобальное состояние OTel и окружение: без t.Parallel.

var testInfo = buildinfo.Info{Name: "svc", Version: "v1.2.3", Commit: "abc", Environment: "test"}

func restoreGlobals(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		otel.SetTracerProvider(tracenoop.NewTracerProvider())
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
		otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	})
}

func setup(t *testing.T, cfg Config, opts ...Option) *Telemetry {
	t.Helper()
	restoreGlobals(t)
	tel, err := Setup(t.Context(), cfg, testInfo, opts...)
	if err != nil {
		t.Fatalf("Setup() = %v", err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.WithoutCancel(t.Context())) })
	return tel
}

func status(t *testing.T, h http.Handler) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Code
}

func TestConfigValidate(t *testing.T) {
	for _, tc := range []struct {
		cfg     Config
		wantErr string
	}{
		{Config{TracesExporter: "otlp", MetricsExporter: "prometheus"}, ""},
		{Config{TracesExporter: "none", MetricsExporter: "otlp"}, ""},
		{Config{TracesExporter: "jaeger", MetricsExporter: "none"}, "TracesExporter"},
		{Config{TracesExporter: "none", MetricsExporter: "console"}, "MetricsExporter"},
	} {
		err := tc.cfg.Validate()
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("Validate(%+v) = %v, want %q", tc.cfg, err, tc.wantErr)
		}
	}
	restoreGlobals(t)
	if _, err := Setup(t.Context(), Config{TracesExporter: "jaeger", MetricsExporter: "none"}, testInfo); err == nil {
		t.Error("Setup() accepted invalid config")
	}
}

func TestProtocolValidation(t *testing.T) {
	t.Parallel()
	otlpBoth := Config{TracesExporter: "otlp", MetricsExporter: "otlp"}
	with := func(c Config, f func(*Config)) Config { f(&c); return c }
	for _, tc := range []struct {
		name    string
		cfg     Config
		wantErr string // подстрока; "" — без ошибки
		grpc    bool
	}{
		{"default", otlpBoth, "", false},
		{"general grpc", with(otlpBoth, func(c *Config) { c.Protocol = "grpc" }), "Protocol=grpc", true},
		{"signal overrides general", with(otlpBoth, func(c *Config) {
			c.Protocol, c.TracesProtocol, c.MetricsProtocol = "grpc", "http/protobuf", "http/protobuf"
		}), "", false},
		{"traces grpc case and space", with(otlpBoth, func(c *Config) { c.TracesProtocol = " GRPC " }), "TracesProtocol", true},
		{"http/json unsupported", with(otlpBoth, func(c *Config) { c.MetricsProtocol = "http/json" }), "MetricsProtocol", false},
		{"case-insensitive http/protobuf", with(otlpBoth, func(c *Config) { c.Protocol = "HTTP/Protobuf" }), "", false},
		{"grpc ignored without otlp", Config{TracesExporter: "none", MetricsExporter: "prometheus", Protocol: "grpc", MetricsProtocol: "grpc"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "http/protobuf") {
				t.Fatalf("Validate() = %v, want mention of %s and http/protobuf", err, tc.wantErr)
			}
			if errors.Is(err, ErrGRPCProtocol) != tc.grpc {
				t.Errorf("errors.Is(ErrGRPCProtocol) = %v, want %v", !tc.grpc, tc.grpc)
			}
		})
	}
}

func TestDisabled(t *testing.T) {
	tel := setup(t, Config{Disabled: true, TracesExporter: "otlp", MetricsExporter: "prometheus"})
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	defer span.End()
	if span.SpanContext().IsValid() {
		t.Error("span recorded with SDK disabled")
	}
	if code := status(t, tel.MetricsHandler()); code != http.StatusNotFound {
		t.Errorf("MetricsHandler = %d, want 404", code)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Errorf("Shutdown() = %v", err)
	}
}

func TestShutdownFlushesSpans(t *testing.T) {
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	tel := setup(t, Config{TracesExporter: "otlp", MetricsExporter: "none"}, WithSpanExporter(exp))
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	span.End()
	if tel.TracerProvider() != otel.GetTracerProvider() {
		t.Error("global TracerProvider not set")
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := exp.exported; n != 1 {
		t.Errorf("exported spans = %d, want 1", n)
	}
}

func TestTracesNone(t *testing.T) {
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	defer span.End()
	if !span.SpanContext().IsValid() {
		t.Error("span context invalid: trace_id in logs would not work")
	}
}

func TestPropagator(t *testing.T) {
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	fields := otel.GetTextMapPropagator().Fields()
	for _, f := range []string{"traceparent", "baggage"} {
		if !slices.Contains(fields, f) {
			t.Errorf("propagator fields %v lack %s", fields, f)
		}
	}
	_ = otel.GetTextMapPropagator()
}

func TestPropagatorOption(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"},
		WithPropagator(propagation.TraceContext{}), WithPropagator(nil))
	want := []string{"traceparent", "tracestate"}
	if got := otel.GetTextMapPropagator().Fields(); !slices.Equal(got, want) {
		t.Errorf("global propagator fields = %v, want %v", got, want)
	}
	if got := tel.Propagator().Fields(); !slices.Equal(got, want) {
		t.Errorf("Propagator().Fields() = %v, want %v", got, want)
	}
}

func TestDefaultPropagatorAccessor(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	if fields := tel.Propagator().Fields(); !slices.Contains(fields, "baggage") || !slices.Contains(fields, "traceparent") {
		t.Errorf("Propagator().Fields() = %v, want tracecontext and baggage", fields)
	}
}

// globals — снимок глобального состояния OTel с узнаваемыми значениями.
type globals struct {
	tp      *sdktrace.TracerProvider
	mp      *sdkmetric.MeterProvider
	handled *[]error
}

// installGlobals ставит узнаваемые глобальные провайдеры, propagator
// (только baggage) и обработчик ошибок; restoreGlobals их сбросит.
func installGlobals(t *testing.T) globals {
	t.Helper()
	restoreGlobals(t)
	g := globals{tp: sdktrace.NewTracerProvider(), mp: sdkmetric.NewMeterProvider(), handled: new([]error)}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		_ = g.tp.Shutdown(ctx)
		_ = g.mp.Shutdown(ctx)
	})
	otel.SetTracerProvider(g.tp)
	otel.SetMeterProvider(g.mp)
	otel.SetTextMapPropagator(propagation.Baggage{})
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { *g.handled = append(*g.handled, err) }))
	return g
}

func (g globals) check(t *testing.T) {
	t.Helper()
	if otel.GetTracerProvider() != g.tp {
		t.Error("global TracerProvider changed")
	}
	if otel.GetMeterProvider() != g.mp {
		t.Error("global MeterProvider changed")
	}
	if fields := otel.GetTextMapPropagator().Fields(); !slices.Equal(fields, []string{"baggage"}) {
		t.Errorf("global propagator changed: fields %v", fields)
	}
	otel.Handle(errors.New("probe"))
	if len(*g.handled) != 1 {
		t.Error("global error handler changed")
	}
}

func TestWithoutGlobal(t *testing.T) {
	g := installGlobals(t)
	tel, err := Setup(t.Context(), Config{TracesExporter: "none"}, testInfo, WithoutGlobal())
	if err != nil {
		t.Fatalf("Setup() = %v", err)
	}
	defer func() { _ = tel.Shutdown(t.Context()) }()
	g.check(t)
	if _, ok := tel.TracerProvider().(*sdktrace.TracerProvider); !ok {
		t.Errorf("TracerProvider() = %T, want SDK provider", tel.TracerProvider())
	}
	if _, ok := tel.MeterProvider().(*sdkmetric.MeterProvider); !ok {
		t.Errorf("MeterProvider() = %T, want SDK provider", tel.MeterProvider())
	}
}

func TestDisabledWithoutGlobal(t *testing.T) {
	g := installGlobals(t)
	tel, err := Setup(t.Context(), Config{Disabled: true}, testInfo, WithoutGlobal(), WithPropagator(propagation.TraceContext{}))
	if err != nil {
		t.Fatalf("Setup() = %v", err)
	}
	defer func() { _ = tel.Shutdown(t.Context()) }()
	g.check(t)
	if fields := tel.Propagator().Fields(); !slices.Equal(fields, []string{"traceparent", "tracestate"}) {
		t.Errorf("Propagator().Fields() = %v, want the WithPropagator one", fields)
	}
}

func TestDisabledAppliesPropagator(t *testing.T) {
	setup(t, Config{Disabled: true}, WithPropagator(propagation.TraceContext{}))
	if fields := otel.GetTextMapPropagator().Fields(); !slices.Equal(fields, []string{"traceparent", "tracestate"}) {
		t.Errorf("global propagator fields = %v, want WithPropagator one with SDK disabled", fields)
	}
}

func TestExportErrorsToSlog(t *testing.T) {
	var buf bytes.Buffer
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"},
		WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	otel.Handle(errors.New("export failed: x"))
	if out := buf.String(); !strings.Contains(out, `"level":"WARN"`) || !strings.Contains(out, "export failed: x") {
		t.Errorf("log = %q", out)
	}
}

func TestExportErrorsDeduplicated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf syncBuffer
		setup(t, Config{TracesExporter: "none", MetricsExporter: "none"},
			WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
		for range 12 { // коллектор недоступен: ошибка на каждой отправке раз в 5s
			otel.Handle(errors.New("export failed: connection refused"))
			<-time.After(5 * time.Second)
		}
		<-time.After(2 * time.Second)                                // t=62s: окно первой ошибки закрыто
		otel.Handle(errors.New("export failed: connection refused")) // новое окно
		otel.Handle(errors.New("other error"))
		lines := buf.lines()
		if len(lines) != 4 {
			t.Fatalf("got %d lines, want 4 (first, summary, new window, other):\n%s", len(lines), strings.Join(lines, "\n"))
		}
		if !strings.Contains(lines[1], `"suppressed":11`) {
			t.Errorf("summary line must report suppressed repeats: %s", lines[1])
		}
		if strings.Contains(lines[2], "suppressed") {
			t.Errorf("new window starts without suppressed: %s", lines[2])
		}
	})
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSpace(b.buf.String()), "\n")
}

// spyExporter отмечает вызов Shutdown.
type spyExporter struct {
	*tracetest.InMemoryExporter
	shutdown bool
	exported int
}

func (e *spyExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.exported += len(spans)
	return e.InMemoryExporter.ExportSpans(ctx, spans)
}

func (e *spyExporter) Shutdown(ctx context.Context) error {
	e.shutdown = true
	return e.InMemoryExporter.Shutdown(ctx)
}

func TestPartialSetupCleanup(t *testing.T) {
	restoreGlobals(t)
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	errMetrics := errors.New("metrics failed")
	failMetrics := func(o *options) {
		o.newMetrics = func(context.Context, Config, *resource.Resource, *options) (*sdkmetric.MeterProvider, http.Handler, error) {
			return nil, nil, errMetrics
		}
	}
	before := otel.GetTracerProvider()
	_, err := Setup(t.Context(), Config{TracesExporter: "otlp", MetricsExporter: "otlp"}, testInfo,
		WithSpanExporter(exp), failMetrics)
	if !errors.Is(err, errMetrics) {
		t.Fatalf("Setup() = %v", err)
	}
	if otel.GetTracerProvider() != before {
		t.Error("global TracerProvider changed by failed Setup")
	}
	if !exp.shutdown {
		t.Error("TracerProvider created before the failure was not shut down")
	}
}

func TestNilLoggerMeansDefault(t *testing.T) {
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"}, WithLogger(nil))
	otel.Handle(errors.New("export failed")) // не должно паниковать
}

func TestTracesNoneDoesNotRecord(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "")
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	defer span.End()
	if !span.SpanContext().IsValid() || span.IsRecording() {
		t.Errorf("valid=%v recording=%v, want valid non-recording span", span.SpanContext().IsValid(), span.IsRecording())
	}
}

func TestTracesNoneRespectsExplicitSampler(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	defer span.End()
	if !span.IsRecording() {
		t.Error("explicit OTEL_TRACES_SAMPLER must be respected")
	}
}

// blockingSpanExporter висит в Shutdown до отмены ctx (недоступный коллектор).
type blockingSpanExporter struct{ *tracetest.InMemoryExporter }

func (blockingSpanExporter) Shutdown(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// ctxMetricExporter запоминает, был ли ctx уже истёкшим в Shutdown.
type ctxMetricExporter struct {
	fakeMetricExporter
	expiredAtShutdown bool
}

func (e *ctxMetricExporter) Shutdown(ctx context.Context) error {
	e.expiredAtShutdown = ctx.Err() != nil
	return nil
}

func TestShutdownMetricsNotStarvedByTraces(t *testing.T) {
	mexp := &ctxMetricExporter{}
	tel := setup(t, Config{TracesExporter: "otlp", MetricsExporter: "otlp"},
		WithSpanExporter(blockingSpanExporter{tracetest.NewInMemoryExporter()}), WithMetricExporter(mexp))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_ = tel.Shutdown(ctx)
	if mexp.expiredAtShutdown {
		t.Error("metrics shutdown got an expired ctx: traces consumed the whole budget")
	}
}
