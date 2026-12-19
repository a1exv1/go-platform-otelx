package otelx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

var promCfg = Config{TracesExporter: "none", MetricsExporter: "prometheus"}

// jobsCounter — сторонний счётчик client_golang с меткой, совпадающей по
// имени с меткой ресурса OTel (service_name).
func jobsCounter() *prometheus.CounterVec {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "legacy_jobs_total", Help: "jobs"}, []string{"queue", "service_name"})
	c.WithLabelValues("mail", "worker").Add(3)
	return c
}

func TestPrometheusCollectorsExposed(t *testing.T) {
	tel := setup(t, promCfg, WithPrometheusCollectors(jobsCounter()))
	m, _ := tel.MeterProvider().Meter("t").Int64Counter("platform.test.requests")
	m.Add(t.Context(), 1)

	body := scrape(t, tel)
	// Имя и метки — исходные: без перевода, префиксов и меток ресурса.
	if !strings.Contains(body, `legacy_jobs_total{queue="mail",service_name="worker"} 3`+"\n") {
		t.Errorf("сторонняя метрика должна отдаваться под исходным именем и с исходными метками:\n%s", body)
	}
	if !strings.Contains(body, "platform_test_requests_total") {
		t.Errorf("метрики OTel должны отдаваться рядом со сторонними:\n%s", body)
	}
}

func TestPrometheusGathererExposed(t *testing.T) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(jobsCounter())
	tel := setup(t, promCfg, WithPrometheusGatherer(reg))

	body := scrape(t, tel)
	if !strings.Contains(body, `legacy_jobs_total{queue="mail",service_name="worker"} 3`+"\n") {
		t.Errorf("метрика реестра сервиса должна отдаваться:\n%s", body)
	}
	if !strings.Contains(body, "go_goroutine_count") {
		t.Errorf("метрики OTel должны остаться:\n%s", body)
	}
}

func TestPrometheusCollectorsNilIgnored(t *testing.T) {
	setup(t, promCfg, WithPrometheusCollectors(nil), WithPrometheusGatherer(nil))
}

func TestPrometheusCollectorsRepeatedSetup(t *testing.T) {
	c := jobsCounter()
	reg := prometheus.NewRegistry()
	reg.MustRegister(prometheus.NewGauge(prometheus.GaugeOpts{Name: "legacy_queue_depth", Help: "depth"}))
	// Тот же коллектор и тот же реестр сервиса во втором Setup того же процесса.
	for range 2 {
		tel := setup(t, promCfg, WithPrometheusCollectors(c), WithPrometheusGatherer(reg))
		if body := scrape(t, tel); !strings.Contains(body, "legacy_jobs_total") || !strings.Contains(body, "legacy_queue_depth") {
			t.Fatalf("повторный Setup: метрика пропала:\n%s", body)
		}
	}
}

// setupErr вызывает Setup и ждёт ошибку.
func setupErr(t *testing.T, cfg Config, opts ...Option) error {
	t.Helper()
	restoreGlobals(t)
	tel, err := Setup(t.Context(), cfg, testInfo, opts...)
	if err == nil {
		_ = tel.Shutdown(context.WithoutCancel(t.Context()))
		t.Fatal("Setup() = nil, want error")
	}
	return err
}

func TestPrometheusConflictBetweenSources(t *testing.T) {
	a := prometheus.NewRegistry()
	a.MustRegister(jobsCounter())
	err := setupErr(t, promCfg, WithPrometheusCollectors(jobsCounter()), WithPrometheusGatherer(a))
	if !strings.Contains(err.Error(), `"legacy_jobs_total"`) {
		t.Errorf("ошибка должна называть метрику: %v", err)
	}
}

func TestPrometheusConflictWithinCollectors(t *testing.T) {
	err := setupErr(t, promCfg, WithPrometheusCollectors(jobsCounter(), jobsCounter()))
	if !strings.Contains(err.Error(), "legacy_jobs_total") {
		t.Errorf("ошибка должна называть метрику: %v", err)
	}
}

