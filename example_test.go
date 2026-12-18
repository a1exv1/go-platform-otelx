package otelx_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/a1exv1/go-platform-core/buildinfo"
	otelx "github.com/a1exv1/go-platform-otelx"
)

func ExampleSetup() {
	ctx := context.Background()
	info := buildinfo.Info{Name: "orders", Version: "v1.0.0", Environment: "local"}

	// Локально без коллектора: трейсы без экспорта, метрики — Prometheus.
	tel, err := otelx.Setup(ctx, otelx.Config{TracesExporter: "none", MetricsExporter: "prometheus"}, info)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(sctx)
	}()

	rec := httptest.NewRecorder()
	tel.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	fmt.Println("GET /metrics:", rec.Code)
	// Output: GET /metrics: 200
}
