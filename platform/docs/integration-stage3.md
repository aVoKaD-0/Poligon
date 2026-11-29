# Этап 3 — каталог, validators и приём артефактов Platform

Рабочая область — только `platform/`, ветка `platform`. Входы проверены в GitHub:

| Поставщик | Ветка | Закреплённый commit |
|---|---|---|
| Environment | Environment | dd89ab16af83b719a28d393bfcd46d75f4fa12c2 |
| Intelligence | feature/ml-intelligence | c16819d0823e792049fa24958414e4f6e6139f43 |

IDL, schemas и fixtures находятся в `contracts/upstream/`; SHA-256 точных Git blobs — в `contracts/upstream.lock.json`. `.gitattributes` отключает преобразование строк этих snapshots. `scripts/snapshot_providers.py --repository /path/to/Poligon` воспроизводит их из указанных Git objects и не переключает соседние ветки. Изменение HEAD поставщика требует чтения diff и повторной проверки; скрипт проверки отклоняет непроверенный новый HEAD.

## Сохранённое поведение и минимальные изменения

| Текущее поведение → несовместимость | Изменение | Подтверждение |
|---|---|---|
| Published definitions и планы неизменяемы; старые builtin simulator/evaluator описывают другие возможности | Добавлен отдельный integration catalog с двумя новыми UUID; старый каталог сохранён | Повтор seed идемпотентен, замена definition под прежним UUID отклоняется |
| Доступен opt-in Struct client, но один supported=true не связывает версию с фактическим кодом | Сверяются definition, JCS hash и schema hashes providers; при публикации проверяются capabilities Environment и simulator, при запуске также evaluator | Поддерживаемый сценарий проходит реальные providers; drift/старые версии и неверные входы отклоняются |
| Недоступность провайдера не должна публиковать draft или создавать assignments | Сохранён 503 для транспорта; отдельно отображается ошибка сервисной авторизации; пустой/неверный response не считается успехом | HTTP проверки с настоящими providers и негативные transport tests |
| Registry проверяет producer, scope, lease, size и SHA | Существующий registry сохранён; добавлен потребитель опубликованного FinalizeAttempt с единственным Control descriptor для проверки | Настоящие Environment HTTP/gRPC → Platform Control → MinIO; повтор финализации и регистрации, context/kind/MIME/hash checks |

Публичные HTTP маршруты, Control wire-поля, NATS subjects, aggregation, отмена, квоты и правила повторов не менялись. Бизнес-оценщик, CRM и диалог Runner не переносились в Platform.

## Машинная fixture и регистрация

Общий источник для следующего Intelligence — **`contracts/catalog/integration.v1.json`**. Это регистрационная fixture, а не доказательство присутствия ресурсов в произвольной БД. В ней находятся `versions[]` с kind/id/definition/definition_sha256, `dependencies[]` с source commits и hashes, `provider_schema_hashes` и команда регистрации.

| kind | id | definition_sha256 |
|---|---|---|
| environment | a0000000-0000-4000-8000-000000000001 | c945da959f21dcd67155238f27abcf923a15bea2e9bf8d9553c294cbbea99549 |
| simulator | 06fe46b7-028e-57e5-afe0-b17c83396a96 | 9e3211ef20cd8aa85f7fd48aa06f0c67ffe43986c6f05032b8765dcefeebe0ba |
| evaluator | 18034ff5-9403-579b-a9b3-696992b60d7e | b114e75fd52777a4e1be4db3c6818a47bd197e35a5dc7e8609222ce4e14989a8 |

Environment definition совпадает с существующей опубликованной записью. Новые определения Intelligence скопированы из `intelligence/contracts/capabilities.v1.json` закреплённого коммита и проверяются JCS. Старые UUID `...0002`/`...0003` не заменяются и не выдаются за совместимые версии Intelligence.

После настройки обычного локального окружения Platform и миграции:

```sh
go run ./cmd/platform migrate
go run ./cmd/platform seed
go run ./cmd/platform seed-integration
```

Последнюю команду безопасно повторять. Сбой checksum или несовпадение существующего definition/kind/scope отменяет транзакцию. Регистрация не обращается к model API. Перед публикацией сценария и новым run выполняются настоящие validators; наличие строки в каталоге не заменяет такую проверку.

В Intelligence integration profile задать UUID из этой fixture, после чего перезапустить процесс:

```text
INTELLIGENCE_SIMULATOR_VERSION_ID=06fe46b7-028e-57e5-afe0-b17c83396a96
INTELLIGENCE_EVALUATOR_VERSION_ID=18034ff5-9403-579b-a9b3-696992b60d7e
```

Следующий этап Intelligence может использовать эти IDs при экспорте. `contracts/fixtures/scenario-integration.v1.json` — проверяемый пример timeout-after-save без initial orders, с настоящими catalog IDs. При создании ресурса через POST scenarios его `dataset_item_id` берётся из ответа Platform и подставляется в definition; это существующее правило принадлежности версии своему ресурсу. Пример не является уже опубликованной проектной scenario version.

## Адреса и секреты одного локального стенда

Профиль validators сохраняет имя `VALIDATOR_WIRE_MODE=struct-proposal`. Он теперь проверен с указанными реальными providers; production-профиль этим не объявляется готовым.

