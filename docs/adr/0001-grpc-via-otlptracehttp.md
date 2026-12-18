# 0001. gRPC приходит транзитивно через otlptracehttp: временное исключение

Статус: принято пользователем · 2026-12-16

**Перенесено** из [go-platform-core, ADR 0002](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0002-grpc-via-otlptracehttp.md) вместе с пакетом `otelx` (2026-12-18, [ADR 0004](0004-separate-module.md)). Текст не менялся, кроме ссылок между перенесёнными ADR: номера ADR, ссылки и пути в нём — репозитория `core` на момент `core` v0.1.0. Соответствие номеров: core 0002 → 0001, core 0010 → 0002, core 0011 → 0003; ADR 0001, 0005, 0012 и другие — в `core`. `internal/archtest` в тексте — нынешний `internal/archtest` этого репозитория.

## Контекст

Спецификация (раздел «Анти-цели») и соглашения (раздел «Зависимости») запрещают `google.golang.org/grpc` в библиотеках, в том числе транзитивно.

Проверка 2026-12-16 показала:
- `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp` v1.48.0 (последний) импортирует `go.opentelemetry.io/proto/otlp/collector/trace/v1`. В этом пакете лежат gRPC-стабы и grpc-gateway. В итоге в бинарь линкуются 66 пакетов `google.golang.org/grpc/...`, `grpc-gateway/v2` и `genproto`.
- `otlpmetrichttp` v1.48.0 уже переведён на `go.opentelemetry.io/proto/slim/otlp` и gRPC не тянет. Это сделано в PR open-telemetry/opentelemetry-go#9499 от 2026-11-27.
- В том же PR сказано, что `otlptracehttp` остаётся как есть: его v1 API раскрывает типы `proto/otlp`, и избавиться от gRPC можно только в новой мажорной версии. Общая задача — open-telemetry/opentelemetry-go#2579.

Альтернативы:
1. Свой OTLP/HTTP-экспортёр трейсов на `proto/slim`. Это 300–500 строк трансформации и разбор `OTEL_EXPORTER_OTLP_*`, которые придётся сопровождать самим.
2. Убрать OTLP-трейсы из `core`. Тогда сервис не получает трейсы «из коробки».

## Решение

Пользователь выбрал временное исключение.

- `otelx` использует `otlptracehttp` как есть.
- gRPC разрешён **только транзитивно и только через `otlptracehttp`**. Прямые импорты `google.golang.org/grpc` и `go.opentelemetry.io/contrib/exporters/autoexport` по-прежнему запрещены depguard.
- Тест `internal/archtest` проверяет:
  - в зависимостях пакетов, кроме `otelx`, нет `google.golang.org/grpc`;
  - в `otelx` gRPC импортируют только пакеты `google.golang.org/grpc/...`, `github.com/grpc-ecosystem/...`, `google.golang.org/genproto/...`, `go.opentelemetry.io/proto/otlp/...` и `go.opentelemetry.io/otel/exporters/otlp/otlptrace/...` (внутренний пакет экспортёра `otlptracehttp/internal/otlpconfig` сам импортирует `google.golang.org/grpc`). Если gRPC появится другим путём, тест упадёт.
- Пакеты `lifecycle`, `config`, `buildinfo`, `logx` и `health` от gRPC полностью свободны.

## Когда пересмотреть

Когда выйдет `otlptracehttp` v2 (или аналог на `proto/slim`), переходим на него, а исключение и проверку в `archtest` ужесточаем до «gRPC нет нигде». Renovate покажет новую мажорную версию.

## Последствия

- Соглашения в `template` (`docs/platform/conventions.md`, раздел «Зависимости») нужно дополнить этим исключением. Это оригинал, его правит пользователь или агент `template` по согласованию.
- Бинарь сервиса вырастет на несколько мегабайт. Поверхность для govulncheck тоже чуть больше, но анализируется только достижимый код.
