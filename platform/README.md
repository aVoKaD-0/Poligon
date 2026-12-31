# Platform — backend 1

Сервис управления испытаниями Полигона. Все исходники, контракты, миграции, тесты и конфигурация этого сервиса находятся внутри `platform/`. Остальные компоненты используются через внешние интерфейсы.

**Для срочной демонстрации сайта:** `go run ./cmd/frontend-demo` запускает готовые заглушки API на `0.0.0.0:8000` без инфраструктуры. Точное подключение текущего фронтенда, контракт и запуск на сервере: [FRONTEND-DEMO.md](FRONTEND-DEMO.md). Linux-бинарник: `make demo-linux`.

Реализованы HTTP API, BFF-авторизация, права проектов, immutable версии и планы, credentials, создание и отмена запусков, leases, outbox/inbox, supervisor, отдельные серии оценки, артефакты, SSE, отчёты и сравнение. Go + net/http, PostgreSQL/pgx, grpc-go, NATS JetStream, S3 SDK, OpenTelemetry.

Environment и Intelligence опубликованы в отдельных ветках. Этап 3 подключает их реальные validators и регистрирует совместимый каталог с новыми simulator/evaluator UUID. Сохраняется явный локальный профиль `VALIDATOR_WIRE_MODE=struct-proposal`; права, SHA и версии проверяются. Тестовые doubles используются только в соответствующих тестах.

Сквозной Runner и обработчик оценки Intelligence относятся к следующим этапам команды. Результаты проверки, точные commits, новые catalog IDs и воспроизводимые команды: [docs/integration-stage3.md](docs/integration-stage3.md). Машинный статус: [docs/integration-status.json](docs/integration-status.json).

**Контракт 2.2.** Добавлены вход по телефону и 2FA, приглашения, ИИ-тестировщик (бриф → профиль → план → согласие владельца → запуск → разбор), проверка подключения, сборка агента, заказы, размещения, ключи клиента и квоты. Всё включается флагами `FEATURE_*`, по умолчанию выключено. Устройство, настройки, обновление и откат: [docs/platform-2.2.md](docs/platform-2.2.md). Полный стенд всех сервисов: [deploy/stand](deploy/stand/README.md). Что согласовать с соседями: [docs/contracts-to-agree.md](docs/contracts-to-agree.md).

## Локальный запуск

Нужны Docker Engine и Docker Compose.

```sh
cd platform
python3 scripts/local_env.py
docker compose up --build -d
```

Скрипт создаёт `.env` с новыми случайными секретами и правами `0600`; существующий файл не перезаписывает. В Compose запускаются только инфраструктура Platform и сам сервис: PostgreSQL, NATS, MinIO, создание bucket, миграции, каталог и API.

- HTTP: `http://localhost:8080`.
- Control gRPC: `localhost:9090`.
- Health: `/livez`, `/readyz`.
- Вход local-пользователя: `/api/v1/auth/login`; профиль и CSRF: `/api/v1/me`.
- MinIO: API `localhost:9000`, console `localhost:9001`.
- Environment и Intelligence по умолчанию ожидаются на хосте: `9091` и `9092`.

Включить проверенный профиль и зарегистрировать новые версии: `VALIDATOR_WIRE_MODE=struct-proposal`, затем `go run ./cmd/platform seed-integration`. Без validators можно войти и работать с проектами, агентами и drafts. Публикация сценария и запуск вернут 503 до подключения зависимостей. Frontend в этот образ не входит; `/` не является веб-интерфейсом.

## Запуск Go на хосте

```sh
python3 scripts/local_env.py # только если .env ещё нет
set -a
. ./.env
set +a
docker compose up -d postgres nats minio bucket
go run ./cmd/platform migrate
go run ./cmd/platform seed
go run ./cmd/platform serve
```

Зависимости зафиксированы в `go.mod`/`go.sum`; версия Go указана в `go.mod`. Миграции применяются отдельной командой под advisory lock. Сервис не меняет схему автоматически при старте.

## Контракты