| Направление | Клиент | Сервер |
|---|---|---|
| Platform → оба validators | PLATFORM_SERVICE_TOKEN | PLATFORM_SERVICE_TOKEN providers |
| Runner → Control | RUNNER_CONTROL_TOKEN | RUNNER_SERVICE_TOKEN Platform |
| Environment → Control | ENVIRONMENT_CONTROL_TOKEN | ENVIRONMENT_SERVICE_TOKEN Platform |
| Intelligence worker → Control, будущий этап 6 | INTELLIGENCE_CONTROL_TOKEN | INTELLIGENCE_SERVICE_TOKEN Platform |
| Runner → Intelligence simulation | RUNNER_INTELLIGENCE_TOKEN | RUNNER_SERVICE_TOKEN Intelligence |
| Runner → Environment opening/CRM/finalize | RUNNER_ENVIRONMENT_TOKEN | RUNNER_SERVICE_TOKEN Environment |

Значения в каждой строке совпадают; разные роли получают разные секреты. Создание секретов остаётся локальным; в fixture и Git их нет. Platform validators используют deadline 3 секунды. При 401/403 gRPC upstream возвращается HTTP 503 DEPENDENCY_AUTH_FAILED; сетевой сбой — 503 DEPENDENCY_UNAVAILABLE; содержательные provider errors — 422 с field paths. Ответ без errors array, supported или проверяемых schema/definition hashes не разрешает запуск.

Рекомендуемые ручные адреса: Platform HTTP 8080 / Control 9090; Environment HTTP 8081 / gRPC 9091; Intelligence gRPC 9092; NATS 4222; S3 9000. У providers сохраняется их интеграционный профиль и авторизация по методам. Loopback подходит для процессов на одном хосте; в контейнерах нужны доступные сервисные адреса. Signed S3 URL должен разрешаться и отправителем, и получателем.

## Воспроизведение проверки

Нужны Go (включая toolchain опубликованного Environment), Python 3.12, Git-доступ к origin и отдельные тестовые PostgreSQL/NATS/S3. Пользователь PostgreSQL должен иметь CREATEDB. Не использовать рабочий broker или bucket.

`tests/providers.compose.yaml` поднимает отдельные PostgreSQL 17.6 и NATS 2.11.9; профиль storage содержит закреплённый MinIO. Пароли задаются через env. В данной среде registry отказал в выдаче MinIO, поэтому реальная проверка использует native MinIO из официального исходного тега; версия приложения не заменяется другой реализацией S3.

```sh
# Случайные значения задаются локально, без вывода/коммита секретов.
# TEST_POSTGRES_PASSWORD, TEST_S3_ACCESS_KEY, TEST_S3_SECRET_KEY должны быть заданы.
docker compose -p poligon-platform-stage3 -f tests/providers.compose.yaml up -d --wait postgres nats

export TEST_DATABASE_URL="postgres://platform:${TEST_POSTGRES_PASSWORD}@127.0.0.1:55433/postgres?sslmode=disable"
export TEST_NATS_URL=nats://127.0.0.1:54223
export TEST_S3_ENDPOINT=127.0.0.1:59000

# Если MinIO уже доступен по TEST_S3_ENDPOINT, опустить --minio-binary.
# Сборка закреплённого native server в отдельную папку:
GOBIN=/absolute/test-tools go install github.com/minio/minio@RELEASE.2025-04-22T22-12-26Z

python3.12 scripts/verify_providers.py --repository /path/to/Poligon \
  --python python3.12 --install-python-deps --minio-binary /absolute/test-tools/minio
```

Скрипт сам экспортирует providers из Git objects в отдельный временный каталог, собирает Environment, запускает исходный Python Intelligence с catalog UUID, выбирает свободные порты и генерирует различные сервисные токены. Providers не получают DB/S3 credentials Platform. `--install-python-deps` устанавливает опубликованный requirements.lock в отдельный venv. Если commit отсутствует локально, его нужно получить из origin без переключения своей ветки. До и после проверки скрипт сверяет remote heads.

В каждом Go-тесте создаётся и удаляется отдельная database. S3-проверка создаёт и удаляет свой случайный bucket. Registry проверяется через настоящий TCP Control; все проверяемые публичные запросы публикации/run проходят через TCP HTTP server. Логи и verification.json остаются в выведенном временном каталоге; секреты не выводятся. При завершении providers и native MinIO останавливаются. Отдельный Compose-стенд после проверки остановить той же командой compose down.

## Проверено и границы результата

29.11.2026: 24 теста верхнего уровня прошли с race detector, без пропусков. Помимо прежних регрессий проверены реальные validators обоих поставщиков, новая регистрация и её неизменяемость, ошибки template/version/modality/orders, ошибки доступа/сети, definition/schema drift, HTTP 504 после сохранения, открытие без сброса, FinalizeAttempt и повтор с теми же refs, чтение исходных JSON snapshot / NDJSON audit и finalization marker из MinIO.

Registry принимает Runner journals/manifest и Intelligence diagnostics/assessment в правильных namespace/kind/evaluation scope. В этой проверке роль отправителей Runner и evaluator выполняет тестовый драйвер. Он не имитирует бизнес-оценку и не публикует evaluation.completed: assessment fixture имеет inconclusive/unknown, не считается результатом настоящего ML worker.

Общий путь buggy/fixed → действующий Runner → NATS evaluation worker → report относится к этапу 7. Для него ещё нужны опубликованные этапы 4–6. Его инструкция/проверка не подменены этим стендом; проверка failed/cancelled evidence_refs из Runner также остаётся следующему этапу Platform. Статус интерфейсов и конкретные зависимости — `docs/integration-status.json`.
