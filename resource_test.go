package otelx

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"

	"github.com/a1exv1/go-platform-core/buildinfo"
)

func attrs(t *testing.T, opt ...attribute.KeyValue) (map[attribute.Key]string, string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	res, err := newResource(t.Context(), testInfo, slog.New(slog.NewJSONHandler(&buf, nil)), opt)
	if err != nil {
		t.Fatalf("newResource() = %v", err)
	}
	m := map[attribute.Key]string{}
	for _, kv := range res.Attributes() {
		m[kv.Key] = kv.Value.String()
	}
	return m, res.SchemaURL(), &buf
}

func TestResourceAttrs(t *testing.T) {
	m, schema, _ := attrs(t)
	for k, want := range map[attribute.Key]string{
		"service.name":                "svc",
		"service.version":             "v1.2.3",
		"deployment.environment.name": "test",
	} {
		if m[k] != want {
			t.Errorf("%s = %q, want %q", k, m[k], want)
		}
	}
	for _, k := range []attribute.Key{"host.name", "process.pid", "telemetry.sdk.name"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	if _, ok := m["process.command_args"]; ok {
		t.Error("process.command_args must not be exported: args may contain secrets")
	}
	if schema != semconv.SchemaURL {
		t.Errorf("schema = %q, want %q", schema, semconv.SchemaURL)
	}
}

func TestResourceOverridesEnv(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "other")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.name=x,k8s.pod.name=p")
	m, _, buf := attrs(t)
	if m["service.name"] != "svc" || m["k8s.pod.name"] != "p" {
		t.Errorf("service.name=%q k8s.pod.name=%q", m["service.name"], m["k8s.pod.name"])
	}
	if !strings.Contains(buf.String(), "OTEL_SERVICE_NAME") {
		t.Errorf("no warning about OTEL_SERVICE_NAME: %q", buf.String())
	}
}

func TestPartialResourceIsNotFatal(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "bad,k8s.pod.name=p")
	m, _, buf := attrs(t)
	if m["service.name"] != "svc" || m["k8s.pod.name"] != "p" {
		t.Errorf("service.name=%q k8s.pod.name=%q", m["service.name"], m["k8s.pod.name"])
	}
	if !strings.Contains(buf.String(), `"level":"WARN"`) {
		t.Errorf("partial resource must be logged as warning: %q", buf.String())
	}
}

// newerSchema имитирует детектор SDK, собранного с более новым semconv:
// сервис поднял otel/sdk, а otelx остался на старом semconv.
type newerSchema struct{}

func (newerSchema) Detect(context.Context) (*resource.Resource, error) {
	return resource.NewWithAttributes("https://opentelemetry.io/schemas/9.99.0",
		attribute.String("host.name", "h")), nil
}

func TestSchemaConflictIsNotFatal(t *testing.T) {
	var buf bytes.Buffer
	res, err := newResource(t.Context(), testInfo, slog.New(slog.NewJSONHandler(&buf, nil)), nil,
		resource.WithDetectors(newerSchema{}))
	if err != nil {
		t.Fatalf("newResource() = %v, want warning only", err)
	}
	if got, ok := res.Set().Value(semconv.ServiceNameKey); !ok || got.AsString() != "svc" {
		t.Errorf("service.name = %q", got.AsString())
	}
	if !strings.Contains(buf.String(), `"level":"WARN"`) || !strings.Contains(buf.String(), "Schema URL") {
		t.Errorf("schema conflict must be logged as warning: %q", buf.String())
	}
}

func TestResourceAttributesOverrideEnv(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "team=a,k8s.pod.name=p")
	m, _, buf := attrs(t, attribute.String("team", "b"), attribute.String("app.tier", "api"))
	if m["team"] != "b" || m["k8s.pod.name"] != "p" || m["app.tier"] != "api" {
		t.Errorf("team=%q k8s.pod.name=%q app.tier=%q, want b, p, api", m["team"], m["k8s.pod.name"], m["app.tier"])
	}
	if strings.Contains(buf.String(), "overridden") {
		t.Errorf("unexpected warning: %q", buf.String())
	}
}

func TestResourceAttributesServiceKeysWarn(t *testing.T) {
	m, _, buf := attrs(t,
		attribute.String("service.name", "x"), attribute.String("service.version", "y"),
		attribute.String("service.name", "z"), attribute.String("team", "b"))
	if m["service.name"] != "svc" || m["service.version"] != "v1.2.3" || m["team"] != "b" {
		t.Errorf("service.name=%q service.version=%q team=%q", m["service.name"], m["service.version"], m["team"])
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "otelx: resource attributes overridden by buildinfo") ||
		!strings.Contains(lines[0], `"keys":["service.name","service.version"]`) {
		t.Errorf("want one warning with keys [service.name service.version], got %q", buf.String())
	}
}

func TestEmptyBuildinfoDoesNotOverride(t *testing.T) {
	var buf bytes.Buffer
	res, err := newResource(t.Context(), buildinfo.Info{Name: "svc"}, slog.New(slog.NewJSONHandler(&buf, nil)),
		[]attribute.KeyValue{attribute.String("deployment.environment.name", "prod")})
	if err != nil {
		t.Fatalf("newResource() = %v", err)
	}
	if v, _ := res.Set().Value("deployment.environment.name"); v.AsString() != "prod" {
		t.Errorf("deployment.environment.name = %q, want prod", v.AsString())
	}
	if buf.Len() != 0 {
		t.Errorf("unexpected warning: %q", buf.String())
	}
}
