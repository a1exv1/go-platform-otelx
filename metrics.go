package otelx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/otlptranslator"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// prometheusTranslation фиксирует трансляцию имён OTel → Prometheus
// (экранирование точек, суффиксы единиц и _total), чтобы обновление
// экспортёра не сломало дашборды. Пример:
// platform.pg.pool.acquire.duration (unit s) → platform_pg_pool_acquire_duration_seconds.
// Проверяется golden-тестом testdata/prometheus-names.golden.
var prometheusTranslation = otlptranslator.UnderscoreEscapingWithSuffixes

// newMeterProvider создаёт провайдер метрик и хендлер /metrics.
// nil-провайдер означает noop: экспортёр none и нет своих reader.
func newMeterProvider(ctx context.Context, cfg Config, res *resource.Resource, o *options) (*sdkmetric.MeterProvider, http.Handler, error) {
	notFound := http.NotFoundHandler()
	var (
		reader  sdkmetric.Reader
		handler = notFound
	)
	switch cfg.MetricsExporter {
	case exporterNone:
		if len(o.metricReaders) == 0 {
			return nil, notFound, nil
		}
	case exporterPrometheus:
		// Собственный registry вместо DefaultRegisterer: никаких глобальных
		// коллекторов. Go-коллектор client_golang не добавляется — его
		// заменяют runtime-метрики OTel; process_* OTel не даёт.
		reg := prometheus.NewRegistry()
		if err := reg.Register(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})); err != nil {
			return nil, nil, fmt.Errorf("otelx: process collector: %w", err)
		}
		exp, err := otelprom.New(otelprom.WithRegisterer(reg), otelprom.WithTranslationStrategy(prometheusTranslation))
		if err != nil {
			return nil, nil, fmt.Errorf("otelx: prometheus exporter: %w", err)
		}
		reader = exp
		handler = newPrometheusHandler(reg, o.errLog)
	case exporterOTLP:
		exp := o.metricExporter
		if exp == nil {
			var err error
			if exp, err = otlpmetrichttp.New(ctx); err != nil {
				return nil, nil, fmt.Errorf("otelx: otlp metric exporter: %w", err)
			}
		}
		reader = sdkmetric.NewPeriodicReader(exp)
	}

	opts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if reader != nil {
		opts = append(opts, sdkmetric.WithReader(reader))
	}
	for _, r := range o.metricReaders {
		opts = append(opts, sdkmetric.WithReader(r))
	}
	if len(o.views) > 0 {
		opts = append(opts, sdkmetric.WithView(o.views...))
	}
	mp := sdkmetric.NewMeterProvider(opts...)
	o.metricsOwned = true
	o.metricExporterUsed = cfg.MetricsExporter == exporterOTLP
	if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
		return nil, nil, errors.Join(fmt.Errorf("otelx: runtime metrics: %w", err), mp.Shutdown(ctx))
	}
	return mp, handler, nil
}

// newPrometheusHandler отдаёт /metrics из reg. Ошибка одного коллектора не
// роняет весь ответ в 500 (ContinueOnError): исправные метрики отдаются,
// причина уходит в лог через errLog (с ограничением частоты), а число ошибок
// видно в promhttp_metric_handler_errors_total.
func newPrometheusHandler(reg *prometheus.Registry, errLog *errorLogger) http.Handler {
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		ErrorHandling: promhttp.ContinueOnError,
		ErrorLog:      promErrorLog{errLog},
		Registry:      reg,
	})
}

// promErrorLog передаёт ошибки promhttp в errorLogger.
type promErrorLog struct{ l *errorLogger }

func (p promErrorLog) Println(v ...any) {
	msg := strings.TrimSuffix(fmt.Sprintln(v...), "\n")
	p.l.Handle(errors.New("otelx: prometheus: " + msg))
}