- `contracts/openapi/platform.v2.json`: действующий контракт 2.2, 118 операций. Файл из ТЗ без изменений; по нему проверяются запросы и ответы.
- `contracts/openapi/platform.v1.json`: прежние 66 операций, контракт совместимости.
- `contracts/openapi/agent.delivery.v1.json`: API поставленного агента для клиента.
- `contracts/openapi/client.ts`: TypeScript-типы и клиент JSON API, создаются из `platform.v2.json`.
- `contracts/proto/poligon/tester/v2`, `contracts/proto/poligon/delivery/v2`: вызовы Intelligence, Runner и сервиса бизнес-агентов.
- `contracts/fixtures/v22`: примеры сообщений 2.2.
- `contracts/proto/poligon/control/v1/control.proto`: восемь Control RPC.
- `gen/controlv1`: сгенерированный Go transport.
- `contracts/schemas`: схемы агента, сценария, ArtifactRef, manifest и assessment.
- `contracts/catalog`: неизменяемый builtin и новый provider-compatible integration catalog с source commits/hashes.
- `contracts/upstream.lock.json`: точные опубликованные контракты Environment/Intelligence и их Git blob hashes.
- `contracts/fixtures`: проверяемые transport fixtures; это не результат запуска настоящего агента.

`python3 scripts/contracts.py` обновляет OpenAPI и TypeScript. `make generate` дополнительно требует `protoc`, `protoc-gen-go` и `protoc-gen-go-grpc`. Для перенаправлений OIDC и скачивания используйте навигацию браузера, для SSE — EventSource.

План передаётся в `runtime_plan_json` как JSON bytes. Hash вычисляется по JCS/RFC 8785, а не по форматированию JSON из PostgreSQL. `evaluation_definition_json` и её hash содержат назначенный evaluator для manual/retry jobs; исходный план при переоценке не меняется.

Интеграция и форматы сообщений: [docs/integration.md](docs/integration.md).

## Авторизация

Platform поддерживает три варианта входа. Для собственных аккаунтов и регистрации задайте `AUTH_MODE=password` и оставьте `OIDC_ISSUER` пустым. Для OIDC оставьте `AUTH_MODE` пустым и задайте issuer, client ID и при необходимости client secret. Сервер реализует code flow с PKCE и проверяет state, nonce, issuer, audience, подпись и сроки токена. Вход разработчика доступен при `APP_ENV=local` с пустыми `AUTH_MODE` и `OIDC_ISSUER`.

### Регистрация, профиль и восстановление

Для писем укажите `SMTP_ADDR` (хост и порт провайдера), `SMTP_MODE` (`tls`
для implicit TLS либо `starttls` для обязательного STARTTLS), `SMTP_FROM`
(например, `poligon@decisionx.ru`) и при необходимости пару
`SMTP_USERNAME` / `SMTP_PASSWORD`. Храните реальные данные SMTP в окружении
процесса или в закрытом `.env`. Адрес получателя может быть в другом домене.

Все пути ниже имеют префикс `/api/v1`.

| Метод и путь | Тело запроса | Результат |
| --- | --- | --- |
| `POST /auth/register` | `email`, `nickname`, `password` | `202` с `challenge_id`, `expires_in` и `resend_after` |
| `POST /auth/register/verify` | `challenge_id`, `code` | `201`, аккаунт и cookie-сессия |
| `POST /auth/login` | `email`, `password` | `200`, идентификатор, имя и cookie-сессия |
| `GET /me` | — | ID, ник, email, статус подтверждения, дата создания, роли в проектах и CSRF текущей сессии |
| `PATCH /me` | `nickname` | Обновлённый профиль |
| `POST /me/email` | `email`, `current_password` | `202` с новым `challenge_id` |
| `POST /me/email/verify` | `challenge_id`, `code` | Подтверждает новый адрес |
| `POST /auth/password/reset/request` | `email` | `202` с `challenge_id` независимо от наличия аккаунта |
| `POST /auth/password/reset/confirm` | `challenge_id`, `code`, `new_password` | Устанавливает пароль |
| `POST /me/password` | `current_password`, `new_password` | Меняет пароль |
| `DELETE /me` | `current_password` | Удаляет аккаунт и доступ к проектам |
| `POST /auth/logout` | — | Отзывает текущую сессию |

До ввода кода регистрации аккаунт и сессия отсутствуют. Код — строка из
восьми цифр, включая возможный начальный ноль. Он действует 10 минут,
принимается один раз и допускает пять попыток. Для повторной отправки
вызовите исходный метод через минуту и сохраните новый `challenge_id`.
После пяти писем одного назначения на один адрес действует часовой лимит.
Если SMTP не настроен, API отправки отвечает `503 EMAIL_UNAVAILABLE`.
Ответ `202` подтверждает приём запроса. Ошибки доставки появляются в
журнале Platform с указанием назначения письма.

POST и PATCH принимают JSON, как и DELETE профиля. Передавайте `Origin`,
совпадающий с `PUBLIC_ORIGIN`. Для защищённых изменений дополнительно
нужен `X-CSRF-Token` из `GET /me` и cookie-сессия. При размещении UI и API
на одном адресе используйте `credentials: 'same-origin'`.
`GET /auth/login` в режиме паролей отвечает `405`.

