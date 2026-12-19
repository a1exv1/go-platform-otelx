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
// Нулевое значение поля означает значение по умолчанию, его подставляет
// [Setup] (контракт конфига платформы, ADR 0005):
//   - Disabled: false — SDK включён;
//   - TracesExporter: "" — otlp;
//   - MetricsExporter: "" — prometheus;
//   - Protocol, TracesProtocol, MetricsProtocol: "" — http/protobuf.
//
// Поэтому Config{} без загрузчика работает так же, как пустое окружение.
// После config.Load незаданные поля остаются пустыми.
//
// Единственное намеренное отличие от стандарта: метрики по умолчанию
// prometheus (в стандарте otlp), потому что их снимает Prometheus с
// debug-порта. Локально без коллектора задавайте OTEL_TRACES_EXPORTER=none.
//
// Остальные стандартные OTEL_* (endpoint, sampler, лимиты, интервалы) читают
// сами SDK и экспортёры; чем перекрыть каждую из кода — в README.
type Config struct {
	Disabled        bool   `env:"OTEL_SDK_DISABLED"`
	TracesExporter  string `env:"OTEL_TRACES_EXPORTER"`  // otlp | none
	MetricsExporter string `env:"OTEL_METRICS_EXPORTER"` // prometheus | otlp | none

	// Протокол OTLP. Сами экспортёры otelx всегда работают по http/protobuf;
	// поля нужны, чтобы явный grpc или http/json в окружении давал ошибку,
	// а не молча игнорировался. Протокол сигнала важнее общего.
	Protocol        string `env:"OTEL_EXPORTER_OTLP_PROTOCOL"`
	TracesProtocol  string `env:"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"`
	MetricsProtocol string `env:"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"`
}

// Validate проверяет значения экспортёров и протоколов. Нулевые значения
// допустимы. Ошибка называет поле Go, а не переменную окружения.
func (c Config) Validate() error {
	var errs []error
	switch c.TracesExporter {
	case "", exporterOTLP, exporterNone:
	default:
		errs = append(errs, fmt.Errorf("otelx: TracesExporter %q: want otlp or none", c.TracesExporter))
	}
	switch c.MetricsExporter {
	case "", exporterPrometheus, exporterOTLP, exporterNone:
	default:
		errs = append(errs, fmt.Errorf("otelx: MetricsExporter %q: want prometheus, otlp or none", c.MetricsExporter))
	}
	r := c.resolve()
	if r.TracesExporter == exporterOTLP {
		errs = append(errs, checkProtocol("TracesProtocol", c.TracesProtocol, c.Protocol))
	}
	if r.MetricsExporter == exporterOTLP {
		errs = append(errs, checkProtocol("MetricsProtocol", c.MetricsProtocol, c.Protocol))
	}
	return errors.Join(errs...)
}

// resolve подставляет значения по умолчанию вместо нулевых.
func (c Config) resolve() Config {
	if c.TracesExporter == "" {
		c.TracesExporter = exporterOTLP
	}
	if c.MetricsExporter == "" {
		c.MetricsExporter = exporterPrometheus
	}
	return c
}

// checkProtocol проверяет итоговый протокол сигнала: поле сигнала, а если
// оно пусто — общее поле Protocol.
func checkProtocol(signalField, signal, general string) error {
	field, v := signalField, strings.TrimSpace(signal)
	if v == "" {
		field, v = "Protocol", strings.TrimSpace(general)
	}
	switch {
	case v == "", strings.EqualFold(v, "http/protobuf"):
		return nil
	case strings.EqualFold(v, "grpc"):
		return fmt.Errorf("%w (%s=%s)", ErrGRPCProtocol, field, v)
	default:
		return fmt.Errorf("otelx: %s %q is not supported, use http/protobuf", field, v)
	}
}
