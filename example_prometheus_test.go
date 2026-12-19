package otelx_test

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/a1exv1/go-platform-core/buildinfo"
	otelx "github.com/a1exv1/go-platform-otelx"
)

// Переезд с client_golang и библиотеки, которые принимают
// prometheus.Registerer: реестр сервиса (не глобальный) отдаётся библиотеке
// и передаётся в Setup. Метрики отдаются под исходными именами рядом с
// метриками OTel.
func ExampleWithPrometheusGatherer() {
	reg := prometheus.NewRegistry()
	// Библиотека с опцией Registerer регистрирует свои метрики сама:
	// queue := queuelib.New(queuelib.WithRegisterer(reg))
	jobs := prometheus.NewCounter(prometheus.CounterOpts{Name: "queue_jobs_processed_total", Help: "Processed jobs."})
	reg.MustRegister(jobs)
	jobs.Add(3)

	tel, err := otelx.Setup(context.Background(), otelx.Config{TracesExporter: "none"},
		buildinfo.Info{Name: "orders"},
		otelx.WithPrometheusGatherer(reg),
		otelx.WithoutGlobal())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()

	rec := httptest.NewRecorder()
	tel.MetricsHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	for line := range strings.Lines(string(body)) {
		if strings.HasPrefix(line, "queue_jobs_processed_total ") {
			fmt.Print(line)
		}
	}
	// Output: queue_jobs_processed_total 3
}
