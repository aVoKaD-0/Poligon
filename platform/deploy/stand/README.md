# Полный стенд Полигона

Поднимает PostgreSQL, NATS, MinIO, Platform, Runner, Environment, два процесса Intelligence, фронт и nginx на одном узле. Нужен checkout, где лежат каталоги всех сервисов: `platform`, `runner`, `environment`, `intelligence`, `frontend`.

Все контейнеры делят одну сеть. Так сделано из-за требований соседних сервисов: Runner и обработчик оценки Intelligence принимают только адреса loopback.

## Docker

```sh
cd platform/deploy/stand
python3 env.py                      # создаёт .env со случайными секретами
docker compose up --build -d
```

Сайт откроется на `http://localhost:8000`. Профиль `demo` запускает `contract-double` вместо ещё не опубликованных TesterService (№4), ConnectionService (№2) и DeliveryService (№7). Он возвращает примеры из контракта и ничего не анализирует.

Публичный адрес:

```sh
python3 env.py --origin https://poligon.example.ru
# положить fullchain.pem и privkey.pem для poligon.example.ru и s3.poligon.example.ru в nginx/certs
HTTP_BIND=0.0.0.0 HTTP_PORT=80 HTTPS_BIND=0.0.0.0 HTTPS_PORT=443 docker compose up --build -d
```

В профиле `https` новые функции выключены, адреса недостающих сервисов пустые. Заполните в `.env` SMTP, `AGENT_ALLOWED_HOSTS` и поставьте `ALLOW_PRIVATE_AGENTS=false`. Профиль рассчитан на один закрытый узел: служебные вызовы идут внутри него по токенам. Для нескольких узлов нужны mTLS и `APP_ENV=production`.

`docker compose down` сохраняет данные. Ключ `--volumes` удаляет их безвозвратно.

## Без Docker

Нужны PostgreSQL, `nats-server`, `minio`, Python 3.12+ с зависимостями Intelligence (`pip install ".[worker]"`) и собранные `platform`, `runner`, `environment`, `contract-double`.

```sh
python3 deploy/stand/run.py --database-url "$DATABASE_URL" --bin ./bin --double
```

Процессы останавливаются вместе по Ctrl+C. Журналы и данные лежат в `deploy/stand/.state`.

## Проверка

```sh
python3 deploy/stand/smoke.py --origin http://localhost:8000   # для запуска без Docker порт 8080
```

Сценарий создаёт бриф и план, получает согласие и запускает две версии агента через настоящие Runner, Environment и Intelligence. Ожидаемый результат: исправленный агент `pass`, агент с дублем заявки `fail`, сравнение `regressed`.
