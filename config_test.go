package otelx

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/a1exv1/go-platform-core/config"
)

func TestValidateAcceptsZero(t *testing.T) {
	t.Parallel()
	if err := (Config{}).Validate(); err != nil {
		t.Errorf("Config{}.Validate() = %v", err)
	}
}

func TestValidateNamesField(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cfg  Config
		want string
		grpc bool
	}{
		{"traces exporter", Config{TracesExporter: "jaeger"}, "TracesExporter", false},
		{"metrics exporter", Config{MetricsExporter: "x"}, "MetricsExporter", false},
		{"general protocol with default otlp traces", Config{Protocol: "http/json"}, "Protocol", false},
		{"traces grpc", Config{TracesProtocol: "grpc"}, "TracesProtocol", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "OTEL_") {
				t.Fatalf("Validate() = %v, want field %s and no OTEL_ variable", err, tc.want)
			}
			if errors.Is(err, ErrGRPCProtocol) != tc.grpc {
				t.Errorf("errors.Is(ErrGRPCProtocol) = %v, want %v", !tc.grpc, tc.grpc)
			}
		})
	}
}

// Config, заполненный без загрузчика, равен загруженному из пустого окружения
// и работает с умолчаниями: otlp-трейсы и prometheus-метрики.
func TestZeroConfigEqualsLoadDefaults(t *testing.T) {
	loaded, err := config.Load[Config](config.WithEnvironment(map[string]string{}))
	if err != nil {
		t.Fatalf("config.Load() = %v", err)
	}
	if loaded != (Config{}) {
		t.Fatalf("config.Load() = %+v, want zero Config", loaded)
	}
	if err := config.Validate(&Config{}); err != nil {
		t.Fatalf("config.Validate(Config{}) = %v", err)
	}

	exp := &spyExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	tel := setup(t, Config{}, WithSpanExporter(exp))
	_, span := otel.Tracer("t").Start(t.Context(), "s")
	span.End()
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if n := exp.exported; n != 1 {
		t.Errorf("exported spans = %d, want 1 (default traces exporter otlp)", n)
	}
}

func TestZeroConfigServesPrometheus(t *testing.T) {
	tel := setup(t, Config{TracesExporter: "none"})
	if code := status(t, tel.MetricsHandler()); code != http.StatusOK {
		t.Errorf("MetricsHandler = %d, want 200 (default metrics exporter prometheus)", code)
	}
}
