package otelx

import "errors"

// ErrGRPCProtocol — в поле протокола Config (OTEL_EXPORTER_OTLP_*PROTOCOL)
// задан grpc, а otelx поддерживает только http/protobuf.
var ErrGRPCProtocol = errors.New("otelx: OTLP over gRPC is not supported, use http/protobuf")
