package otelx

import (
	"errors"
	"fmt"
	"strings"
)

const (
	exporterOTLP       = "otlp"
	exporterPrometheus = "prometheus"
	exporterNone       = "none"
)

// Config — выбор экспортёров по стандартным переменным OTEL_*.
//
// Эти переменные — стандарт OpenTelemetry и никогда не префиксуются:
// сервис встраивает otelx.Config без envPrefix.
//
// Единственное намеренное отличие от стандарта: OTEL_METRICS_EXPORTER по
// умолчанию prometheus (в стандарте otlp), потому что метрики снимает
// Prometheus с debug-порта. Локально без коллектора задавайте
// OTEL_TRACES_EXPORTER=none.
type Config struct {
	Disabled        bool   `env:"OTEL_SDK_DISABLED" envDefault:"false"`
	TracesExporter  string `env:"OTEL_TRACES_EXPORTER" envDefault:"otlp"`        // otlp | none
	MetricsExporter string `env:"OTEL_METRICS_EXPORTER" envDefault:"prometheus"` // prometheus | otlp | none

	// Протокол OTLP. Сами экспортёры otelx всегда работают по http/protobuf;
	// поля нужны, чтобы явный grpc или http/json в окружении давал ошибку,
	// а не молча игнорировался. Сигнальная переменная важнее общей.
	Protocol        string `env:"OTEL_EXPORTER_OTLP_PROTOCOL"`
	TracesProtocol  string `env:"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"`
	MetricsProtocol string `env:"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"`
}

// Validate проверяет значения экспортёров.
func (c Config) Validate() error {
	var errs []error
	switch c.TracesExporter {
	case exporterOTLP, exporterNone:
	default:
		errs = append(errs, fmt.Errorf("otelx: OTEL_TRACES_EXPORTER %q: want otlp or none", c.TracesExporter))
	}
	switch c.MetricsExporter {
	case exporterPrometheus, exporterOTLP, exporterNone:
	default:
		errs = append(errs, fmt.Errorf("otelx: OTEL_METRICS_EXPORTER %q: want prometheus, otlp or none", c.MetricsExporter))
	}
	if c.TracesExporter == exporterOTLP {
		errs = append(errs, checkProtocol("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", c.TracesProtocol, c.Protocol))
	}
	if c.MetricsExporter == exporterOTLP {
		errs = append(errs, checkProtocol("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", c.MetricsProtocol, c.Protocol))
	}
	return errors.Join(errs...)
}

// checkProtocol проверяет итоговый протокол сигнала: сигнальная переменная,
// а если она пуста — общая OTEL_EXPORTER_OTLP_PROTOCOL.
func checkProtocol(signalEnv, signal, general string) error {
	env, v := signalEnv, strings.TrimSpace(signal)
	if v == "" {
		env, v = "OTEL_EXPORTER_OTLP_PROTOCOL", strings.TrimSpace(general)
	}
	switch {
	case v == "", strings.EqualFold(v, "http/protobuf"):
		return nil
	case strings.EqualFold(v, "grpc"):
		return fmt.Errorf("%w (%s=%s)", ErrGRPCProtocol, env, v)
	default:
		return fmt.Errorf("otelx: %s=%q is not supported, use http/protobuf", env, v)
	}
}
