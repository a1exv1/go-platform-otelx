# 0004. `otelx` — отдельный модуль платформы

Статус: принято · 2026-12-18

Основание: ADR 0006 репозитория `go-platform-template` («Границы модулей: ядро без технологий, каждая технология — в своём модуле»). Замер и решения на стороне ядра — [ADR 0014 go-platform-core](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0014-otelx-extracted-to-own-module.md).

## Контекст

До `core` v0.2.0 пакет `otelx` жил в модуле `github.com/a1exv1/go-platform-core`. 11 из 12 прямых требований `go.mod` ядра были нужны только ему (OTel SDK, экспортёры, Prometheus-клиент, транзитивно gRPC и protobuf). Через MVS они становились минимальными версиями для любого потребителя ядра, а любое обновление OTel требовало выпуска ядра.

## Решения

1. **Модуль `github.com/a1exv1/go-platform-otelx`, пакет `otelx` в корне.** Код, тесты, `testdata` и API перенесены из `core` v0.1.0 без изменений. Версии зависимостей те же: OTel v1.48.0, экспортёр Prometheus v0.70.0, `contrib/instrumentation/runtime` v0.73.0, `client_golang` v1.25.0, `otlptranslator` v1.0.0 — на 2026-12-18 это последние версии в `proxy.golang.org`.
2. **Зависимость от ядра — только пакет `buildinfo`** (`Setup` принимает `buildinfo.Info`). Тест `Example_service` использует и другие пакеты ядра: это пример сборки сервиса, а не код пакета. Обратной зависимости нет: ядро не знает об `otelx`.
3. **Исключение из запрета gRPC** ([ADR 0001](0001-grpc-via-otlptracehttp.md)) теперь действует только в этом модуле. В ядре gRPC запрещён без исключений.
4. **`internal/archtest`** проверяет:
   - пакет `otelx` есть (иначе тест падает, а не пропускается);
   - из `core` пакет `otelx` импортирует (транзитивно) только `buildinfo`;
   - в графе `otelx` нет других модулей технологий платформы (`go-platform-httpserver`, `go-platform-pg` и т. п.);
   - gRPC импортируют только пакеты gRPC, grpc-gateway, genproto, `proto/otlp` и `otlptracehttp` ([ADR 0003](0003-archtest-grpc-exporters.md)).

   Правило depguard `local-otelx` в `.golangci.local.yml` проверяет прямые импорты: из `core` разрешён только `buildinfo`.
5. **Облик репозитория — как у `core`:** `README.md`, `CHANGELOG.md`, `LICENSE` (MIT), `CLAUDE.md`, `Taskfile.yml` с include общего CI [go-platform-ci](https://github.com/a1exv1/go-platform-ci) `v0.3.0`, `.golangci.local.yml`, `renovate.json` (пресет `library`), `.github/workflows/ci.yml` и `release.yml`. Устройство общего CI — [ADR 0013 go-platform-core](https://github.com/a1exv1/go-platform-core/blob/main/docs/adr/0013-shared-ci-go-platform-ci.md).

## Последствия

- Обновление OTel SDK и экспортёров — выпуск только `otelx`.
- Сервис с телеметрией требует два модуля: `core` и `otelx`. Версия `core` в `go.mod` `otelx` — минимальная для сервиса.
- До тега `core` модуль разрабатывается с `replace` или `go.work`, которые не коммитятся.
