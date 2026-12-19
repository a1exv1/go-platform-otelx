package otelx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"

	"github.com/a1exv1/go-platform-core/buildinfo"
)

// newResource собирает resource без resource.Default(): schema URL един
// (semconv той же версии, что внутри sdk/resource), конфликта нет.
// Атрибуты buildinfo идут последними и перекрывают OTEL_SERVICE_NAME и
// OTEL_RESOURCE_ATTRIBUTES: источник правды для имени — SERVICE_NAME.
// process.command_args не собирается: в аргументах бывают секреты.
// attrs (WithResourceAttributes) идут после env и перекрывают его; ключи,
// которые задаёт buildinfo, в attrs перекрываются с предупреждением.
// extra — дополнительные опции перед атрибутами buildinfo (детекторы в тестах).
func newResource(ctx context.Context, info buildinfo.Info, log *slog.Logger, attrs []attribute.KeyValue, extra ...resource.Option) (*resource.Resource, error) {
	if env := os.Getenv("OTEL_SERVICE_NAME"); env != "" && env != info.Name {
		log.LogAttrs(ctx, slog.LevelWarn, "otelx: OTEL_SERVICE_NAME differs from SERVICE_NAME, using SERVICE_NAME",
			slog.String("otel_service_name", env), slog.String("service_name", info.Name))
	}
	opts := []resource.Option{
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithProcessPID(),
		resource.WithProcessExecutableName(),
		resource.WithProcessExecutablePath(),
		resource.WithProcessOwner(),
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
		resource.WithProcessRuntimeDescription(),
		resource.WithFromEnv(),
	}
	opts = append(opts, extra...)
	if len(attrs) > 0 {
		opts = append(opts, resource.WithAttributes(attrs...))
	}
	// Пустые версия и среда (Info собран литералом, а не buildinfo.New) ничего
	// не перекрывают.
	own := []attribute.KeyValue{semconv.ServiceName(info.Name)}
	if info.Version != "" {
		own = append(own, semconv.ServiceVersion(info.Version))
	}
	if info.Environment != "" {
		own = append(own, semconv.DeploymentEnvironmentNameKey.String(info.Environment))
	}
	if keys := overridden(attrs, own); len(keys) > 0 {
		log.LogAttrs(ctx, slog.LevelWarn, "otelx: resource attributes overridden by buildinfo",
			slog.Any("keys", keys))
	}
	opts = append(opts, resource.WithAttributes(own...))
	res, err := resource.New(ctx, opts...)
	if err != nil {
		// Частичный resource (нет владельца процесса в scratch-образе,
		// опечатка в OTEL_RESOURCE_ATTRIBUTES) не должен мешать старту сервиса.
		// Как и конфликт schema URL: сервис поднял otel/sdk с более новым
		// semconv, чем у otelx (MVS). Атрибуты на месте, schema URL пуст.
		tolerable := errors.Is(err, resource.ErrPartialResource) || errors.Is(err, resource.ErrSchemaURLConflict)
		if !tolerable || res == nil {
			return nil, fmt.Errorf("otelx: resource: %w", err)
		}
		log.LogAttrs(ctx, slog.LevelWarn, "otelx: resource detected partially", slog.Any("err", err))
	}
	return res, nil
}

// overridden возвращает ключи attrs, которые перекрывает own, по порядку
// первого появления.
func overridden(attrs, own []attribute.KeyValue) []string {
	var keys []string
	for _, a := range attrs {
		k := string(a.Key)
		if slices.Contains(keys, k) {
			continue
		}
		if slices.ContainsFunc(own, func(o attribute.KeyValue) bool { return o.Key == a.Key }) {
			keys = append(keys, k)
		}
	}
	return keys
}
