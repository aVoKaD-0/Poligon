# Этап 4: экспорт сценариев по опубликованному каталогу Platform

Исторический отчёт этапа 4. Следующий этап ML теперь завершён:
[INTEGRATION-STAGE6.md](INTEGRATION-STAGE6.md), актуальные зависимости — в machine status.

Зона изменений — только `intelligence/`, ветка `feature/ml-intelligence`.
Входная проверка от 02.12.2026 пройдена до правок:

| Компонент | Закреплённый опубликованный commit |
|---|---|
| Platform | 2bbe2ec03329b296c7d39db638314e9315b7bfb1 |
| Environment | dd89ab16af83b719a28d393bfcd46d75f4fa12c2 |
| Runner — ещё не подключён, будущий этап 5 | 75f2454a5ebdf8527fc316c51f9003599d301389 |

Каталог и реализация его регистрации вошли в Platform через `a9e9696`. Более свежий
HEAD `2bbe2ec` добавляет frontend-demo API и не меняет потребляемые каталог, валидаторы
или регистрацию. Этот демонстрационный API не использовался как доказательство
общей интеграции.

## Поставщик и точные источники

Источник: `platform/contracts/catalog/integration.v1.json` в закреплённом коммите.
SHA-256 его точных Git-байтов:
`6bdd25904dce9a3c054ee5e25063cb1b9a603f44da12759287cddfa52ff435d0`.
Проверены definition hashes, hashes схем и source contracts перечисленных поставщиков.

| kind | UUID из регистрационной fixture Platform |
|---|---|
| environment | a0000000-0000-4000-8000-000000000001 |
| simulator | 06fe46b7-028e-57e5-afe0-b17c83396a96 |
| evaluator | 18034ff5-9403-579b-a9b3-696992b60d7e |

Это идентификаторы опубликованного каталога. Их присутствие в произвольной рабочей
БД не предполагается: владелец Platform выполняет опубликованный
`go run ./cmd/platform seed-integration` после миграции и обычного seed.
Экспорт Intelligence не регистрирует версии и не обращается к таблицам Platform.

## Минимальные изменения и сохранённая логика

| Было → несовместимость | Изменение | Проверка |
|---|---|---|
| Старый экспорт service-booking/1.0.0 и demo UUID | field-service/v1 и UUID из точной fixture Platform | Canonical timeout-after-save семантически совпадает с опубликованной fixture Platform |
| Integration требовал ручные version IDs, источник не проверялся при старте | Config читает каталог с SHA, definition и schema проверками; старые/чужие overrides отклоняются | Положительная конфигурация без overrides, tampering, definition/schema drift и старые IDs |
| Локальный dataset_item_id мог выглядеть как опубликованная scenario version | Разделены шаблон и явно переданный resource ID; export manifest сохраняет происхождение и состояние публикации | --dataset-item-id меняет только принадлежность ресурсу; publication/registration не объявляются выполненными |
| git archive мог преобразовать go:embed JSON в CRLF на Windows | Проверочный стенд извлекает точные Git blobs через ls-tree/cat-file | Побайтовая регрессия и реальная проверка schema hashes обоих providers |

`evaluation.py`, `simulator.py`, `service.py`, продуктовые сценарии и RPC wire-поля
не менялись. Правила результатов/валидности, fault rules, ограничения, изоляция,
раздельные роли и идемпотентность сохраняются. Новых моделей/ML-функций нет.

## Экспорт на Windows / PowerShell

Из `intelligence/` с существующей `.venv`:

```powershell
.\.venv\Scripts\python.exe scripts/export_platform_scenarios.py --output output/platform-scenarios
```

По умолчанию создаются `timeout-after-save.json` и `export-manifest.json`. Первый —
поддерживаемая текстовая fixture без начальных заявок, с клиентом, адресом, временем,
goal/limits/fault_rules и вложенным Intelligence Scenario в согласованных значениях.
Во втором указаны provider commit/path/SHA, все три version IDs, хеш экспортированных
байтов и команда регистрации каталога. `catalog_registration_checked=false` и
`scenario_versions_published=false` означают, что локальная команда не проверяла БД
и не публиковала проектную версию сценария.

