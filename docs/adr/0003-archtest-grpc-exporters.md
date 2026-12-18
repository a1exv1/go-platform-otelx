# 0003. Запрет gRPC-экспортёров OTLP в archtest и depguard

Статус: принято (по итогам разбора пакета с пользователем) · 2026-12-17

**Перенесено** из [go-platform-core, ADR 0011](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0011-archtest-grpc-exporters.md) вместе с пакетом `otelx` (2026-12-18, [ADR 0004](0004-separate-module.md)). Текст не менялся, кроме ссылок между перенесёнными ADR: номера ADR, ссылки и пути в нём — репозитория `core` на момент `core` v0.1.0. Соответствие номеров: core 0002 → 0001, core 0010 → 0002, core 0011 → 0003; ADR 0001, 0005, 0012 и другие — в `core`. `internal/archtest` в тексте — нынешний `internal/archtest` этого репозитория.

Уточняет [ADR 0002 core](0001-grpc-via-otlptracehttp.md).

## Контекст

ADR 0002 разрешает gRPC в графе `otelx` только транзитивно через `otlptracehttp`. Обе защиты пропускали `otlptracegrpc`:

- в `internal/archtest` список разрешённых импортёров gRPC содержал префикс `go.opentelemetry.io/otel/exporters/otlp/otlptrace/`, под который попадает и `otlptracegrpc`;
- depguard запрещал `google.golang.org/grpc` и `autoexport`, но не сами gRPC-экспортёры.

Проверено на копии репозитория с импортом `otlptracegrpc` в `otelx`: `archtest` — `ok`, `golangci-lint` — без замечаний depguard, в графе `otelx` 66 пакетов `google.golang.org/grpc`.

Отдельное наблюдение: при пустом импорте (`import _ "..."`) замечание depguard скрывалось замечанием revive `blank-imports` на той же строке (`uniq-by-line` golangci-lint). Проверка повторена с именованным импортом.

## Решения

1. В archtest префикс сужен до `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp/`.
2. В depguard (правило `platform`) запрещены `otlptracegrpc`, `otlpmetricgrpc`, `otlploggrpc`. Соглашения платформы обновлены (core и template).
3. Если пакета `otelx` нет, `TestGRPCOnlyViaOTLPTrace` падает, а не пропускается: иначе переименование пакета молча отключило бы проверку.
4. `go list -deps` выполняется один раз на пакет тестов (`sync.OnceValues`).

## Проверено

На той же копии после изменений: `TestGRPCOnlyViaOTLPTrace` падает с `otlptracegrpc импортирует gRPC`, depguard — `import '.../otlptracegrpc' is not allowed from list 'platform'`. Со старым `.golangci.yml` — 0 замечаний. В репозитории `go test -race ./...` и `golangci-lint run ./...` чистые.
