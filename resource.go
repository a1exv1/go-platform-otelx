package otelx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"

	"github.com/a1exv1/go-platform-core/buildinfo"
)

// newResource собирает resource без resource.Default(): schema URL един
// (semconv той же версии, что внутри sdk/resource), конфликта нет.
// Атрибуты buildinfo идут последними и перекрывают OTEL_SERVICE_NAME и
// OTEL_RESOURCE_ATTRIBUTES: источник правды для имени — SERVICE_NAME.
// process.command_args не собирается: в аргументах бывают секреты.
// extra — дополнительные опции перед атрибутами buildinfo (детекторы в тестах).
func newResource(ctx context.Context, info buildinfo.Info, log *slog.Logger, extra ...resource.Option) (*resource.Resource, error) {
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
	opts = append(opts, resource.WithAttributes(
		semconv.ServiceName(info.Name),
		semconv.ServiceVersion(info.Version),
		semconv.DeploymentEnvironmentNameKey.String(info.Environment),
	))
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
