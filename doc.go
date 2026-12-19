// Package otelx настраивает OpenTelemetry сервиса: провайдеры трейсов и
// метрик, propagator W3C (tracecontext + baggage), resource и вывод ошибок
// экспорта в slog.
//
// Настройка — стандартными переменными OTEL_*. Выбор экспортёров — поля
// [Config]; endpoint, заголовки, таймауты и sampler читают сами экспортёры и
// SDK. Поддерживается только OTLP по http/protobuf: gRPC-экспортёры и
// autoexport не используются.
//
// Из кода Setup расширяется опциями: свои процессоры спанов и reader метрик
// ([WithSpanProcessor], [WithMetricReader]), views ([WithView]), sampler
// ([WithSampler]), propagator ([WithPropagator]), атрибуты ресурса
// ([WithResourceAttributes]), экспортёры OTLP ([WithSpanExporter],
// [WithMetricExporter]). [Telemetry.ForceFlush] сбрасывает телеметрию без
// остановки — для приложений-задач.
//
// Ошибки экспорта (например, недоступен коллектор) пишутся в лог на уровне
// Warn: одинаковая ошибка — один раз в минуту, а число её повторов за эту
// минуту — итоговой строкой (suppressed) по её окончании или при Shutdown.
// Конфликт schema URL resource (сервис поднял otel/sdk с более новым semconv,
// чем у otelx) не мешает старту: пишется предупреждение.
//
// [Setup] — одно из двух мест платформы, меняющих глобальное состояние
// (глобальные провайдеры OTel). Вызывается только из main. С [WithoutGlobal]
// глобальное состояние не меняется: провайдеры и propagator передаются
// модулям опциями. Модули платформы от otelx не зависят, поэтому Setup можно
// не вызывать вовсе и поставить свои провайдеры.
package otelx
