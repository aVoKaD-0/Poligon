# Контракты и готовность интеграций

## Версии

| Владелец | Зафиксированный источник | Состояние |
|---|---|---|
| Platform | [`2bbe2ec03329b296c7d39db638314e9315b7bfb1`](https://github.com/aVoKaD-0/Poligon/tree/2bbe2ec03329b296c7d39db638314e9315b7bfb1/platform) | Control v1, NATS ACL, registry и каталог `local-text.v1` |
| Environment | [`dd89ab16af83b719a28d393bfcd46d75f4fa12c2`](https://github.com/aVoKaD-0/Poligon/tree/dd89ab16af83b719a28d393bfcd46d75f4fa12c2/environment) | Изолированное открытие, восемь маршрутов CRM и FinalizeAttempt |
| Intelligence | [`ebf55e7d7d85bb11423901aa3f613db9238392bb`](https://github.com/aVoKaD-0/Poligon/tree/ebf55e7d7d85bb11423901aa3f613db9238392bb/intelligence) | Текстовый симулятор `text.v1` и экспорт для каталога Platform |

Тест с `POLIGON_PLATFORM_TEST_DIR` сверяет копии действующих контрактов Platform после нормализации переводов строк. Пути контрактов и SHA-256 исходных Git blobs перечислены в [integration-status.json](integration-status.json).

## Platform

В локальной среде Control принимает `authorization: Bearer <runner-token>`. Для mTLS у сертификата Runner требуется URI SAN `spiffe://poligon/runner`, а сертификат Platform проверяется по доверенному CA и имени сервера. JetStream использует `POLIGON_EXECUTION` и `POLIGON_EVENTS`, созданные Platform. Все реплики одного deployment делят имя durable и настройки AckWait и MaxAckPending.

Задания поступают по subject `poligon.cmd.session.execute.v1`. События используют `poligon.evt.session.{started,progress,executed,failed,cancelled}.v1`. Envelope включает причинный ID команды, корреляционный ID запуска и W3C traceparent. Прогресс несёт тот же ID и порядковый номер, что и запись NDJSON. Platform проверяет scope, worker и актуальность lease. Publish Ack от JetStream подтверждает запись в брокере. Inbox Platform подтверждает применение позже.

При загрузке Runner передаёт подписанные Content-Type, Content-Length и X-Amz-Checksum-Sha256. Адрес подписанного PUT сверяется со списком `RUNNER_UPLOAD_HOSTS`. Повтор Register использует исходные метаданные и upload ID. Manifest отправляется только после проверки ссылок обоих владельцев. Неуспешные терминальные события содержат `evidence_refs` при наличии частичных доказательств. Platform фиксирует этот payload в брокере, но текущий HTTP-отчёт не проецирует ссылки из `session.failed.v1` и `session.cancelled.v1`.

Для локальной публикации сценариев и запуска используется `VALIDATOR_WIRE_MODE=struct-proposal` с двумя провайдерами и зарегистрированным каталогом из `platform/contracts/catalog/integration.v1.json`.

## Environment

Runner открывает попытку через `POST /api/v1/attempts` с полным execution context. Клиент принимает HTTP 201 при открытии и 200 при идентичном повторе. К восьми CRM-запросам Runner добавляет `X-Session-ID`, `X-Execution-Context` и сервисный Bearer. Пустые и отсутствующие fixture-коллекции сохраняют смысл из upstream API. Список маршрутов фиксирован.

| Имя | Аргументы |
|---|---|
| `list_clients` | Пустой объект |
| `get_client`, `get_order`, `cancel_order` | `id` |
| `search_slots` | Необязательные `date`, `service`, `available` |
| `list_orders` | Необязательные `client_id`, `status` |
| `create_order` | `client_id`, `address`, `slot_id` либо `date` и `time_window`. Необязательные `service_type`, `notes` |
| `update_order` | `id` и хотя бы одно поле из `address`, `date`, `time_window`, `slot_id`, `notes` |

Idempotency key передаётся без изменения в заголовке мутации. В закреплённом Environment ключ учитывает только создание заказа. Runner не переотправляет мутации при сетевой ошибке и передаёт HTTP 504 после сохранения как фактический ответ CRM.

Runner вызывает опубликованный `FinalizeAttempt` с контекстом попытки и CRM ID. Environment дожидается начатых мутаций и регистрирует JSON snapshot и NDJSON audit от своего имени. Runner проверяет совпадение контекста и CRM ID, два флага полноты и оба ArtifactRef, затем сверяет ссылки через Control. Вызов идёт под действующим lease, включая финализацию после отмены диалога. При временной ошибке Runner повторяет исходный запрос в пределах общего срока завершения.

## Intelligence

Runner подключает `OpenSimulation`, `NextClientAction` и `CloseSimulation` к `SimulatorFactory`. Open передаёт scope, seed, режим `scripted` из frozen definition и проверенный по [схеме провайдера](../contracts/schemas/intelligence-scenario.json) вложенный `client_known_facts.intelligence_scenario`. Next отсчитывает шаги с нуля и продвигает шаг после проверки ID, номера и содержимого ответа. При `Unavailable` или `DeadlineExceeded` повтор отправляет тот же запрос в пределах дедлайна попытки.

`simulation.status` пишется при изменении `validity` или `reason`, в том числе при немедленном `finish`. При отсутствии подтверждённой валидности используется `unknown`, а `invalid` сохраняется до конца диалога. Причина берётся из metadata, если она там есть, иначе из ответа RPC. Пример записи находится в [fixtures](../contracts/fixtures/simulation.status.v1.ndjson).

## Генерация Go bindings

Оба опубликованных proto хранятся в `contracts/proto/poligon`. Из каталога `runner` с protoc 31.1, protoc-gen-go 1.36.12 и protoc-gen-go-grpc 1.5.1 выполните:

```sh
module=github.com/poligon/runner
for provider in environment intelligence; do
  source=poligon/$provider/v1/$provider.proto
  control=Mpoligon/control/v1/control.proto=$module/contracts/controlv1
  mapping=M$source=$module/contracts/${provider}v1
  protoc -I contracts/proto --go_out=. --go-grpc_out=. \
    --go_opt=module=$module --go-grpc_opt=module=$module \
    --go_opt="$control" --go-grpc_opt="$control" \
    --go_opt="$mapping" --go-grpc_opt="$mapping" "$source"
done
```

Обе генерации импортируют единственный существующий Go-пакет `runner/contracts/controlv1`.

## Предложение wire-протокола агента v1

### `http-json-v1`

Явное включение `RUNNER_HTTP_JSON_PROPOSAL=true` разрешает проверенный в тестах формат. Клиент выполняет JSON POST по единственному зарегистрированному endpoint. Runner создаёт непрозрачный случайный `session_id` для агента. При наличии runtime credential передаёт её как Bearer token только этому endpoint. Redirect, credentials в URL и query запретны.

Каждый запрос содержит `schema_version: 1`, `session_id` и `action`. Допустимы `open`, `exchange`, `close`. Для `exchange` поле `input` содержит `message` или массив `tool_results`. Остальные операции идут без `input`.

Ответ HTTP 200 возвращает те же три поля. Для `exchange` обязательна `reply` с полями `messages`, `tool_calls`, `finished`, `cost_minor` по необходимости. Вызов инструмента содержит уникальный в сессии `id`, `name`, объект `arguments` и необязательный `idempotency_key`. Результат содержит `id`, при наличии фактический `http_status`, тело CRM в `body` и код локальной ошибки в `error`. `finished` завершает сессию и несовместим с запросом инструментов. Суммарный текст одного ответа ограничен 24 КиБ, в ответе допускается до 16 сообщений и 16 вызовов. `cost_minor` представляет неотрицательную стоимость конкретного обмена, которая накапливается за сессию. Отсутствующая стоимость остаётся неизвестной или частичной.

Имена полей чувствительны к регистру. В wire JSON допускается до 64 уровней вложенности и 512 полей в объекте. Строки с символом NUL отклоняются, поскольку Platform сохраняет доказательства в JSONB. Если несколько ответов CRM вместе превышают лимит wire-сообщения, Runner опускает минимальное число тел и помечает эти результаты `response_too_large`. Порядок, идентификаторы и полученные HTTP-статусы сохраняются. Тела остаются в журнале в пределах его лимита. Если даже метаданные результатов не поместятся, Runner завершает сессию до отправки этого пакета вызовов в CRM.

### `ws-pcm-v1`

Реализован проверяемый транспорт предложения с subprotocol `poligon.ws-pcm.v1`. Начальный текстовый JSON frame содержит `schema_version: 1`, `type: open` и `format` с `encoding: s16le`, частотой 8000–48000 Гц и 1–2 каналами. Ответ `accepted` повторяет формат. Дальше идут ограниченные по длине binary frames со строго целым числом семплов. Чтение и запись работают с контекстом и тайм-аутом. Проверено согласование формата и двунаправленная передача.

Подключение этого транспорта к голосовому сценарию, аудиотреки, alignment и прерывания зависят от утверждённого контракта с агентом и Intelligence. Runner сообщает об отсутствующей поддержке голосового диалога через типизированную ошибку интеграции.
