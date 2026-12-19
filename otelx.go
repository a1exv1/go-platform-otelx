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
	tp         *sdktrace.TracerProvider // nil при OTEL_SDK_DISABLED
	mp         *sdkmetric.MeterProvider // nil при noop-метриках
	tracer     trace.TracerProvider
	meter      metric.MeterProvider
	propagator propagation.TextMapPropagator
	metrics    http.Handler
	errs       *errorLogger
	// closeUnused останавливает переданное опциями, что не досталось провайдерам.
	closeUnused func(context.Context) error
}

// Setup создаёт провайдеры по cfg и регистрирует их глобально вместе с
// propagator (по умолчанию W3C tracecontext + baggage) и обработчиком ошибок
// OTel, который пишет ошибки экспорта в slog на уровне Warn: одинаковая
// ошибка — один раз в минуту, число её повторов — итоговой строкой по
// окончании минуты или при Shutdown. С [WithoutGlobal] глобальное состояние
// не меняется. Если Setup вернул ошибку, глобальное состояние не изменено, а
// созданное и переданное опциями закрыто.
//
// Сбрасывайте телеметрию через [Telemetry.Shutdown] в defer в main.
func Setup(ctx context.Context, cfg Config, info buildinfo.Info, opts ...Option) (*Telemetry, error) {
	o := options{log: slog.Default(), newMetrics: newMeterProvider}
	for _, opt := range opts {
		opt(&o)
	}
	o.errLog = newErrorLogger(context.WithoutCancel(ctx), o.log)
	fail := func(err error) (*Telemetry, error) {
		return nil, errors.Join(err, o.closeUnused(context.WithoutCancel(ctx)))
	}
	if err := cfg.Validate(); err != nil {
		return fail(err)
	}
	cfg = cfg.resolve()
	if n := len(o.promCollectors) + len(o.promGatherers); n > 0 && (cfg.Disabled || cfg.MetricsExporter != exporterPrometheus) {
		// Обработчика /metrics нет: сторонние источники не собираются. Смена
		// OTEL_METRICS_EXPORTER не должна ронять сервис — только предупреждение.
		o.log.WarnContext(ctx, "otelx: prometheus collectors ignored: no Prometheus metrics handler",
			"metrics_exporter", cfg.MetricsExporter, "sdk_disabled", cfg.Disabled, "sources", n)
	}

	prop := o.propagator
	if prop == nil {
		prop = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
	}
	t := &Telemetry{
		tracer:      tracenoop.NewTracerProvider(),
		meter:       metricnoop.NewMeterProvider(),
		propagator:  prop,
		metrics:     http.NotFoundHandler(),
		errs:        o.errLog,
		closeUnused: o.closeUnused,
	}
	if cfg.Disabled {
		t.setGlobal(o.noGlobal)
		return t, nil
	}

	res, err := newResource(ctx, info, o.log, o.resourceAttrs)
	if err != nil {
		return fail(err)
	}
	tp, err := newTracerProvider(ctx, cfg, res, &o)
	if err != nil {
		return fail(err)
	}
	mp, handler, err := o.newMetrics(ctx, cfg, res, &o)
	if err != nil {
		return fail(errors.Join(err, tp.Shutdown(ctx)))
	}

	t.tp, t.tracer, t.metrics = tp, tp, handler
	if mp != nil {
		t.mp, t.meter = mp, mp
	}
	t.setGlobal(o.noGlobal)
	return t, nil
}

// setGlobal регистрирует провайдеры, propagator и обработчик ошибок OTel,
// если глобальная регистрация не отключена.
func (t *Telemetry) setGlobal(disabled bool) {
	if disabled {
		return
	}
	otel.SetErrorHandler(t.errs)
	otel.SetTextMapPropagator(t.propagator)
	otel.SetTracerProvider(t.tracer)
	otel.SetMeterProvider(t.meter)
}

// Shutdown сбрасывает накопленные данные и останавливает провайдеры вместе
// с процессорами, reader и экспортёрами, переданными опциями.
// Трейсы и метрики закрываются параллельно: недоступный коллектор трейсов
// не съедает бюджет, нужный для последней отправки метрик.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	// Shutdown провайдеров сам отправляет накопленное: ForceFlush не нужен.
	traceErr, metricErr := t.both(
		func(tp *sdktrace.TracerProvider) error { return tp.Shutdown(ctx) },
		func(mp *sdkmetric.MeterProvider) error { return mp.Shutdown(ctx) },
	)
	unusedErr := t.closeUnused(ctx)
	// Итоговые строки об ошибках, в том числе возникших при последней отправке.
	if t.errs != nil {
		t.errs.flush()
	}
	if err := errors.Join(traceErr, metricErr, unusedErr); err != nil {
		return fmt.Errorf("otelx: shutdown: %w", err)
	}
	return nil
}

// ForceFlush отправляет накопленные спаны и метрики, не останавливая
// провайдеры: трейсы и метрики параллельно, как в Shutdown. Нужен
// приложению-задаче (lifecycle.Task), которое должно отчитаться, не дожидаясь
// остановки остальных компонентов, и воркеру после порции работы. Перед
// Shutdown не нужен. При OTEL_SDK_DISABLED и noop-провайдерах возвращает nil.
func (t *Telemetry) ForceFlush(ctx context.Context) error {
	traceErr, metricErr := t.both(
		func(tp *sdktrace.TracerProvider) error { return tp.ForceFlush(ctx) },
		func(mp *sdkmetric.MeterProvider) error { return mp.ForceFlush(ctx) },
	)
	if err := errors.Join(traceErr, metricErr); err != nil {
		return fmt.Errorf("otelx: force flush: %w", err)
	}
	return nil
}

// both выполняет действие над провайдерами трейсов и метрик параллельно.
func (t *Telemetry) both(tf func(*sdktrace.TracerProvider) error, mf func(*sdkmetric.MeterProvider) error) (traceErr, metricErr error) {
	var wg sync.WaitGroup
	if t.tp != nil {
		wg.Go(func() { traceErr = tf(t.tp) })
	}
	if t.mp != nil {
		wg.Go(func() { metricErr = mf(t.mp) })
	}
	wg.Wait()
	return traceErr, metricErr
}

// MetricsHandler отдаёт метрики в формате Prometheus при
// OTEL_METRICS_EXPORTER=prometheus; иначе отвечает 404. Кроме метрик OTel и
// process_* отдаёт источники [WithPrometheusCollectors] и
// [WithPrometheusGatherer]; при совпадении имени с инструментом OTel,
// созданным после Setup, выигрывает OTel, а конфликт уходит в лог.
func (t *Telemetry) MetricsHandler() http.Handler { return t.metrics }

// TracerProvider возвращает провайдер трейсов (noop при OTEL_SDK_DISABLED).
func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tracer }

// MeterProvider возвращает провайдер метрик (noop при none без своих reader
// или OTEL_SDK_DISABLED).
func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.meter }

// Propagator возвращает propagator: из [WithPropagator] или W3C
// tracecontext + baggage. С [WithoutGlobal] его передают модулям опциями.
func (t *Telemetry) Propagator() propagation.TextMapPropagator { return t.propagator }
