# Выкладка Environment на приватный стенд

Ниже используется исходный код в `/work/Poligon/environment` и серверный каталог `/work/environment` для конфигурации и бинарника. Владелец стенда подставляет фактические пути, проверяет доступность Docker, архитектуру и лимит памяти сервера.

## Docker Compose

Сборка образа из каталога исходников:

```sh
docker build -t poligon-environment:local .
```

Скопируйте `.env.compose.example` в `/work/environment/environment.env` и задайте токены в приватном файле с правами `0600`. Укажите владельца файла, от которого запускается Compose. Добавьте Environment в общий серверный Compose:

```yaml
services:
  environment:
    build:
      context: /work/Poligon/environment
    env_file:
      - /work/environment/environment.env
    restart: unless-stopped
```

Environment, Platform, Runner и MinIO должны быть доступны в общей сети. При отдельных Compose-проектах подключите их к согласованной общей сети. Для Environment не добавляйте `ports:`: HTTP `http://environment:8081` и gRPC `environment:9091` доступны внутри сети. У Environment адрес Control — `platform:9090`. У Platform настройте `ENVIRONMENT_GRPC_ADDR=environment:9091` и `VALIDATOR_WIRE_MODE=struct-proposal`. У Runner задайте `RUNNER_ENVIRONMENT_URL=http://environment:8081` и `RUNNER_ENVIRONMENT_GRPC_ADDR=environment:9091`. Для общего прогона зарегистрируйте каталог командой `seed-integration` в целевой БД Platform после миграции и обычного seed.

Из каталога общего Compose:

```sh
docker compose up -d --build environment
docker compose logs --tail=100 environment
```

HTTP-проверка из контейнера Environment:

```sh
docker compose exec environment wget -qO- http://127.0.0.1:8081/health
```

Этот запрос проверяет HTTP-процесс. Доступность gRPC из Platform, авторизация и доступ к MinIO проверяются отдельно при приёмке.

## Бинарник и Supervisor

Из каталога исходников с Go не ниже версии из `go.mod`:

```sh
# Выберите amd64 для x86_64 или arm64 для aarch64.
mkdir -p bin
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/environment-linux-amd64 ./cmd/server
```

Разместите подходящий Linux-бинарник как `/work/environment/environment` с правом исполнения. Для процессов, разделяющих один сетевой контур (один хост или серверный контейнер), используйте `.env.integration.example` как шаблон для `/work/environment/environment.env`. В нём HTTP, gRPC и Control используют `127.0.0.1`. При использовании Supervisor env-файл должен быть совместим с POSIX shell. Файл читает только пользователь, под которым работает Environment. Для ручной проверки под этим пользователем:

```sh
cd /work/environment
set -a
. ./environment.env
set +a
exec ./environment
```

Пример секции Supervisor. Если `supervisord` запущен от root, добавьте `user=` с именем выделенного пользователя стенда:

```ini
[program:environment]
directory=/work/environment
command=/bin/sh -c 'set -a && . /work/environment/environment.env && exec /work/environment/environment'
autostart=true
autorestart=true
stdout_logfile=/dev/stdout
stdout_logfile_maxbytes=0
stderr_logfile=/dev/stderr
stderr_logfile_maxbytes=0
```

В этом примере логи уходят в stdout/stderr Supervisor. Ротацию настраивает владелец стенда в используемом сборщике логов. HTTP проверяется из того же сетевого контура по `http://127.0.0.1:8081/health`.

## Токены и хранилище

Владелец стенда задаёт три разных значения в приватных env-файлах. Для каждой строки обе стороны получают одно значение.

| Environment | Соседний сервис |
|---|---|
| `RUNNER_SERVICE_TOKEN` | `RUNNER_ENVIRONMENT_TOKEN` у Runner |
| `PLATFORM_SERVICE_TOKEN` | `PLATFORM_SERVICE_TOKEN` у Platform |
| `ENVIRONMENT_CONTROL_TOKEN` | `ENVIRONMENT_SERVICE_TOKEN` у Platform Control |

Compose Platform может обращаться к MinIO по `minio:9000`. Platform подписывает URL с отдельной настройкой `S3_PUBLIC_ENDPOINT`. Адрес в подписанной ссылке должен быть доступен Environment для загрузки, Platform и другим потребителям по их роли, а браузеру — для скачивания. Проверьте адрес с целевого стенда: `localhost:9000` в URL указывает на собственный сетевой контур получателя. Environment передаёт URL как получил, без замены хоста или пути. Доступ к PostgreSQL, NATS и учётные данные MinIO ему не выдаются.

## Приёмка

1. Проверить `/health`, затем вызвать из Platform валидаторы Environment по gRPC с согласованным токеном.
2. На тестовой попытке с действующим контекстом Platform вызвать `POST /api/v1/attempts`, выполнить CRM-вызовы и вызвать `FinalizeAttempt`. Сверить регистрацию и чтение JSON snapshot и NDJSON audit из MinIO. Повторить финализацию в том же процессе и сверить обе ссылки. Форматы запросов и проверка с реальным Control описаны в [инструкции интеграции](integration.md).
3. На отдельной тестовой попытке проверить перезапуск. Запрос к старой CRM-сессии должен вернуть HTTP 403, финализация — gRPC `PermissionDenied`. Уже зарегистрированные артефакты предыдущих попыток должны оставаться доступными.
4. Общий прогон с Runner и обработчиком оценки на целевом стенде координирует Platform. В сценарии `timeout-after-save` багованный агент после HTTP 504 создаёт дубликат и получает fail, исправленный оставляет одну заявку и получает pass.
