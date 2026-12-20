# План: сторонние коллекторы Prometheus в `/metrics` (otelx v0.3.0)

Статус: выполнен, выпуск `v0.3.0`.

Решения — [ADR 0006](../../adr/0006-prometheus-collectors.md), согласован с сессией `go-platform-template`. Реализация по TDD: каждый шаг — сначала падающий тест, потом код, потом `task lint test`.

## Шаги

1. **Опции.** `WithPrometheusCollectors(cs ...prometheus.Collector)` и `WithPrometheusGatherer(g prometheus.Gatherer)` в `options.go`; `nil` пропускается, вызовы складываются.
2. **Выдача.** `newMeterProvider` (`metrics.go`): каждый коллектор регистрируется в своём внутреннем реестре (ошибка `Register` — ошибка `Setup`), обработчик собирает `prometheus.Gatherers{реестр otelx, внутренние реестры, gatherer'ы сервиса}`. Сбор стороннего `Gatherer` идёт через `recover`.
   Тесты: сторонний счётчик рядом с метриками OTel под исходным именем и с исходными метками (в том числе `service_name`); повторный `Setup` с тем же коллектором.
3. **Конфликты в `Setup`.** После `runtime.Start` — пробный сбор каждого источника, сравнение имён семейств; правило одно — совпадение имён (префиксы не резервируются). Ошибка называет метрику и источник, для `process_*` подсказывает убрать `collectors.NewProcessCollector`. Ошибки сбора при пробном сборе — в лог, не ошибка `Setup`.
   Тесты: конфликт двух сторонних; дубль внутри `WithPrometheusCollectors`; `NewProcessCollector` в реестре сервиса — ошибка с подсказкой; `NewGoCollector` и `go_sql_*` проходят.
4. **Поздний конфликт.** Инструмент OTel, созданный после `Setup`, совпал по имени со сторонней метрикой: в выдаче метрика OTel, в логе ошибка с именем метрики.
5. **Ошибки и паники.** Ошибка коллектора при сборе не ломает выдачу OTel и попадает в лог; паника в `Collect` и в `Gather` своего `Gatherer` — при пробном сборе и при выдаче — не роняет процесс.
6. **Без Prometheus.** `otlp`, `none`, `Disabled`: одно предупреждение в лог с числом источников и экспортёром, `MetricsHandler` — 404, коллекторы не вызываются.
7. **Документация.** Документация опций (вызов коллектора при `Setup`, паника в `Describe`), README «Переезд с `client_golang`», `ExampleWithPrometheusGatherer`, `CHANGELOG.md` 0.3.0, ADR 0006 — «принято».
8. **Проверка.** `task lint test tidy-check vuln`; golden-тест имён не изменился; `go.mod` без новых модулей в графе (`client_model` из indirect в direct — ADR 0006).
