package otelx

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// spyProcessor считает вызовы процессора спанов.
type spyProcessor struct {
	mu                        sync.Mutex
	ended, flushed, shutdowns int
}

func (p *spyProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

func (p *spyProcessor) OnEnd(sdktrace.ReadOnlySpan) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended++
}

func (p *spyProcessor) ForceFlush(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flushed++
	return nil
}

func (p *spyProcessor) Shutdown(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shutdowns++
	return nil
}

func (p *spyProcessor) counts() (ended, flushed, shutdowns int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended, p.flushed, p.shutdowns
}

var tracesOnlyNone = Config{TracesExporter: "none", MetricsExporter: "none"}

func recording(t *testing.T) bool {
	t.Helper()
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	defer span.End()
	return span.IsRecording()
}

func TestSamplerOverridesEnv(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "always_off")
	setup(t, tracesOnlyNone, WithSampler(sdktrace.AlwaysSample()), WithSpanProcessor(&spyProcessor{}))
	if !recording(t) {
		t.Error("WithSampler must override OTEL_TRACES_SAMPLER")
	}
}

func TestSamplerOverridesNoneRule(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "")
	setup(t, tracesOnlyNone, WithSampler(sdktrace.AlwaysSample()))
	if !recording(t) {
		t.Error("WithSampler must override the none → ParentBased(NeverSample) rule")
	}
}

func TestTracesNoneWithProcessorRecords(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "")
	p := &spyProcessor{}
	setup(t, tracesOnlyNone, WithSpanProcessor(p))
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	span.End()
	if ended, _, _ := p.counts(); ended != 1 {
		t.Errorf("processor got %d spans, want 1: none rule must not apply with own processors", ended)
	}
}

func TestSpanProcessorAfterExporter(t *testing.T) {
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	p := &spyProcessor{}
	tel := setup(t, Config{MetricsExporter: "none"}, WithSpanExporter(exp), WithSpanProcessor(p), WithSpanProcessor(nil))
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	span.End()
	if err := tel.ForceFlush(t.Context()); err != nil {
		t.Fatalf("ForceFlush() = %v", err)
	}
	if ended, _, _ := p.counts(); ended != 1 || exp.exported != 1 {
		t.Errorf("processor ended=%d exporter exported=%d, want 1 and 1", ended, exp.exported)
	}
}

func TestOwnedProcessorFlushAndShutdown(t *testing.T) {
	p := &spyProcessor{}
	tel := setup(t, tracesOnlyNone, WithSpanProcessor(p))
	if err := tel.ForceFlush(t.Context()); err != nil {
		t.Fatalf("ForceFlush() = %v", err)
	}
	if _, flushed, shutdowns := p.counts(); flushed != 1 || shutdowns != 0 {
		t.Errorf("after ForceFlush: flushed=%d shutdowns=%d, want 1 and 0", flushed, shutdowns)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if _, _, shutdowns := p.counts(); shutdowns != 1 {
		t.Errorf("after Shutdown: shutdowns=%d, want 1", shutdowns)
	}
}

func TestForceFlushExportsSpans(t *testing.T) {
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	tel := setup(t, Config{MetricsExporter: "none"}, WithSpanExporter(exp))
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	span.End()
	if err := tel.ForceFlush(t.Context()); err != nil {
		t.Fatalf("ForceFlush() = %v", err)
	}
	if exp.exported != 1 || exp.shutdown {
		t.Errorf("exported=%d shutdown=%v, want 1 and false", exp.exported, exp.shutdown)
	}
}

func TestForceFlushDisabled(t *testing.T) {
	tel := setup(t, Config{Disabled: true})
	if err := tel.ForceFlush(t.Context()); err != nil {
		t.Errorf("ForceFlush() = %v, want nil", err)
	}
}

// Переданное опциями, но не доставшееся провайдеру, закрывает Shutdown.
func TestShutdownClosesUnusedOptions(t *testing.T) {
	p := &spyProcessor{}
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	tel := setup(t, Config{Disabled: true}, WithSpanProcessor(p), WithSpanExporter(exp))
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("second Shutdown() = %v", err)
	}
	if _, _, shutdowns := p.counts(); shutdowns != 1 || !exp.shutdown {
		t.Errorf("processor shutdowns=%d exporter shutdown=%v, want 1 and true", shutdowns, exp.shutdown)
	}

	unused := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	tel = setup(t, tracesOnlyNone, WithSpanExporter(unused))
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if !unused.shutdown {
		t.Error("span exporter unused with TracesExporter none was not shut down")
	}
}

func TestSetupErrorClosesOptions(t *testing.T) {
	restoreGlobals(t)
	p := &spyProcessor{}
	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	if _, err := Setup(t.Context(), Config{TracesExporter: "jaeger"}, testInfo, WithSpanProcessor(p), WithSpanExporter(exp)); err == nil {
		t.Fatal("Setup() accepted invalid config")
	}
	if _, _, shutdowns := p.counts(); shutdowns != 1 || !exp.shutdown {
		t.Errorf("invalid config: processor shutdowns=%d exporter shutdown=%v, want 1 and true", shutdowns, exp.shutdown)
	}

	p = &spyProcessor{}
	errMetrics := errors.New("metrics failed")
	failMetrics := func(o *options) {
		o.newMetrics = func(context.Context, Config, *resource.Resource, *options) (*sdkmetric.MeterProvider, http.Handler, error) {
			return nil, nil, errMetrics
		}
	}
	if _, err := Setup(t.Context(), tracesOnlyNone, testInfo, WithSpanProcessor(p), failMetrics); !errors.Is(err, errMetrics) {
		t.Fatalf("Setup() = %v", err)
	}
	if _, _, shutdowns := p.counts(); shutdowns != 1 {
		t.Errorf("metrics failure: processor shutdowns=%d, want 1", shutdowns)
	}
}

func TestConcurrentShutdown(t *testing.T) {
	p := &spyProcessor{}
	tel := setup(t, Config{Disabled: true}, WithSpanProcessor(p))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _ = tel.Shutdown(t.Context()) })
	}
	wg.Wait()
	if _, _, shutdowns := p.counts(); shutdowns != 1 {
		t.Errorf("concurrent Shutdown: processor shutdowns=%d, want 1", shutdowns)
	}
}
