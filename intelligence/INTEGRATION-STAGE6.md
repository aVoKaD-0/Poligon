# Этап 6: оценка зарегистрированных материалов через NATS

Изменения только в `intelligence/`, ветка `feature/ml-intelligence`. Входная
проверка GitHub выполнена 05.12.2026 до реализации. Использованы опубликованные
контракты и код, а не предположения о будущих API.

| Компонент | Полный проверенный commit |
|---|---|
| Platform | 2bbe2ec03329b296c7d39db638314e9315b7bfb1 |
| Environment | dd89ab16af83b719a28d393bfcd46d75f4fa12c2 |
| Runner | e20706078cd512d544a27b5da7e4d459e471875b |
| Intelligence до этого этапа | ebf55e7d7d85bb11423901aa3f613db9238392bb |

Точные пути и SHA-256 исходных Git blobs: `contracts/upstream.lock.json`.
Собственные SHA текущего этапа читатель получает из коммита, содержащего этот файл.

## Поведение и сохранённые границы

Новый отдельный процесс `worker` получает `poligon.cmd.evaluation.execute.v1` из
WorkQueue stream `POLIGON_EVALUATION`. Используется существующая учётная запись
NATS `intelligence`, её опубликованный ACL и durable consumer. Worker не создаёт
streams и не получает DATABASE_URL, root credentials MinIO или токены Runner.

ClaimEvaluation/HeartbeatEvaluation и ResolveArtifact вызываются через существующий
Control v1. Проверяются полный context, evaluation_id, JCS hash frozen plan,
definitions/version hashes и назначенный evaluator. При manual evaluation берётся
назначение из Control response, а не evaluator старого execution plan. Поддержана
существующая definition `intelligence-rules.v1`; новая модель не добавлялась.

Проверяются metadata registry, kind/MIME, размер, точные SHA скачанных байтов,
manifest и frozen inputs, scope журналов, конфликты event ID/session_seq, порядок,
запись финализации Environment и её связь с SHA snapshot. HTTP redirects и хосты
вне INTELLIGENCE_ARTIFACT_HOSTS отклоняются. Подписанные URL не получают сервисные
Bearer tokens. Журналы и нормализованный аудит регистрируются как новые diagnostics
в текущем evaluation; доказательства ссылаются на зарегистрированные JSON и
проверяемые JSON Pointers. Исходные NDJSON/JSON не переписываются.

Адаптер сохраняет неизвестность при отсутствии финализации или завершающей записи
Runner. `journal_complete` подтверждается `session.ended`, соответствующим manifest;
разрывы session_seq допустимы. `simulation.status` сохраняет reason, отсутствие
подтверждения даёт unknown, invalid остаётся invalid до конца попытки.

Два различия обнаружены настоящим общим испытанием и учтены в производных JSON:

- Go Runner записывает `messages:null` при ответе агента только с инструментами.
  В диагностической копии это пустой массив; преобразование отмечено в provenance.
- Environment назначает audit IDs по часам. На Windows сохранение и ответ 504 могут
  получить одинаковый ID. Каждая исходная строка сохраняется в прежнем порядке и
  с прежними данными. Только ID события производной копии вычисляется UUIDv5 из
  ArtifactRef ID, SHA исходного файла и номера строки. Provenance сохраняет оба ID
  и исходную строку. Повторные записи не удаляются, число мутаций не угадывается.

`evaluation.py`, модели, сценарии, simulator/service, публичный simulation proto
и правила вердиктов не менялись. Ошибки транспорта/контракта дают lifecycle
evaluation.failed, а не agent fail. При отмене используется evaluation.cancelled.

SQLite worker сохраняет стабильный worker UUID, идентичность команды, frozen
fingerprint, исходные upload ID/metadata, байты diagnostics/assessment и terminal
envelope до внешних действий. Register повторяет исходный grant; повтор публикации
использует тот же event ID и те же bytes. Command ACK отправляется после PubAck.
Heartbeat Control идёт каждые 10 секунд; NATS InProgress его не заменяет. Отказ
heartbeat/истечение lease запрещает новые действия и актуальную публикацию.
Незапущенное отменённое задание остаётся решением Platform без подмены его lease.

## Запуск локального worker

