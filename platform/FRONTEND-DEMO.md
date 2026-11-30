# API с заглушками для сайта

Это отдельный публичный демонстрационный сервер. Он совместим с `frontend/src/api/poligon.ts` и `frontend/src/types/poligon.ts` из ветки `poligon-frontend`, commit `b0159fef9e5ad346efa75977bc7c0ff3602b219e`. Обычный сервер `cmd/platform`, его авторизация, API `/api/v1` и интеграционный этап 3 не меняются.

## Что передать фронтендерам

При сборке сайта задать **`VITE_API_BASE_URL=/api`**, если сайт и API работают на одном адресе. После изменения переменной нужно пересобрать фронтенд: `npm run build`.

| Метод | Путь | Ответ |
|---|---|---|
| GET | `/api/catalog` | `{ scenarios: Scenario[], agentVersions: string[] }` |
| GET | `/api/runs` | `Run[]`, новые записи первыми |
| POST | `/api/runs` | HTTP 202, `{ id: string }` |
| GET | `/api/runs/{id}` | `RunReport`; неизвестный ID — HTTP 404 |

Контракт с полями всех ответов и ошибок: [`contracts/openapi/frontend-demo.v1.json`](contracts/openapi/frontend-demo.v1.json). Формат ошибок: `{ "error": { "code": "...", "message": "...", "request_id": "...", "details": {} } }`.

Запрос запуска:

```json
{"scenarioId":"timeout-after-save","agent":"demo-fixed.v1"}
```

В каталоге восемь демонстрационных сценариев и три версии агента:

- `demo-fixed.v1` → `passed`;
- `demo-buggy.v1` → `defect`;
- `demo-unavailable.v1` → `error`, пример технической ошибки.

Новый запуск первые 2 секунды имеет статус `queued`, до 8 секунд — `running`, затем конечный статус. Отчёт постепенно получает события. Фронтенд уже опрашивает его раз в 2,5 секунды. `duration` — секунды либо `null`, `actual` до завершения — `null`; списки всегда массивы. Начальная история содержит `demo-passed`, `demo-defect`, `demo-error`.

Все данные вымышленные, это прямо указано в текстах и заголовке `X-Poligon-Mode: demo`. Настоящие агенты, CRM, Runner и оценщик не вызываются. История общая для посетителей одного процесса и сбрасывается при перезапуске. Максимум 500 записей, затем POST возвращает 429 до перезапуска. Секреты и пользовательские данные этому серверу не передаются. Доступ публичный, вход и CSRF для этого демо не нужны.

## Локальная проверка

Из `platform/`:

```sh
go run ./cmd/frontend-demo
```

По умолчанию слушает `0.0.0.0:8000`. Не требует БД, Go-зависимостей других сервисов, NATS, S3 и `.env`. Для локального фронтенда на другом порту: `VITE_API_BASE_URL=http://localhost:8000/api`; origins `http://localhost:5173` и `http://127.0.0.1:5173` разрешены по умолчанию.

Либо Docker, если он установлен:

```sh
docker compose -f compose.demo.yaml up --build -d
```

## Сборка для вашего сервера

Собрать на своём компьютере; на сервер с 512 МБ отправить готовый бинарник и собранный `dist/`. Node.js и Go для запуска не нужны. На сервере `uname -m` покажет архитектуру: `x86_64` соответствует `amd64`, `aarch64` — `arm64`.

```sh
# Из platform/, Linux x86_64:
make demo-linux
# Для Linux ARM вместо предыдущей команды:
# make demo-linux DEMO_GOARCH=arm64
```

Результат: `bin/frontend-demo-linux-amd64` (либо `...-arm64`). Фронтендер собирает сайт с `VITE_API_BASE_URL=/api`. После загрузки расположить:

```text
/work/frontend-demo          # переименованный Linux-бинарник
/work/frontend/dist/index.html
/work/frontend/dist/assets/...
```

Внутри серверного контейнера:

```sh
cd /work
chmod +x ./frontend-demo
HTTP_ADDR=0.0.0.0:8000 FRONTEND_DIR=/work/frontend/dist \
  nohup ./frontend-demo > /work/app.log 2>&1 < /dev/null &
```

`FRONTEND_DIR` указывает именно на готовый `dist/`, а не на корень репозитория. Один процесс отдаёт сайт на `/`, статические файлы и API на `/api`. Если `FRONTEND_DIR` задан неверно, запуск завершится с понятной ошибкой. Без этой переменной процесс отдаёт только API и служебную информацию на `/`. Порт 8000 должен быть свободен; второй веб-сервер для этого варианта не нужен.

Проверка с компьютера:

```sh
curl -i http://203.31.40.200:8018/livez
curl http://203.31.40.200:8018/api/catalog
curl http://203.31.40.200:8018/api/runs/demo-defect
curl -i http://203.31.40.200:8018/api/runs \
  -H 'Content-Type: application/json' \
  -d '{"scenarioId":"timeout-after-save","agent":"demo-fixed.v1"}'
```

В последнем ответе взять `id`; через 8 секунд `GET /api/runs/{id}` покажет завершённый отчёт. `/livez` и `/readyz` возвращают `{"status":"ok","mode":"demo"}`. Проверять логи: `tail -n 50 /work/app.log`. Сервер не запущен автоматически; подключение, загрузку и запуск выполняет владелец сервера.

## Если сайт размещён отдельно

`VITE_API_BASE_URL` должен содержать полный адрес с `/api`, например `http://203.31.40.200:8018/api`. На API задать `DEMO_ALLOWED_ORIGINS=https://site.example` (точный origin сайта без завершающего `/`; несколько значений через запятую). Поддержаны CORS preflight и `Content-Type`; cookies не используются. Для HTTPS-сайта API тоже должен быть доступен по HTTPS — иначе браузер заблокирует HTTP-запросы. При совместной раздаче через один адрес с `/api` отдельная настройка CORS не требуется.

Настройки: `HTTP_ADDR` имеет приоритет над `PORT`; по умолчанию `0.0.0.0:8000`. `FRONTEND_DIR` и `DEMO_ALLOWED_ORIGINS` необязательны. Для Docker статику можно примонтировать read-only в `/site` и задать `FRONTEND_DIR=/site`.

## Переход на настоящий backend

`/api/catalog` и `/api/runs` — временный контракт адаптера опубликованного фронтенда. Настоящий Platform использует проектные маршруты `/api/v1/projects/{project_id}/...`, cookie-сессии и CSRF. Для перехода обновляется API-клиент фронтенда по `contracts/openapi/platform.v1.json`; одной замены URL недостаточно. Демо не объявляет этап 7 интеграции завершённым.
