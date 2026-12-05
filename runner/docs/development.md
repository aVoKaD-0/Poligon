# Разработка и эксплуатация Runner

## Локальное окружение

Для Go-команд нужен toolchain версии, указанной в [go.mod](../go.mod). Выполняйте команды из каталога `runner`.

1. Поднимите [закреплённую Platform](integration.md#версии) с PostgreSQL, MinIO и NATS. Выполните `platform migrate`, `platform seed` и `platform seed-integration`, затем запустите Platform с `VALIDATOR_WIRE_MODE=struct-proposal`. Для Runner используйте учётную запись из `platform/deploy/nats.conf`.
2. Запустите закреплённые Environment и Intelligence в их интеграционных профилях. Для Environment из его каталога выполните `go run ./cmd/server` с `ENVIRONMENT_MODE=integration`. Для Intelligence из его каталога выполните `python -m poligon_intelligence.cli serve --profile integration` после установки его зависимостей, с `INTELLIGENCE_BIND=127.0.0.1:9092`.
3. Сверьте адреса с [шаблоном Runner](../.env.example). Задайте `RUNNER_CONTROL_TOKEN` из `RUNNER_SERVICE_TOKEN` Platform, а `RUNNER_ENVIRONMENT_TOKEN` и `RUNNER_INTELLIGENCE_TOKEN` из `RUNNER_SERVICE_TOKEN` соответствующих провайдеров. Загрузите настройки в окружение процесса.

Пример для PowerShell с адресами по умолчанию и уже заданными паролем NATS и сервисными токенами:

```powershell
$env:RUNNER_MODE = "local"
$env:RUNNER_NATS_USER = "runner"
$env:RUNNER_HTTP_JSON_PROPOSAL = "true"
go build ./...
go run ./cmd/runner
```

## Docker

[Dockerfile](../Dockerfile) собирает статический бинарник и запускает его от пользователя `runner`. Для текстового профиля Runner и оба провайдера должны видеть одни и те же loopback-адреса. Для приведённого запуска в отдельной Docker-сети оставьте оба токена провайдеров пустыми. Уберите строку `RUNNER_TEMP_DIR` из `.env`, чтобы сохранить значение образа, или укажите `/var/lib/runner` явно.

```sh
docker build -t poligon-runner:local .
docker run --rm --name poligon-runner --network poligon-local --env-file .env --stop-timeout 30 poligon-runner:local
```

Health check образа обращается к `http://127.0.0.1:8091/livez` внутри контейнера. При смене порта нужно согласовать команду проверки. При использовании mTLS передайте сертификаты и ключ как файлы, доступные пользователю Runner внутри контейнера.

## Тестирование

```sh
go test ./...
go test -race ./...
go vet ./...
```

Обычный набор тестов запускает JetStream и локальные gRPC, HTTP и WebSocket fixtures. На Windows для race detector нужен CGO и совместимый MinGW-w64. Укажите `CGO_ENABLED=1` и компилятор в `CC`. В [отчёте о проверках](verification.md) приведены команды для fuzz, нагрузочного стенда, настоящих Platform, Environment и MinIO. Команды `make build`, `make test`, `make race`, `make vet` и `make bench` определены в [Makefile](../Makefile).

### Интеграционные проверки

Подготовьте отдельный стенд по инструкциям выше и задайте те же настройки Runner, что при запуске. Для проверки включите `ALLOW_PRIVATE_AGENTS=true` и добавьте `127.0.0.1` в `AGENT_ALLOWED_HOSTS` Platform. Тест поднимает собственный Runner и локальные HTTP-агенты. Используйте отдельную БД и durable consumer для стенда. Для выгрузки зависимостей на Windows используйте `git -c core.autocrlf=false archive`, чтобы сохранить байты схем.

```powershell
$env:POLIGON_PLATFORM_TEST_DIR = 'C:\stand\platform'
$env:POLIGON_INTELLIGENCE_TEST_DIR = 'C:\stand\intelligence'
$env:POLIGON_PLATFORM_TEST_URL = 'http://127.0.0.1:8080'
$env:POLIGON_ENVIRONMENT_TEST_URL = 'http://127.0.0.1:8081'
$env:RUNNER_INTELLIGENCE_GRPC_ADDR = '127.0.0.1:9092'
go test -count=1 ./...
go vet ./...
```

`TestRealIntelligenceSimulation` вызывает настоящий Python gRPC и проверяет повтор шага после потери ответа. `TestRealEnvironmentTimeoutAfterSave` проверяет восемь маршрутов, повтор открытия и изоляцию попыток. `TestPublishedTextExecution` публикует сценарий через Platform, исполняет buggy и fixed варианты и проверяет manifest, скачанные артефакты и назначение оценки. Проверка итогового verdict зависит от NATS-воркера Intelligence.

## Диагностика и остановка

Runner пишет структурированные JSON-логи в stderr. Для диагностики используйте HTTP-адрес из `RUNNER_DIAGNOSTICS_ADDR`.

| Маршрут | Что проверить |
|---|---|
| `GET /livez` | HTTP 200, если процесс отвечает |
| `GET /readyz` | HTTP 200 при активном подписчике, доступных NATS и Control, успешной аутентификации gRPC у двух провайдеров и доступном HTTP Environment. Иначе HTTP 503 |
| `GET /metrics` | Счётчики и длительности исполнения. На loopback токен можно не задавать. С заданным токеном нужен заголовок `Authorization: Bearer <token>`. Вне loopback без токена маршрут отсутствует |
| `GET /debug/pprof/` | Профили при `RUNNER_PPROF=true`, loopback-адресе и диагностическом токене |

При ошибке подключения проверьте адреса из окружения процесса, права пользователя NATS и настройки общего durable. При отказе загрузки проверьте доступность подписанного URL из сети Runner и соответствие его хоста `RUNNER_UPLOAD_HOSTS`. Для журналов выделите временный каталог с достаточной квотой. После аварийной остановки в нём могут остаться файлы.

Остановите локальный процесс через Ctrl+C или отправьте `SIGTERM`. Runner прекращает приём заданий и ждёт активные слоты до `RUNNER_DRAIN_TIMEOUT`. Дайте процессу время на drain и завершение служебных операций перед принудительной остановкой.
