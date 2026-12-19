package otelx

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// failingCollector отдаёт одну исправную метрику и одну ошибку сбора.
type failingCollector struct{ ok *prometheus.Desc }

func (c failingCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.ok }

func (c failingCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(c.ok, prometheus.GaugeValue, 1)
	ch <- prometheus.NewInvalidMetric(c.ok, errors.New("collector broken"))
}

func TestPrometheusHandlerPartialOnError(t *testing.T) {
	var buf bytes.Buffer
	reg := prometheus.NewRegistry()
	reg.MustRegister(failingCollector{ok: prometheus.NewDesc("platform_ok", "ok", nil, nil)})
	h := newPrometheusHandler(reg, reg, newErrorLogger(t.Context(), slog.New(slog.NewJSONHandler(&buf, nil))))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)

	if rec.Code != http.StatusOK {
		t.Errorf("code = %d, want 200: одна сломанная метрика не должна ронять весь /metrics", rec.Code)
	}
	if !strings.Contains(string(body), "platform_ok 1") {
		t.Errorf("исправные метрики должны отдаваться:\n%s", body)
	}
	if !strings.Contains(buf.String(), "collector broken") {
		t.Errorf("причина ошибки должна попасть в лог: %q", buf.String())
	}
	if !strings.Contains(string(body), "promhttp_metric_handler_errors_total") {
		t.Error("счётчик ошибок хендлера должен быть в /metrics")
	}
}
