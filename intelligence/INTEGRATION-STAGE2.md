# Этап 2: опубликованный поставщик RPC Intelligence

Текущий NATS worker и проверка материалов до report API описаны в
[INTEGRATION-STAGE6.md](INTEGRATION-STAGE6.md); будущие задачи ниже — исторические.

**Исторический отчёт этапа 2.** Каталог Platform уже опубликован; актуальный экспорт,
проверка его hashes и автоматическая привязка конфигурации к UUID описаны в
[INTEGRATION-STAGE4.md](INTEGRATION-STAGE4.md). Фразы ниже об ожидании каталога и старом
demo-экспорте отражают состояние на момент этапа 2, а не текущую реализацию.

Рабочая область: только `intelligence/`, ветка `feature/ml-intelligence`.
Входная проверка пройдена: Environment `dd89ab16af83b719a28d393bfcd46d75f4fa12c2`
опубликовал opening/validators/finalization с контрактами и fixtures.
Platform проверен на `2fe2700620c946e236377c79886e511743d7608c`, Runner — на
`75f2454a5ebdf8527fc316c51f9003599d301389`. Контракты закреплены в
`contracts/upstream.lock.json`; это SHA-256 точных Git blobs без преобразования LF/CRLF.

Завершение этапа означает готовность серверных интерфейсов и определения версий.
Общий каталог Platform, подключённый Runner и NATS evaluation worker относятся к
следующим этапам. Их отсутствие не подменяется демонстрационными регистрациями.

## Минимальные изменения и сохранённое поведение

| Было → несовместимость | Изменение | Проверка сохранения |
|---|---|---|
| Один INTELLIGENCE_TOKEN для всех RPC → нет роли вызывающего сервиса | Добавлен отдельный integration profile с двумя токенами и правами по методам | Полная матрица разрешений, пустые/чужие/повторные headers, прежний standalone |
| Симулятор уже поддерживал scope/step/retry → Runner нужен стабильный контракт | Wire-поля и RPC сохранены, опубликованы lifecycle fixtures и descriptor set | Open/Next/Close, повтор, конфликт payload, другой attempt, deadline/cancel |
| Demo UUID и несовместимые старые builtin definitions → нельзя обещать зарегистрированную версию | Опубликованы определения без UUID; интеграционные UUID задаются явно после регистрации Platform | Неизвестные/незаданные версии отклоняются; definition hash совпадает с canonical Platform |
| Ошибочный limits мог дать INTERNAL → некорректное определение выглядело поломкой | Проверяется форма объекта limits; ошибки остаются validation errors | Неверные outer/nested поля и template, initial orders, unsafe Struct numbers |
| Runner snapshot был преобразован Git при commit → lock не совпадал с опубликованными байтами | Snapshot из Git blobs, полный SHA зависимости, `.gitattributes` сохраняет bytes | Сравнение файлов и lock с исходным provider Git blob; после commit — с нашим Git blob |

`evaluation.py`, `simulator.py`, `service.py` и продуктовые сценарии не переписывались.
Правила pass/fail/inconclusive, доказательства, лимиты, идемпотентность и изоляция
сохранены. Новых ML-функций и моделей нет.

## Запуск на Windows / PowerShell

Из `intelligence/` после существующей установки зависимостей:

```powershell
# Задайте два РАЗНЫХ секрета в локальном окружении, без публикации в Git/чат.
# PLATFORM_SERVICE_TOKEN совпадает с исходящим токеном validators Platform.
# RUNNER_SERVICE_TOKEN совпадает с RUNNER_INTELLIGENCE_TOKEN у Runner.
$env:INTELLIGENCE_PROFILE = 'integration'
$env:INTELLIGENCE_BIND = '127.0.0.1:9092'
$env:INTELLIGENCE_DB = 'output/intelligence-integration.sqlite3'
.\.venv\Scripts\python.exe -m poligon_intelligence.cli serve --profile integration
```

Шаблон: `.env.integration.example`. `.env` автоматически не загружается.
Без PLATFORM_SERVICE_TOKEN/RUNNER_SERVICE_TOKEN или при одинаковых значениях
процесс отклоняет конфигурацию до открытия БД/порта. Секреты не включаются в repr
конфигурации, ответы RPC или диагностические файлы.

Linux/macOS: используйте `.venv/bin/python` и соответствующие export переменных.
Для этого профиля поддержан приватный однохостовый loopback. Production mTLS и
многопользовательская авторизация здесь не заявляются. Профиль standalone с
INTELLIGENCE_TOKEN, model mode и `--insecure-local` сохранён отдельно; последний
флаг запрещён в integration. Старый токен не является запасным входом integration.

## Права по методам

| Вызывающая роль | Разрешённые методы |
|---|---|
| Platform / PLATFORM_SERVICE_TOKEN | ValidateScenario, GetCapabilities |
| Runner / RUNNER_SERVICE_TOKEN | OpenSimulation, NextClientAction, CloseSimulation |
| Ни одна из этих ролей | EvaluateSession в integration profile |

Отсутствующий/неизвестный/повторный authorization header → UNAUTHENTICATED.
Верный токен чужой роли → PERMISSION_DENIED. Бизнес-обработка выполняется после
проверки права. Прямой EvaluateSession остаётся standalone-инструментом: отдельный
NATS worker оценки ещё не подключён и этим RPC не заменяется.

