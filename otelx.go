package otelx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/a1exv1/go-platform-core/buildinfo"
)

// Telemetry — настроенные провайдеры OTel.
type Telemetry struct {
	tp      *sdktrace.TracerProvider // nil при OTEL_SDK_DISABLED
	mp      *sdkmetric.MeterProvider // nil при noop-метриках
	tracer  trace.TracerProvider
	meter   metric.MeterProvider
	metrics http.Handler
	errs    *errorLogger
}

// Setup создаёт провайдеры по cfg и регистрирует их глобально вместе с
// propagator (W3C tracecontext + baggage) и обработчиком ошибок OTel, который
// пишет ошибки экспорта в slog на уровне Warn: одинаковая ошибка — один раз
// в минуту, число её повторов — итоговой строкой по окончании минуты или при
// Shutdown. Если Setup вернул ошибку,
// глобальное состояние не изменено, а созданное закрыто.
//
// Сбрасывайте телеметрию через [Telemetry.Shutdown] в defer в main.
func Setup(ctx context.Context, cfg Config, info buildinfo.Info, opts ...Option) (*Telemetry, error) {
	o := options{log: slog.Default(), newMetrics: newMeterProvider}
	for _, opt := range opts {
		opt(&o)
	}
	o.errLog = newErrorLogger(context.WithoutCancel(ctx), o.log)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if cfg.Disabled {
		t := &Telemetry{
			tracer:  tracenoop.NewTracerProvider(),
			meter:   metricnoop.NewMeterProvider(),
			metrics: http.NotFoundHandler(),
			errs:    o.errLog,
		}
		t.setGlobal()
		return t, nil
	}

	res, err := newResource(ctx, info, o.log)
	if err != nil {
		return nil, err
	}
	tp, err := newTracerProvider(ctx, cfg, res, &o)
	if err != nil {
		return nil, err
	}
	mp, handler, err := o.newMetrics(ctx, cfg, res, &o)
	if err != nil {
		return nil, errors.Join(err, tp.Shutdown(ctx))
	}

	t := &Telemetry{tp: tp, mp: mp, tracer: tp, meter: metricnoop.NewMeterProvider(), metrics: handler, errs: o.errLog}
	if mp != nil {
		t.meter = mp
	}
	t.setGlobal()
	return t, nil
}

// setGlobal регистрирует провайдеры, propagator и обработчик ошибок OTel.
func (t *Telemetry) setGlobal() {
	otel.SetErrorHandler(t.errs)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetTracerProvider(t.tracer)
	otel.SetMeterProvider(t.meter)
}

// Shutdown сбрасывает накопленные данные и останавливает провайдеры.
// Трейсы и метрики закрываются параллельно: недоступный коллектор трейсов
// не съедает бюджет, нужный для последней отправки метрик.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	// Shutdown провайдеров сам отправляет накопленное: ForceFlush не нужен.
	var traceErr, metricErr error
	var wg sync.WaitGroup
	if t.tp != nil {
		wg.Go(func() { traceErr = t.tp.Shutdown(ctx) })
	}
	if t.mp != nil {
		wg.Go(func() { metricErr = t.mp.Shutdown(ctx) })
	}
	wg.Wait()
	// Итоговые строки об ошибках, в том числе возникших при последней отправке.
	if t.errs != nil {
		t.errs.flush()
	}
	if err := errors.Join(traceErr, metricErr); err != nil {
		return fmt.Errorf("otelx: shutdown: %w", err)
	}
	return nil
}

// MetricsHandler отдаёт метрики в формате Prometheus при
// OTEL_METRICS_EXPORTER=prometheus; иначе отвечает 404.
func (t *Telemetry) MetricsHandler() http.Handler { return t.metrics }

// TracerProvider возвращает провайдер трейсов (noop при OTEL_SDK_DISABLED).
func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tracer }

// MeterProvider возвращает провайдер метрик (noop при none или OTEL_SDK_DISABLED).
func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.meter }