func TestPrometheusServiceProcessCollectorRejected(t *testing.T) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	err := setupErr(t, promCfg, WithPrometheusGatherer(reg))
	for _, want := range []string{`"process_`, "collectors.NewProcessCollector"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка должна содержать %q (имя метрики и подсказку): %v", want, err)
		}
	}
}

func TestPrometheusServiceGoCollectorAllowed(t *testing.T) {
	var buf syncBuffer
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector())
	tel := setup(t, promCfg, WithPrometheusGatherer(reg), WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	body := scrape(t, tel)
	// Старые имена client_golang живут рядом с runtime-метриками OTel на время переезда.
	for _, want := range []string{"go_goroutines ", "go_goroutine_count "} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
	if log := strings.Join(buf.lines(), ""); log != "" {
		t.Errorf("сторонний GoCollector не должен давать ошибок: %s", log)
	}
}

// nopConnector — драйвер БД без соединений: DBStatsCollector читает только sql.DB.Stats.
type nopConnector struct{}

func (nopConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("no connections")
}
func (nopConnector) Driver() driver.Driver { return nil }

func TestPrometheusDBStatsCollectorAllowed(t *testing.T) {
	db := sql.OpenDB(nopConnector{})
	t.Cleanup(func() { _ = db.Close() })
	tel := setup(t, promCfg, WithPrometheusCollectors(collectors.NewDBStatsCollector(db, "main")))
	if body := scrape(t, tel); !strings.Contains(body, `go_sql_open_connections{db_name="main"} 0`) {
		t.Errorf("метрики go_sql_* должны отдаваться:\n%s", body)
	}
}

// brokenCollector отдаёт только ошибку сбора.
type brokenCollector struct{ d *prometheus.Desc }

func (c brokenCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.d }
func (c brokenCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.NewInvalidMetric(c.d, errors.New("backend down"))
}

