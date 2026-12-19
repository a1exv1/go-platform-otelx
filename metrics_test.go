package otelx

import (
	"context"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

var update = flag.Bool("update", false, "перезаписать golden-файлы")

func scrape(t *testing.T, tel *Telemetry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	tel.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", rec.Code)
	}
	body, _ := io.ReadAll(rec.Body)
	return string(body)
}

func TestPrometheusHandler(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "prometheus"})
	body := scrape(t, tel)
	for _, want := range []string{"go_goroutine_count", "process_cpu_seconds_total", "target_info"} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %s", want)
		}
	}
}

func TestNoGoCollectorDuplication(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "prometheus"})
	if body := scrape(t, tel); strings.Contains(body, "go_memstats_") {
		t.Error("client_golang Go collector must not be registered: duplicates OTel runtime metrics")
	}
}

func TestPrometheusNameTranslationGolden(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "prometheus"})
	m := tel.MeterProvider().Meter("golden")
	ctx := t.Context()

	h, _ := m.Float64Histogram("platform.pg.pool.acquire.duration", metric.WithUnit("s"))
	h.Record(ctx, 0.01)
	c, _ := m.Int64Counter("platform.test.requests", metric.WithUnit("{request}"))
	c.Add(ctx, 1, metric.WithAttributes(attribute.String("http.request.method", "GET")))
	u, _ := m.Int64UpDownCounter("platform.test.active", metric.WithUnit("1"))
	u.Add(ctx, 1)

	// Дашборды зависят и от имён метрик, и от имён меток: фиксируем тип каждой
	// метрики и набор меток каждой серии (без значений, они меняются).
	body := scrape(t, tel)
	typeRe := regexp.MustCompile(`(?m)^# TYPE ((?:platform_|target_info)\S*) (\S+)$`)
	// Метки target_info зависят от окружения (хост, процесс,
	// OTEL_RESOURCE_ATTRIBUTES): в golden только тип, обязательные — ниже.
	seriesRe := regexp.MustCompile(`(?m)^(platform_\S*?)\{(.*)\} `)
	labelRe := regexp.MustCompile(`(\w+)="`)
	var lines []string
	for _, mm := range typeRe.FindAllStringSubmatch(body, -1) {
		lines = append(lines, "# TYPE "+mm[1]+" "+mm[2])
	}
	for _, mm := range seriesRe.FindAllStringSubmatch(body, -1) {
		var keys []string
		for _, l := range labelRe.FindAllStringSubmatch(mm[2], -1) {
			keys = append(keys, l[1])
		}
		slices.Sort(keys)
		lines = append(lines, mm[1]+" "+strings.Join(keys, ","))
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	got := strings.Join(lines, "\n") + "\n"

	const golden = "testdata/prometheus-names.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("Prometheus names changed (dashboards will break):\n got:\n%s\nwant:\n%s", got, want)
	}
	info := regexp.MustCompile(`(?m)^target_info\{.*\}`).FindString(body)
	for _, l := range []string{"service_name=", "service_version=", "deployment_environment_name="} {
		if !strings.Contains(info, l) {
			t.Errorf("target_info lacks %s: %s", l, info)
		}
	}
	if !strings.Contains(got, "# TYPE platform_pg_pool_acquire_duration_seconds histogram") {
		t.Error("spec example name missing")
	}
}

// fakeMetricExporter запоминает выгруженные метрики.
type fakeMetricExporter struct {
	mu      sync.Mutex
	metrics []string
}

func (e *fakeMetricExporter) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(k)
}

func (e *fakeMetricExporter) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}

func (e *fakeMetricExporter) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			e.metrics = append(e.metrics, m.Name)
		}
	}
	return nil
}

func (e *fakeMetricExporter) ForceFlush(context.Context) error { return nil }
func (e *fakeMetricExporter) Shutdown(context.Context) error   { return nil }

func TestOTLPMetrics(t *testing.T) {
	exp := &fakeMetricExporter{}
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "otlp"}, WithMetricExporter(exp))
	c, _ := tel.MeterProvider().Meter("t").Int64Counter("platform.test.requests")
	c.Add(t.Context(), 1)
	if code := status(t, tel.MetricsHandler()); code != http.StatusNotFound {
		t.Errorf("MetricsHandler = %d, want 404 for otlp", code)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	exp.mu.Lock()
	defer exp.mu.Unlock()
	if !slices.Contains(exp.metrics, "platform.test.requests") {
		t.Errorf("exported metrics = %v", exp.metrics)
	}
}

func TestMetricsNone(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"})
	if code := status(t, tel.MetricsHandler()); code != http.StatusNotFound {
		t.Errorf("MetricsHandler = %d, want 404", code)
	}
}

// spyReader — ManualReader, считающий ForceFlush и Shutdown.
type spyReader struct {
	*sdkmetric.ManualReader
	mu                 sync.Mutex
	flushed, shutdowns int
}

func newSpyReader() *spyReader { return &spyReader{ManualReader: sdkmetric.NewManualReader()} }

// ForceFlush MeterProvider вызывает только у reader, которые его реализуют.
func (r *spyReader) ForceFlush(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushed++
	return nil
}

func (r *spyReader) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	r.shutdowns++
	r.mu.Unlock()
	return r.ManualReader.Shutdown(ctx)
}

func (r *spyReader) counts() (flushed, shutdowns int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushed, r.shutdowns
}