Перед публикацией сценария ресурс создаётся обычным API Platform. Возвращённый им
ID сценария следует подставить в dataset_item_id:

```text
.venv/Scripts/python.exe scripts/export_platform_scenarios.py --scenario timeout-after-save --dataset-item-id <UUID ресурса из ответа Platform> --output output/bound-scenario
```

Аргумент `<UUID ...>` — обозначение, не значение для копирования. Без него canonical
экспорт сохраняет образец dataset_item_id опубликованной fixture Platform и явно
помечается `template_requires_platform_resource_id`. Остальные шаблоны получают
отдельные template IDs, которые также не считаются регистрациями ресурсов.
С заданным ID manifest указывает `caller_supplied_platform_resource`; сам факт
существования ресурса всё равно проверяет Platform при публикации.

Для нескольких шаблонов можно повторить --scenario. Один --dataset-item-id разрешён
только для одного сценария. change-address/reschedule/cancel с initial orders
по-прежнему явно отклоняются. Все определения проверяются до записи файлов: ошибка
каталога или неподдерживаемый сценарий не оставляют частично подготовленный экспорт.

## Запуск Intelligence с этим каталогом

Токены и права этапа 2 сохранены, шаблон — `.env.integration.example`.
При `--profile integration` UUID теперь по умолчанию читаются из опубликованного
каталога. Если INTELLIGENCE_SIMULATOR_VERSION_ID/INTELLIGENCE_EVALUATOR_VERSION_ID
заданы явно, они обязаны совпасть с ним. Demo IDs не подставляются.

```powershell
# Два разных сервисных токена задаются в локальном окружении без публикации.
.\.venv\Scripts\python.exe -m poligon_intelligence.cli serve --profile integration --bind 127.0.0.1:9092
```

Необязательный INTELLIGENCE_CATALOG_PATH и --catalog экспорта принимают только точные
байты закреплённого каталога. После публикации нового каталога требуется обновление
source pin и затронутые проверки, а не незаметное использование движущейся ветки.

Файлы каталога, canonical scenario и source metadata входят в Python package data,
поэтому работа сервера не зависит от текущего каталога запуска. Проверена сборка
wheel и побайтовое наличие всех трёх ресурсов. Standalone не требует этого каталога.

## Выполненные проверки

```powershell
.\.venv\Scripts\python.exe scripts/snapshot_upstream.py
.\.venv\Scripts\python.exe scripts/generate_contracts.py
.\.venv\Scripts\python.exe scripts/export_platform_scenarios.py
.\.venv\Scripts\python.exe -m unittest discover -s tests -q
.\.venv\Scripts\python.exe scripts/verify_go_clients.py
.\.venv\Scripts\python.exe scripts/verify_package_resources.py
```

02.12.2026: **80 Python tests — OK**, **пять Go subtests — PASS**.
Go probe использовал настоящий `RemoteValidators` и `IntegrationCatalog` Platform
из указанного коммита, настоящий бинарник Environment и отдельный Python сервер.
Проверялись реальный экспорт, опубликованная JSON Schema, оба validators, definition/
schema hashes всех трёх версий, отказ от старого builtin simulator, сохранённый
simulation lifecycle, роли, deadline и повторы. Проверка не использовала frontend-demo.

Стенд экспортирует исходники в ignored output из точных Git blobs; чужие рабочие
ветки не меняются. Токены генерируются только для проверки и не выводятся. Control
Environment не вызывается: здесь проверяются validators, а не CRM finalization.
PostgreSQL, NATS, S3, регистрация в целевой БД и автоматическая оценка не участвовали.
Журналы и структурированный результат — `output/go-clients/`.

Следующий этап — **5, Runner**: SimulatorFactory, opening/finalization и журналы.
Наш worker и адаптер настоящих материалов относятся к этапу 6 и не начаты, пока
его необходимые интерфейсы не опубликованы. Общий путь до report API — этап 7.
Актуальные зависимости и готовность: `docs/integration-status.json`.