func TestPrometheusCollectErrorAtSetupLogged(t *testing.T) {
	var buf syncBuffer
	c := brokenCollector{prometheus.NewDesc("legacy_broken", "b", nil, nil)}
	setup(t, promCfg, WithPrometheusCollectors(c), WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	if !strings.Contains(strings.Join(buf.lines(), "\n"), "backend down") {
		t.Errorf("ошибка сбора при Setup должна попасть в лог: %v", buf.lines())
	}
}

func jsonLogger(buf *syncBuffer) Option {
	return WithLogger(slog.New(slog.NewJSONHandler(buf, nil)))
}

func TestPrometheusLateOTelConflict(t *testing.T) {
	var buf syncBuffer
	tel := setup(t, promCfg, WithPrometheusCollectors(jobsCounter()), jsonLogger(&buf))
	// Инструмент OTel, созданный после Setup, совпал по имени со сторонним.
	c, _ := tel.MeterProvider().Meter("t").Int64Counter("legacy.jobs")
	c.Add(t.Context(), 5)

	body := scrape(t, tel)
	if !strings.Contains(body, "legacy_jobs_total{otel_scope_name=\"t\"") {
		t.Errorf("при конфликте должна выиграть метрика OTel:\n%s", body)
	}
	if strings.Contains(body, `queue="mail"`) {
		t.Errorf("сторонняя метрика с тем же именем не должна попасть в выдачу:\n%s", body)
	}
	if log := strings.Join(buf.lines(), "\n"); !strings.Contains(log, "legacy_jobs_total") {
		t.Errorf("конфликт должен попасть в лог с именем метрики: %s", log)
	}
}

func TestPrometheusCollectErrorKeepsOTel(t *testing.T) {
	var buf syncBuffer
	c := brokenCollector{prometheus.NewDesc("legacy_broken", "b", nil, nil)}
	tel := setup(t, promCfg, WithPrometheusCollectors(c, jobsCounter()), jsonLogger(&buf))
	body := scrape(t, tel)
	for _, want := range []string{"go_goroutine_count", "legacy_jobs_total"} {
		if !strings.Contains(body, want) {
			t.Errorf("ошибка стороннего коллектора не должна убирать %s:\n%s", want, body)
		}
	}
	if !strings.Contains(strings.Join(buf.lines(), "\n"), "backend down") {
		t.Errorf("ошибка сбора должна попасть в лог: %v", buf.lines())
	}
}

// panicCollector паникует в Collect.
type panicCollector struct{ d *prometheus.Desc }

func (c panicCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.d }
func (panicCollector) Collect(chan<- prometheus.Metric)      { panic("collector exploded") }

// panicGatherer — Gatherer сервиса, который паникует.
type panicGatherer struct{}

func (panicGatherer) Gather() ([]*dto.MetricFamily, error) { panic("gatherer exploded") }

func TestPrometheusPanicsDoNotCrash(t *testing.T) {
	for name, opt := range map[string]Option{
		"collector": WithPrometheusCollectors(panicCollector{prometheus.NewDesc("legacy_panic", "p", nil, nil)}),
		"gatherer":  WithPrometheusGatherer(panicGatherer{}),
	} {
		t.Run(name, func(t *testing.T) {
			var buf syncBuffer
			tel := setup(t, promCfg, opt, jsonLogger(&buf)) // пробный сбор в Setup
			if body := scrape(t, tel); !strings.Contains(body, "go_goroutine_count") {
				t.Errorf("паника стороннего источника не должна убирать метрики OTel:\n%s", body)
			}
			if !strings.Contains(strings.Join(buf.lines(), "\n"), "exploded") {
				t.Errorf("паника должна попасть в лог: %v", buf.lines())
			}
		})
	}
}

// countingCollector считает вызовы Collect.
type countingCollector struct {
	d     *prometheus.Desc
	calls *int
}

func (c countingCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.d }
func (c countingCollector) Collect(ch chan<- prometheus.Metric) {
	*c.calls++
	ch <- prometheus.MustNewConstMetric(c.d, prometheus.GaugeValue, 1)
}

func TestPrometheusSourcesWithoutPrometheusExporter(t *testing.T) {
	for name, cfg := range map[string]Config{
		"otlp":     {TracesExporter: "none", MetricsExporter: "otlp"},
		"none":     {TracesExporter: "none", MetricsExporter: "none"},
		"disabled": {Disabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			var buf syncBuffer
			calls := 0
			c := countingCollector{prometheus.NewDesc("legacy_count", "c", nil, nil), &calls}
			opts := []Option{WithPrometheusCollectors(c), WithPrometheusGatherer(prometheus.NewRegistry()), jsonLogger(&buf)}
			if cfg.MetricsExporter == "otlp" {
				opts = append(opts, WithMetricExporter(&fakeMetricExporter{}))
			}
			tel := setup(t, cfg, opts...)
			if code := status(t, tel.MetricsHandler()); code != 404 {
				t.Errorf("MetricsHandler = %d, want 404", code)
			}
			if calls != 0 {
				t.Errorf("коллектор вызван %d раз, источники без Prometheus не собираются", calls)
			}
			lines := buf.lines()
			var warns []string
			for _, l := range lines {
				if strings.Contains(l, "prometheus") && strings.Contains(l, `"level":"WARN"`) {
					warns = append(warns, l)
				}
			}
			if len(warns) != 1 || !strings.Contains(warns[0], `"sources":2`) {
				t.Errorf("нужно одно предупреждение с числом источников, got %v", lines)
			}
		})
	}
}

func TestPrometheusServiceHandlerMetricsRejectedWithHint(t *testing.T) {
	reg := prometheus.NewRegistry()
	// Реестр, который сервис раньше отдавал своим обработчиком с HandlerOpts.Registry.
	_ = promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
	err := setupErr(t, promCfg, WithPrometheusGatherer(reg))
	for _, want := range []string{`"promhttp_metric_handler_errors_total"`, "HandlerOpts.Registry"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка должна содержать %q: %v", want, err)
		}
	}
}