// collect возвращает метрики reader по имени.
func collect(t *testing.T, r sdkmetric.Reader) map[string]metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(t.Context(), &rm); err != nil {
		t.Fatalf("Collect() = %v", err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func TestMetricsNoneWithReader(t *testing.T) {
	r := newSpyReader()
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"}, WithMetricReader(r), WithMetricReader(nil))
	c, _ := tel.MeterProvider().Meter("t").Int64Counter("app.requests")
	c.Add(t.Context(), 1)
	if _, ok := collect(t, r)["app.requests"]; !ok {
		t.Error("own reader does not see the metric with MetricsExporter none")
	}
	if code := status(t, tel.MetricsHandler()); code != http.StatusNotFound {
		t.Errorf("MetricsHandler = %d, want 404", code)
	}
}

func TestMetricReaderAddsToPrometheus(t *testing.T) {
	r := newSpyReader()
	tel := setup(t, Config{TracesExporter: "none"}, WithMetricReader(r))
	c, _ := tel.MeterProvider().Meter("t").Int64Counter("app.requests")
	c.Add(t.Context(), 1)
	if _, ok := collect(t, r)["app.requests"]; !ok {
		t.Error("own reader does not see the metric")
	}
	if body := scrape(t, tel); !strings.Contains(body, "app_requests_total") {
		t.Error("/metrics lacks app_requests_total")
	}
}

func TestOwnedReaderFlushAndShutdown(t *testing.T) {
	r := newSpyReader()
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"}, WithMetricReader(r))
	if err := tel.ForceFlush(t.Context()); err != nil {
		t.Fatalf("ForceFlush() = %v", err)
	}
	if flushed, shutdowns := r.counts(); flushed != 1 || shutdowns != 0 {
		t.Errorf("after ForceFlush: flushed=%d shutdowns=%d, want 1 and 0", flushed, shutdowns)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if _, shutdowns := r.counts(); shutdowns != 1 {
		t.Errorf("after Shutdown: shutdowns=%d, want 1", shutdowns)
	}

	unused := newSpyReader()
	tel = setup(t, Config{Disabled: true}, WithMetricReader(unused))
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if _, shutdowns := unused.counts(); shutdowns != 1 {
		t.Errorf("reader unused with SDK disabled: shutdowns=%d, want 1", shutdowns)
	}
}

func bucketsView(name string, bounds ...float64) sdkmetric.View {
	return sdkmetric.NewView(sdkmetric.Instrument{Name: name},
		sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: bounds}})
}

func TestViewAppliesToAllReaders(t *testing.T) {
	r := newSpyReader()
	tel := setup(t, Config{TracesExporter: "none"}, WithMetricReader(r), WithView(bucketsView("app.latency", 1, 2)))
	h, _ := tel.MeterProvider().Meter("t").Float64Histogram("app.latency", metric.WithUnit("s"))
	h.Record(t.Context(), 1.5)

	m, ok := collect(t, r)["app.latency"]
	if !ok {
		t.Fatal("own reader lacks app.latency")
	}
	hist, _ := m.Data.(metricdata.Histogram[float64])
	if len(hist.DataPoints) != 1 || !slices.Equal(hist.DataPoints[0].Bounds, []float64{1, 2}) {
		t.Errorf("own reader bounds = %+v, want [1 2]", hist.DataPoints)
	}
	buckets := regexp.MustCompile(`(?m)^app_latency_seconds_bucket\{`).FindAllString(scrape(t, tel), -1)
	if len(buckets) != 3 { // 1, 2, +Inf
		t.Errorf("/metrics has %d app_latency_seconds buckets, want 3", len(buckets))
	}
}

func TestViewsAccumulate(t *testing.T) {
	r := newSpyReader()
	rename := func(from, to string) sdkmetric.View {
		return sdkmetric.NewView(sdkmetric.Instrument{Name: from}, sdkmetric.Stream{Name: to})
	}
	tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"}, WithMetricReader(r),
		WithView(rename("app.a", "app.a2")), WithView(rename("app.b", "app.b2"), nil))
	m := tel.MeterProvider().Meter("t")
	a, _ := m.Int64Counter("app.a")
	b, _ := m.Int64Counter("app.b")
	a.Add(t.Context(), 1)
	b.Add(t.Context(), 1)
	got := collect(t, r)
	for _, name := range []string{"app.a2", "app.b2"} {
		if _, ok := got[name]; !ok {
			t.Errorf("metric %s missing: views must accumulate", name)
		}
	}
}

// View, переименовывающий метрику, проходит трансляцию имён Prometheus.
func TestViewRenameWithPrometheus(t *testing.T) {
	view := sdkmetric.NewView(sdkmetric.Instrument{Name: "app.latency"}, sdkmetric.Stream{Name: "app.renamed"})
	tel := setup(t, Config{TracesExporter: "none"}, WithView(view))
	h, _ := tel.MeterProvider().Meter("t").Float64Histogram("app.latency", metric.WithUnit("s"))
	h.Record(t.Context(), 0.1)
	body := scrape(t, tel)
	if !strings.Contains(body, "# TYPE app_renamed_seconds histogram") || strings.Contains(body, "app_latency") {
		t.Errorf("/metrics after rename view:\n%s", regexp.MustCompile(`(?m)^# TYPE app.*$`).FindAllString(body, -1))
	}
}