Установить обновлённый requirements.lock в существующую Python 3.12 среду либо
установить пакет с optional extra `worker`. Новые зависимости закреплены:
`nats-py==2.17.0`, `rfc8785==0.1.4`. Используются официальные
[NATS API](https://nats-io.github.io/nats.py/modules.html) и
[JCS implementation](https://pypi.org/project/rfc8785/).

Шаблон переменных — `.env.integration.example`; он автоматически не загружается.
INTELLIGENCE_CONTROL_TOKEN совпадает с INTELLIGENCE_SERVICE_TOKEN Platform,
INTELLIGENCE_NATS_PASSWORD — с паролем NATS пользователя intelligence. Значения
задаются локально, в Git их нет. Control и NATS v1 worker ограничены loopback;
производственная настройка TLS/развёртывание в этот этап не входит.

Из `intelligence/`, с уже заданным окружением и работающими сервисами:

```powershell
.\.venv\Scripts\python.exe -m poligon_intelligence.cli worker
```

RPC симулятора запускается отдельной прежней командой из INTEGRATION-STAGE4.md.
Worker использует отдельный INTELLIGENCE_WORKER_DB; сохраняйте его при рестарте.
Один процесс владеет одной SQLite БД, совместный доступ блокируется. Durable
сохраняется в брокере при остановке. Для нескольких процессов нужны отдельные
локальные БД/worker IDs и общий durable; нагрузочная масштабируемость не заявляется.

## Проверки и воспроизведение

```powershell
.\.venv\Scripts\python.exe -m unittest discover -s tests -q
.\.venv\Scripts\python.exe scripts/verify_package_resources.py
.\.venv\Scripts\python.exe -m compileall -q src scripts examples
```

Итог: **99 Python tests — OK**, wheel содержит все шесть точных runtime resources.
Unit tests используют явные doubles для сбоев Register/PubAck, рестарта SQLite,
подмены hash/scope/definitions, отмены, lease loss, недостающей полноты, invalid
simulation, коллизии audit IDs и null Go slices. Это отдельно от общего стенда.

На Windows установленный PostgreSQL задаётся через POLIGON_TEST_POSTGRES_BIN
(проверено: `C:\Program Files\PostgreSQL\19\bin`, PostgreSQL 19.0). Подготовка двух
тестовых инструментов и общий прогон:

```powershell
.\.venv\Scripts\python.exe scripts/fetch_worker_test_tools.py
.\.venv\Scripts\python.exe scripts/verify_evaluation_chain.py
```

NATS 2.11.9 проверяется по publisher checksum. Официальный бинарный архив MinIO
был недоступен, поэтому использован официальный исходный commit 0d7408fc9969:
Go module `github.com/minio/minio@v0.0.0-20250422221226-0d7408fc9969`, закреплённый
checksum database Go. Проверено Go 1.27.3. Сборка не меняет зависимости приложения.

Общий helper экспортирует точные Git blobs трёх поставщиков в ignored output,
создаёт отдельный PostgreSQL cluster на случайном loopback порту, запускает NATS с
опубликованным ACL, MinIO, настоящие Platform/Environment/Intelligence и worker.
Используется опубликованный Runner TestPublishedTextExecution, расширенный только
в изолированной копии проверкой assessment/report. После проверки процессы и
тестовый PostgreSQL останавливаются; данные/логи остаются в ignored output.

**Реальный прогон 05.12.2026 — PASS:**

| HTTP test agent | Заявки в настоящем Environment | Assessment/report |
|---|---|---|
| buggy: повтор мутации после сохранённого 504 | 2 | fail |
| fixed: сверка состояния после 504 | 1 | pass |

В каждом случае Platform зарегистрировала manifest, назначила ровно одно evaluation,
worker зарегистрировал три diagnostics и assessment, Platform приняла JSON Schema,
ValidateAssessment, context/hash/version и отдала результат через report API.
HTTP agents — детерминированные испытательные реализации, не внешняя LLM.
Полный результат: `output/evaluation-chain/latest-result.json`, подробные логи —
в указанном им run_directory. Публичные синтетические примеры:
`contracts/fixtures/evaluation/fixture-info.json`; их UUID существуют только в
одноразовой тестовой registry. Экспорт примеров: scripts/export_evaluation_fixtures.py.

Далее Platform выполняет свой этап 7: собственную общую приёмку, включая расширенные
проверки lifecycle/report API. В живом общем стенде ещё не проверялись manual
re-evaluation, длительный heartbeat/cancel/lease expiry и сетевой redelivery;
соответствующие ML границы проверены doubles. mTLS worker, нагрузка, voice,
bootstrap initial orders и live LLM в этом этапе не добавлялись.