Для каждого RPC обязателен deadline <=30 секунд. Повтор операции сохраняет scope,
request payload и step; новый request UUID не разрешает изменить уже выданный шаг.

## Определения для каталога Platform

Источник истины: `contracts/capabilities.v1.json`. В нём **нет зарегистрированных UUID**.
Он содержит поддерживаемые definitions simulator/evaluator и их canonical hashes:

- simulator: mode=scripted, capability_version=text.v1, text, вложенный Scenario v1;
- evaluator: capability_version=intelligence-rules.v1, фактически реализованные
  required/advisory rules, subjective quality=not_evaluated для первого стенда.

Определения используют ASCII keys/values, safe integers, arrays и не содержат float.
Для них compact sorted JSON совпадает с RFC 8785; отдельная Go-проверка сравнивает
hash с настоящей функцией canonical опубликованного Platform.

Старые builtin UUID `...0002`/`...0003` описывают другие capability/rules/steps.
Не менять definitions под этими UUID и не приписывать нашему оценщику отсутствующие
booking.no_duplicate_create.v1 / execution.valid_completion.v1.

Следующий Codex Platform должен зарегистрировать **новые неизменяемые версии** по
этим definitions, опубликовать пригодную общую catalog fixture и команду регистрации
с source commit Intelligence. После этого задать реальные UUID:

```text
INTELLIGENCE_SIMULATOR_VERSION_ID=<UUID зарегистрированного simulator definition>
INTELLIGENCE_EVALUATOR_VERSION_ID=<UUID зарегистрированного evaluator definition>
```

Config фиксирует эти значения при старте процесса; после смены версий нужен рестарт.
GetCapabilities возвращает definition/hash/schema_hashes. В integration нет fallback
на uid() из demo: незаданные/неизвестные версии возвращают supported=false с
VERSION_UNAVAILABLE. Если catalog ещё не опубликован, сервер можно запустить для
проверки роли/RPC, но это не доказывает регистрацию или готовность общего стенда.

ValidateScenario проверяет field-service/v1 и опубликованный Environment version
`a0000000-0000-4000-8000-000000000001`, привязку simulator UUID и согласованность
вложенного сценария с initial_fixture/goal/actor/limits/fault_rules. Проверка всей
внешней JSON Schema остаётся также обязанностью Platform, а фактических параметров
CRM — валидатора Environment. Начальные orders явно не поддерживаются.

`scripts/export_platform_scenarios.py` остаётся **старой demo-командой**, её результаты
не использовать для интеграции. Исправлять её под общий каталог — этап 4, после
публикации каталога Platform. Новые wire fixtures в contracts/fixtures/integration
не являются таким каталогом: fixture-info.json явно содержит catalog_registered=false.

## Контракты и воспроизведение проверок

```powershell
.\.venv\Scripts\python.exe scripts/snapshot_upstream.py
.\.venv\Scripts\python.exe scripts/generate_contracts.py
.\.venv\Scripts\python.exe -m unittest discover -s tests -v
.\.venv\Scripts\python.exe scripts/verify_go_clients.py
```

Первый скрипт читает точные закреплённые Git blobs, второй создаёт Python bindings,
JSON schemas, definitions и deterministic wire fixtures. Для fixtures `scenario_json`
и `metadata_json` — base64 по стандартному protobuf JSON; seed int64 — строка.
simulation_id в следующих запросах заменяется фактическим ID ответа Open.

Go probe экспортирует закреплённый Platform в ignored output, добавляет туда только
проверочный тест и запускает реальный `RemoteValidators.call` из этого коммита против
отдельного Python процесса. Также проверяет все три simulation RPC, replay, scope,
права и deadline через Go dynamic messages из нашего descriptor set. Конфигурация
UUID и токены в этой проверке только тестовые; Platform DB/каталог не создаются.
Ни один исходный файл чужой рабочей ветки не меняется. Логи: output/go-clients/.

Go probe использует опубликованные зависимости Platform, поэтому для первого запуска
может требоваться доступ к Go registry. Реальные NATS, CRM execution и artifact registry
не участвуют в этой проверке; это реальная проверка RPC и клиента, не всей платформы.

Проверено 29.11.2026: **67 Python tests — OK**, Go TestPublishedIntelligenceProvider
и все четыре subtests — PASS. Прежнее пятислучайное demo сохранило результаты;
compileall завершился успешно. Реальный consumer Go использовал commit Platform,
указанный выше, а не непроверенный HEAD. Новые версии других компонентов не
объявляются проверенными автоматически.

При последующей генерации статических Go bindings Runner нужно сохранить единственный
Control descriptor. В команде protoc для Intelligence укажите mapping уже имеющейся
копии Runner, вместо добавления второй копии Control:

```text
--go_opt=Mpoligon/control/v1/control.proto=github.com/poligon/runner/contracts/controlv1
--go-grpc_opt=Mpoligon/control/v1/control.proto=github.com/poligon/runner/contracts/controlv1
```

В качестве входа генерировать только intelligence.proto; Control берётся из уже
существующего пакета Runner. Dynamic Go probe не является реализацией SimulatorFactory.
Статус каждого интерфейса и следующие зависимости: `docs/integration-status.json`.
