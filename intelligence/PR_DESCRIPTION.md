## Изменение

Добавлен серверный этап 2 интеграции Intelligence: раздельные Platform/Runner токены
и права по методам, provider definitions без выдуманных регистраций, wire fixtures,
машинный integration status и исправление snapshot/lock по точным Git blobs.
Standalone с одним токеном сохранён. Подробности запуска и следующие dependencies:
intelligence/INTEGRATION-STAGE2.md, intelligence/docs/integration-status.json.

Добавлен локальный текстовый MVP Intelligence: сценарный/модельный симулятор,
восемь синтетических сценариев, контролируемые варианты, проверки снимка и аудита
Environment, отдельные оценки качества, доказательства, группировка и метрики.
После сохранения с HTTP 504 ошибочный агент создаёт дубликат и получает fail;
исправленный читает состояние, оставляет одну заявку и получает pass. Нехватка
данных, ошибка симуляции и инфраструктурный сбой различаются в inconclusive.

Assessment соответствует схеме Platform. Общие контракты закреплены по commit/SHA.
Предложенный gRPC реализует Open/Next/Close/Evaluate и opt-in Struct validation.
SQLite сохраняет повторы и изолирует project/run/session/attempt.

## Проверка и ограничения

Актуальные команды и результаты: intelligence/INTEGRATION-STAGE2.md и машинный status.
Исторические проверки MVP: intelligence/VERIFICATION.md. Демо использует
имитаторы Environment/агента. Проверка Go → Python использует настоящий опубликованный
RemoteValidators Platform и отдельный Python сервер. Рабочие Go Runner,
NATS/Control/artifact registry и mTLS ещё не подключены к Intelligence.
Обновлённый Environment dd89ab1 прочитан как вход этапа 2; потребление его материалов
оценщиком ещё впереди. Live LLM не запускалась. Инициализация существующих заявок отсутствует
в Runner/Environment: change-address/reschedule/cancel пока локальные сценарии.

Изменения только в intelligence/. Точки согласования: intelligence/INTEGRATION.md.
Объединение с main требует командного ревью.
