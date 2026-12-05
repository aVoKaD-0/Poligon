## Изменение

Этап 6 подключает существующий оценщик к зарегистрированным материалам Runner и
NATS/Control Platform. Новый отдельный worker проверяет scope, definitions, JCS,
размеры/SHA исходных файлов и metadata финализации, регистрирует diagnostics и
assessment в текущем evaluation и публикует completed/failed/cancelled. SQLite
сохраняет upload IDs, неизменные bytes и terminal envelope для повторов; heartbeat
и проверки lease/cancel ограничивают актуальные действия.

На реальном общем стенде подтверждён путь Runner → Environment → manifest → NATS
evaluation → assessment → report API: buggy HTTP test agent получает fail за две
заявки, fixed — pass за одну. В каждом случае создано одно evaluation и три
зарегистрированных diagnostics. При адаптации сохранены исходные NDJSON: nil Go
messages превращается в [] только в производной копии, её audit IDs назначаются
по исходному ArtifactRef/SHA/строке, а оригинальные ID сохраняются в provenance.
Это учитывает реальные коллизии wall-clock audit IDs Environment на Windows.

Добавлен текстовый MVP Intelligence: симулятор клиента, восемь синтетических
сценариев, оценка состояния и аудита Environment, отдельная оценка качества диалога,
доказательства, группировка и метрики. Ошибочный агент после HTTP 504 создаёт
дубликат и получает fail; исправленный проверяет состояние и получает pass.
Недостаточные данные, невалидная симуляция и инфраструктурная ошибка различаются
в inconclusive. Локальное демо использует явно обозначенные имитаторы.

Серверный этап 2 сохраняет Open/Next/Close, deadlines, изоляцию и повторы через
SQLite. Интеграционный профиль разделяет токены и права Platform/Runner по методам;
EvaluateSession доступен только в самостоятельном профиле. Опубликованы provider
definitions, schemas, wire fixtures и машинный integration status.

Этап 4 исправляет несовместимость старого экспорта service-booking/1.0.0 и demo UUID:
теперь используются field-service/v1 и версии опубликованного каталога Platform
2bbe2ec03329b296c7d39db638314e9315b7bfb1. Проверяются точные SHA каталога, definitions
и schema hashes. Интеграционная конфигурация по умолчанию использует эти версии
и отклоняет несовместимые overrides. Шаблон сценария отделён от привязки
dataset_item_id к реальному ресурсу; export manifest сохраняет происхождение и
не объявляет регистрацию или публикацию выполненными. Каталог входит в Python
package. Бизнес-правила оценщика, симулятора и продуктовые сценарии не менялись.

## Проверка и ограничения

- 99 Python tests — OK, включая новые границы артефактов, повтор Register/PubAck,
  рестарт SQLite, отмену/lease loss и оба различия опубликованных журналов.
- TestPublishedTextExecution и два Go subtests — PASS на настоящих Platform,
  Runner, Environment, Python RPC/worker, PostgreSQL 19.0, NATS 2.11.9 с опубликованным
  ACL и MinIO из исходного commit 0d7408fc9969. Проверены buggy/fixed verdicts,
  JSON Schema/ValidateAssessment, registry и получение результата через report API.
- Обычная сборка wheel содержит шесть точных runtime resources каталога и worker schemas.
  Upstream snapshots закреплены по полным SHA и сверены с Git blobs; проверочный
  стенд сохраняет исходные байты go:embed схем на Windows.

Проверены Platform 2bbe2ec, Environment dd89ab1 и Runner e207060. Исходники соседей экспортируются
только в игнорируемый каталог проверки; изменения PR ограничены intelligence/.
Подробные команды и полные зависимости: intelligence/INTEGRATION-STAGE6.md,
intelligence/docs/integration-status.json. Исторический отчёт MVP:
intelligence/VERIFICATION.md.

Далее Platform проводит свою приёмку этапа 7. Manual re-evaluation и длительные
cancel/lease/redelivery сценарии на живом общем стенде ещё не проверены; ML границы
покрыты doubles. Worker ограничен локальным loopback профилем. Production mTLS,
voice, нагрузка, initial orders и live LLM в этот этап не входят. Примеры из
одноразовой registry явно отмечены test_only; их ID не являются ресурсами другой БД.