Код при регистрации подтверждает владение адресом. После подтверждения вход
работает по почте и паролю. Адрес нормализуется в нижний регистр, длина
пароля составляет 15–128 символов. Старые аккаунты сохраняют UUID, проекты
и вход с телом `{ "username": "...", "password": "..." }`, пока пользователь
не подтвердит почту через `/me/email` и `/me/email/verify`. Для таких аккаунтов
`email`, `created_at` или оба поля могут быть `null`.
Смена адреса, смена и сброс пароля завершают все сессии. Для удаления
последнего владельца общего проекта сначала назначьте ещё одного владельца.
Данные проектов и история прогонов сохраняются. Личные проекты удалённого
аккаунта становятся недоступны.

Перед выкладкой примените `platform migrate` новым бинарником. Миграция 3
обновляет существующую PostgreSQL с сохранением аккаунтов. За Nginx
с loopback-привязкой `HTTP_ADDR` задайте `AUTH_TRUST_PROXY=true` и перезаписывайте
`X-Real-IP` директивой `proxy_set_header X-Real-IP $remote_addr;`.

```sh
docker compose --profile oidc up -d keycloak
```

Для Go-процесса на хосте: `OIDC_ISSUER=http://localhost:8081/realms/poligon`, `OIDC_CLIENT_ID=poligon-platform`, пустой `OIDC_CLIENT_SECRET`. Импортирован local-only пользователь `developer` с паролем `local-development-only`. Для контейнерного OIDC issuer должен разрешаться одинаково из браузера и контейнера; настроить общий DNS/reverse proxy. Профиль Compose предназначен для локальной разработки.

Cookie-сессия непрозрачная, срок 8 часов; в БД только hash. Cookie HttpOnly и SameSite=Lax. Nginx и приложения за HTTPS используют Secure cookie. Изменяющие запросы требуют `Origin`, совпадающий с `PUBLIC_ORIGIN`, и `X-CSRF-Token` из `/me`. Logout отзывает серверную сессию и закрывает SSE при следующей проверке доступа. Проекты и сессии ссылаются на постоянный UUID пользователя.

Роли: owner управляет участниками и credentials, editor редактирует версии и запускает испытания, viewer читает. Последнего owner удалить или понизить нельзя. Чужие ресурсы отвечают 404.

## Проверки

```sh
make lint
make test
make contracts
make build

# Выделенная тестовая БД: пользователь должен иметь CREATEDB.
TEST_DATABASE_URL='postgres://platform:password@localhost:5432/postgres?sslmode=disable' \
TEST_NATS_URL='nats://localhost:4222' make integration
```

Каждый DB-тест создаёт собственную временную database и удаляет её после завершения. NATS-проверке нужен отдельный тестовый JetStream без конкурирующего Runner. Не указывать рабочие инфраструктурные credentials. Без переменных DB/NATS соответствующие интеграционные тесты явно пропускаются.

Покрыты конкурентная HTTP-идемпотентность, CSRF/tenant isolation/last owner, OIDC с подписанными токенами, If-Match, недоступный validator, повторный claim, stale attempt, lease recovery, отмена, manual evaluation, immutable upload/checksum, executed→assessment→report, восстановление progress, SSE replay/logout и 20 активных execution leases.

Текущие результаты и ограничения проверки: [docs/verification.md](docs/verification.md).

## Эксплуатация

- Настройки передаются через env, пример — `.env.example`.
- Concurrency: 5 на проект по умолчанию, 50 глобально; оценки — 5/20 отдельно.
- Оператор меняет проектную квоту: `platform quota PROJECT_UUID 20`.
- Глобальные лимиты: `GLOBAL_CONCURRENCY`, `GLOBAL_EVALUATION_CONCURRENCY`.
- Логи JSON; OTLP export включается через `OTEL_EXPORTER_OTLP_ENDPOINT`.
- `/metrics` требует `Authorization: Bearer $METRICS_TOKEN`.
- NATS ACL в `deploy/nats.conf`; bounded streams используют `DiscardNew`.
- Credentials зашифрованы AES-256-GCM; `CREDENTIAL_MASTER_KEY` хранить отдельно от БД.
- Retention артефактов — минимум 30 дней. Удаление запускается оператором: `platform purge-expired --apply`. Активный run или evaluation не удаляется; неудачное удаление повторяется по durable reservation.
- Проверка хранилища после restore: `platform verify-artifacts`.

Runbook и restore: [docs/operations.md](docs/operations.md). Решения и ограничения: [docs/decisions.md](docs/decisions.md).
