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
	dto "github.com/prometheus/client_model/go"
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
		reader      sdkmetric.Reader
		handler     = notFound
		promSources []promSource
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
		if promSources, err = newPrometheusSources(reg, o); err != nil {
			return nil, nil, err
		}
		gatherers := make(prometheus.Gatherers, len(promSources))
		for i, src := range promSources {
			gatherers[i] = src
		}
		handler = newPrometheusHandler(gatherers, reg, o.errLog)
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
	// После runtime.Start: runtime-метрики OTel участвуют в проверке имён.
	if err := checkPrometheusConflicts(promSources, o.errLog); err != nil {
		return nil, nil, errors.Join(err, mp.Shutdown(ctx))
	}
	return mp, handler, nil
}

// promSource — источник /metrics с именем для текстов ошибок.
type promSource struct {
	name string
	g    prometheus.Gatherer
}

// Gather собирает метрики источника. Паника стороннего Gatherer становится
// ошибкой: она не роняет ни Setup, ни выдачу метрик OTel. Панику в Collect
// коллектора перехватывает сам prometheus.Registry.
func (s promSource) Gather() (mfs []*dto.MetricFamily, err error) {
	defer func() {
		if r := recover(); r != nil {
			mfs, err = nil, fmt.Errorf("%s: panic: %v", s.name, r)
		}
	}()
	mfs, err = s.g.Gather()
	if err != nil {
		return mfs, fmt.Errorf("%s: %w", s.name, err)
	}
	return mfs, nil
}

// newPrometheusSources собирает источники /metrics: реестр otelx первым (при
// совпадении имён при сборе его метрики выигрывают), затем коллекторы из
// WithPrometheusCollectors — каждый в своём внутреннем реестре, чтобы
// конфликт между ними находила общая проверка имён, — затем gatherer'ы
// сервиса.
func newPrometheusSources(reg *prometheus.Registry, o *options) ([]promSource, error) {
	sources := []promSource{{name: "otelx", g: reg}}
	for i, c := range o.promCollectors {
		name := fmt.Sprintf("WithPrometheusCollectors #%d", i+1)
		own := prometheus.NewRegistry()
		if err := own.Register(c); err != nil {
			return nil, fmt.Errorf("otelx: prometheus: %s: %w", name, err)
		}
		sources = append(sources, promSource{name: name, g: own})
	}
	for i, g := range o.promGatherers {
		sources = append(sources, promSource{name: fmt.Sprintf("WithPrometheusGatherer #%d", i+1), g: g})
	}
	return sources, nil
}

// checkPrometheusConflicts один раз собирает каждый источник и сравнивает
// имена семейств метрик. Совпадение — ошибка Setup с именем метрики.
// Инструменты OTel, созданные после Setup, здесь не видны: такой конфликт
// обнаружится при сборе (выиграет OTel, ошибка уйдёт в лог). Ошибки сбора
// Setup не роняют — сбой источника может быть временным, — а идут в лог.
func checkPrometheusConflicts(sources []promSource, errLog *errorLogger) error {
	owner := map[string]string{}
	var errs []error
	var processHint, handlerHint bool
	for _, s := range sources {
		mfs, err := s.Gather()
		if err != nil {
			errLog.Handle(fmt.Errorf("otelx: prometheus: %w", err))
		}
		for _, mf := range mfs {
			name := mf.GetName()
			first, ok := owner[name]
			if !ok {
				owner[name] = s.name
				continue
			}
			errs = append(errs, fmt.Errorf("otelx: prometheus metric %q from %s conflicts with %s", name, s.name, first))
			processHint = processHint || (first == "otelx" && strings.HasPrefix(name, "process_"))
			handlerHint = handlerHint || (first == "otelx" && strings.HasPrefix(name, "promhttp_metric_handler_errors"))
		}
	}
	if processHint {
		errs = append(errs, errors.New("otelx: remove collectors.NewProcessCollector from the service registry: otelx already exports process_* metrics"))
	}
	if handlerHint {
		errs = append(errs, errors.New("otelx: do not pass the service registry as promhttp.HandlerOpts.Registry: otelx serves /metrics and registers promhttp_metric_handler_errors_total"))
	}
	return errors.Join(errs...)
}

// newPrometheusHandler отдаёт /metrics из g, служебные метрики хендлера
// регистрируются в reg. Ошибка одного коллектора не
// роняет весь ответ в 500 (ContinueOnError): исправные метрики отдаются,
// причина уходит в лог через errLog (с ограничением частоты), а число ошибок
// видно в promhttp_metric_handler_errors_total.
func newPrometheusHandler(g prometheus.Gatherer, reg *prometheus.Registry, errLog *errorLogger) http.Handler {
	return promhttp.HandlerFor(g, promhttp.HandlerOpts{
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
