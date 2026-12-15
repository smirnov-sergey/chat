# Docker

## Development

Требуются Docker Desktop с Linux containers, BuildKit и Compose 2.23+.
Команды выполняются из корня репозитория.

Если `.env` ещё нет, его можно создать командой `Copy-Item .env-example .env`.
Для запуска нужны `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` и
`POSTGRES_PORT` (например, `5432`). При локальном запуске Go используются
`POSTGRES_HOST=127.0.0.1` и `POSTGRES_SSLMODE=disable`. Для HTTP нужна настройка
`SESSION_COOKIE_SECURE=false`, поскольку по умолчанию сессионная cookie
предназначена для HTTPS. Параметры хранилища описаны в
[конфигурации README](../README.md#конфигурация).

Запуск приложения и PostgreSQL с обновлением Go-кода:

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up --build --watch
```

Для одновременного запуска с production-сборкой dev-сервер можно опубликовать
на порту 8083. Без `CHAT_DEV_HTTP_PORT` используется порт 8080.

```powershell
$env:CHAT_DEV_HTTP_PORT = '8083'
docker compose --env-file .env -f docker/docker-compose.dev.yml up --build --watch
```

Проверка запуска из другого терминала. При заданном `CHAT_DEV_HTTP_PORT`
в URL используется этот порт.

```powershell
curl.exe -i http://127.0.0.1:8080/health
docker compose --env-file .env -f docker/docker-compose.dev.yml ps
```

Ожидаются `200 OK` от `/health` и статус `healthy` у PostgreSQL.
При уровне `INFO` или `DEBUG` приложение также пишет `PostgreSQL connected`
и `HTTP server listening` с адресом контейнера в поле `addr`.
Проверка `/health` не подтверждает наличие прикладных таблиц.
Миграции для регистрации и входа применяются отдельной командой.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec app go run ./cmd/migrate up
```

Сохранение изменения в Go-файле запускает пересборку и перезапуск приложения.
Изменения `.env` применяются повторным `up --build --watch` после остановки.
При пересоздании приложения счётчики ограничителя запросов обнуляются;
сессии сохраняются в PostgreSQL.

## Что настроено

- `app.build` собирает образ из `Dockerfile.dev`; `.env` в образ не копируется.
- `env_file` передаёт `.env` контейнеру; `environment` переопределяет
  `HTTP_ADDR` на `:8080`, чтобы сервер принимал подключения извне контейнера.
- PostgreSQL также читает `.env` через `env_file`. Compose публикует порт хоста
  `5432`, если `POSTGRES_PORT` не задан или пуст. Другой порт берётся из
  корневого `.env`, переданного через `--env-file .env`. В GoLand он задаётся
  как файл переменных Compose.
- `develop.watch` пересобирает образ при изменении кода или файлов сборки.
  Ошибка компиляции не останавливает уже работающий контейнер.
- Бинарник собирается в образе и запускается напрямую, получая сигналы Docker.
  `RUN --mount=type=cache` сохраняет кэш компиляции между сборками.
- `postgres_data` хранит данные базы отдельно от контейнера.
- `storage` хранит фото отдельно от контейнера приложения и монтируется
  в `/app/storage/files`. Compose переопределяет `STORAGE_DIR` этим путём;
  при локальном запуске Go используется значение из окружения или `.env`.
  Файлы хоста в `storage/` и файлы этого volume — разные хранилища.
- `depends_on` запускает приложение после готовности базы.
  Приложение проверяет соединение за 5 секунд; при ошибке HTTP не запускается.
- `stop_grace_period` даёт приложению 15 секунд на остановку.
  Приложение ограничивает собственное ожидание запросов 10 секундами.
- Оба опубликованных порта доступны только локально.

## База данных

С хоста: `127.0.0.1:POSTGRES_PORT`. Из `app`: `postgres:5432`.
В Compose параметры `POSTGRES_HOST` и `POSTGRES_PORT` для приложения
переопределяются на `postgres` и `5432`: опубликованный порт хоста здесь не используется.
`POSTGRES_USER` — superuser; это только development-окружение.

SQL-проверка для пользователя и базы `chat`. Значения `-U` и `-d`
соответствуют настройкам в `.env`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec postgres psql -h 127.0.0.1 -U chat -d chat -W
```

При входе через `psql` используется пароль из `.env`. Текущую базу и
пользователя показывает `SELECT current_database(), current_user;`.
Для выхода из `psql` используется `\q`. Успешный healthcheck подтверждает
готовность PostgreSQL к подключениям.

## Остановка и данные

`Ctrl+C` останавливает режим разработки. Удалить контейнеры, сохранив данные:

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml down
```

**`down -v` удаляет оба volumes вместе с данными: базу и фото.**
Обычные `down`, пересборка образа и пересоздание контейнеров сохраняют volumes.
После удаления volumes PostgreSQL создаёт новую пустую базу: нужно повторно
применить миграции и зарегистрировать пользователей. Резервная копия приложения
должна включать и базу, и файловое хранилище.
Параметры пользователя, пароля и базы применяются только при первом создании
пустого PostgreSQL volume. Изменение `.env` не меняет их в существующей базе.
Смена major-версии PostgreSQL требует миграции данных.

Для проверки сохранности через `psql` создаётся тестовая таблица с одной
строкой. После `down` и повторного запуска Compose строка должна сохраниться.
Проверка заканчивается удалением тестовой таблицы.

## Тестирование

Подготовка отдельной базы и команды тестирования описаны в
[`docs/TESTING.md`](../docs/TESTING.md).

## Swagger UI

```powershell
docker compose -f docker/docker-compose.swagger.yml up
```

Адрес: <http://localhost:8081/#/>. Остановка — `Ctrl+C`.

## Production

Локальный запуск требует `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`
и `MAX_PHOTO_SIZE` в корневом `.env`. Команды выполняются из корня репозитория.

```powershell
docker compose -f docker/docker-compose.yml up --build -d
docker compose -f docker/docker-compose.yml ps -a
curl.exe -fsS http://127.0.0.1:8080/health
curl.exe -fsS http://127.0.0.1:8080/api/health
```

Compose собирает образ `chat:local` с сервером, миграциями и готовым фронтендом.
Node.js используется на этапе сборки. После готовности PostgreSQL сервис `migrate`
запускает `migrate up` из того же образа. Сервер стартует после успешного завершения
миграций. Ожидается, что `migrate` завершится с кодом 0, а оба запроса вернут HTTP 200.

Откройте веб-интерфейс по `http://127.0.0.1:8080/`. Go отдаёт файлы из
`/app/frontend`, а браузер отправляет API-запросы через `/api/` на том же адресе.
Compose задаёт путь внутри контейнера через `FRONTEND_DIR`.
Порт production по умолчанию — `8080`. Если он занят, задайте другой порт
через `CHAT_PROD_HTTP_PORT` в терминале или в корневом `.env`. Например, для
одновременного запуска с development на `8080`:

```powershell
$env:CHAT_PROD_HTTP_PORT = '8084'
docker compose -f docker/docker-compose.yml up --build -d
curl.exe -fsS http://127.0.0.1:8084/api/health
```

Используйте выбранный порт в адресе браузера и HTTP-командах ниже. Для локального HTTP
у сессионной cookie отключён флаг `Secure`. PostgreSQL доступен контейнерам
по `postgres:5432`.
У проекта `chat` отдельные от `chat-dev` тома для базы и фото.

Docker хранит логи `app`, `migrate` и `postgres` через драйвер `local`.
Лимит на контейнер — пять файлов по 10 МБ. При ротации Docker удаляет
самый старый файл. Настройки применяются при создании контейнера.

```powershell
docker compose -f docker/docker-compose.yml up -d
docker inspect --format '{{json .HostConfig.LogConfig}}' (docker compose -f docker/docker-compose.yml ps -aq)
docker compose -f docker/docker-compose.yml logs postgres migrate app
```

В выводе `inspect` для каждого контейнера ожидается драйвер `local`
с параметрами `max-size=10m` и `max-file=5`. Сервер и миграции пишут
JSON-логи.

Остановка с сохранением томов:

```powershell
docker compose -f docker/docker-compose.yml down
```

### Резервное копирование

Команды выполняются из корня проекта в PowerShell 7.4 или новее.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$source = @('-p', 'chat', '-f', 'docker/docker-compose.yml')
$backupDir = Join-Path $env:USERPROFILE "chat-backups/$(Get-Date -Format 'yyyyMMdd-HHmmss')"
New-Item -ItemType Directory -Path $backupDir | Out-Null
$keepAppStopped = $false
```

Для пробного восстановления нужны свежее контрольное сообщение, его ID
переписки и загруженный аватар. Блок ниже сохраняет хеш аватара, который отдаёт
API. При обычном бэкапе этот блок можно пропустить.

```powershell
$credential = Get-Credential -Message 'Пользователь Chat с контрольным сообщением и аватаром'
$login = @{
    username = $credential.UserName
    password = $credential.GetNetworkCredential().Password
} | ConvertTo-Json
$profile = Invoke-RestMethod http://127.0.0.1:8080/auth/login -Method Post `
    -ContentType 'application/json' -Body $login -SessionVariable sourceSession
$photoPath = "/users/$($profile.id)/photo"
$samplePhoto = Join-Path $backupDir 'avatar-original.bin'
Invoke-WebRequest "http://127.0.0.1:8080$photoPath" -WebSession $sourceSession -OutFile $samplePhoto
$photoHash = (Get-FileHash $samplePhoto -Algorithm SHA256).Hash
```

На время копирования сервер останавливается. PostgreSQL продолжает работать.
Одноразовые контейнеры пишут `chat.dump` и `avatars.tar.gz` прямо в папку
на хосте. Том аватаров при чтении подключается только для чтения.

```powershell
docker compose @source stop app
$backupComplete = $false
try {
    docker compose @source run --rm --no-deps -T --entrypoint sh `
        --volume "${backupDir}:/backup" postgres -ec `
        'PGPASSWORD="$POSTGRES_PASSWORD" pg_dump -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc -f /backup/chat.dump'

    docker compose @source run --rm --no-deps -T --user 0:0 `
        --volume "${backupDir}:/backup" --volume 'storage:/app/storage/files:ro' `
        app tar -czf /backup/avatars.tar.gz -C /app/storage/files .
    $backupComplete = $true
} finally {
    if (-not $keepAppStopped -or -not $backupComplete) {
        docker compose @source start app
    }
}
```

Резервная копия готова после успешного выполнения обеих команд. Дамп и
архив аватаров хранятся вместе.

### Пробное восстановление

Восстановление выполняется в той же сессии PowerShell с тем же `.env`. Отдельное имя
Compose-проекта создаёт пустые тома. Временный файл конфигурации публикует
HTTP на `127.0.0.1:8082`, пока исходный Chat работает на порту 8080.

```powershell
$restoreProject = "chat-restore-$(Get-Date -Format 'yyyyMMddHHmmss')"
$override = New-TemporaryFile
@'
services:
  app:
    ports: !override
      - "127.0.0.1:8082:8080"
'@ | Set-Content -LiteralPath $override.FullName -Encoding utf8
$restore = @('-p', $restoreProject, '-f', 'docker/docker-compose.yml', '-f', $override.FullName)

docker compose @restore up -d --wait postgres
docker compose @restore run --rm --no-deps -T --entrypoint sh `
    --volume "${backupDir}:/backup:ro" postgres -ec `
    'PGPASSWORD="$POSTGRES_PASSWORD" pg_restore -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" --single-transaction /backup/chat.dump'

docker compose @restore run --rm --no-deps -T --user 0:0 `
    --volume "${backupDir}:/backup:ro" app tar -xzf /backup/avatars.tar.gz `
    --numeric-owner --same-permissions -C /app/storage/files

docker compose @restore up -d
```

Для проверки используются тот же пользователь, ID переписки и текст
контрольного сообщения. Команды проверяют наличие сообщения в истории
и сравнивают хеш скачанного аватара с сохранённым.

```powershell
$conversationID = 123
$expectedMessage = 'Контрольное сообщение'
$restoreUrl = 'http://127.0.0.1:8082'

Invoke-RestMethod "$restoreUrl/auth/login" -Method Post -ContentType 'application/json' `
    -Body $login -SessionVariable restoredSession | Out-Null
$history = Invoke-RestMethod "$restoreUrl/conversations/$conversationID/messages" -WebSession $restoredSession
if ($history.messages.text -cnotcontains $expectedMessage) {
    throw 'Контрольное сообщение отсутствует в истории'
}

$restoredPhoto = Join-Path $backupDir 'avatar-restored.bin'
Invoke-WebRequest "$restoreUrl$photoPath" -WebSession $restoredSession -OutFile $restoredPhoto
if ((Get-FileHash $restoredPhoto -Algorithm SHA256).Hash -ne $photoHash) {
    throw 'Хеш восстановленного аватара не совпал'
}
```

Очистка после проверки выполняется с тем же массивом `$restore` и удаляет
контейнеры и тома проекта `chat-restore-...`.

```powershell
docker compose @restore down --volumes
Remove-Item -LiteralPath $override.FullName
```

### Обновление приложения

Этот порядок рассчитан на обновление Chat с той же major-версией PostgreSQL.

1. [Резервная копия](#резервное-копирование) создаётся на текущей версии.
   Перед блоком с `stop app` используется `$keepAppStopped = $true`, чтобы
   после успешного бэкапа сервер остался остановлен до завершения обновления.
2. Код обновляется до нужной версии в той же сессии PowerShell. Если изменения
   уже опубликованы в текущей ветке, подходит команда `git pull --ff-only`.
3. Compose собирает новый образ с Go и фронтендом. Сервис `migrate` применяет
   миграции из образа, после чего запускается `app`. База и аватары остаются
   в прежних томах.

```powershell
docker compose @source up --build -d
docker compose @source ps -a
docker compose @source logs --tail 30 migrate app
curl.exe -fsS --retry 10 --retry-connrefused --retry-delay 1 --max-time 5 http://127.0.0.1:8080/health
curl.exe -fsS http://127.0.0.1:8080/api/health
```

Ожидается, что `migrate` завершится с кодом 0, а `/health` вернёт HTTP 200.
Затем откройте `http://127.0.0.1:8080/` и проверьте вход под существующим
пользователем и историю переписки.
При ошибке миграции сервер остаётся остановленным. Причина доступна в
`docker compose @source logs migrate`. Для возврата к предыдущей версии
после изменения схемы резервная копия восстанавливается в чистом окружении
с прежней версией приложения.

## Сбор логов через Vector

Vector запускается отдельно от Chat и читает логи контейнера через Docker API.
В [конфигурации](vector/vector.yaml) три звена.

1. `sources.chat_dev` и `sources.chat_prod` читают логи сервиса `app`
   из Compose-проектов `chat-dev` и `chat`.
2. `transforms.parse_chat` разбирает JSON и определяет окружение по метке
   проекта. У обычной текстовой строки сохраняется поле `message`.
3. `sinks.console` выводит результат в stdout Vector, а `sinks.elasticsearch`
   отправляет те же записи в Elasticsearch.

Доступ к Docker-сокету используем для локального сбора. Суффикс `:ro`
относится к монтированию сокета. Права на вызовы Docker API он не ограничивает.

Сборщик может работать с [development](#development) и [production](#production)
одновременно.
Команды выполняются из корня репозитория.

```powershell
docker compose -f docker/docker-compose.logs.yml run --rm --no-deps vector test /etc/vector/vector.yaml
docker compose -f docker/docker-compose.logs.yml up -d --wait
docker compose -f docker/docker-compose.logs.yml logs -f --no-log-prefix vector
```

Работающий Vector перечитывает изменённую конфигурацию после
`docker compose -f docker/docker-compose.logs.yml restart vector`.

После строки `Started watching for container logs` запрос к `/health`
на нужном порту даёт в выводе Vector JSON-запись с `msg: "request"`,
`route: "/health"`, `request_id` и `data_stream.namespace`.
При успешной отправке сообщения в записи запроса
появится `conversation_message_id`. Если воркер обработает упоминание,
по тому же ID можно найти и его запись.

Просмотр логов завершается через `Ctrl+C`. Стек останавливается отдельной командой.

```powershell
docker compose -f docker/docker-compose.logs.yml down
```

### Поиск логов в Elasticsearch

Elasticsearch хранит dev-логи в `logs-chat-dev`, а логи локальной
production-сборки в `logs-chat-prod`. Поток данных (*data stream*)
даёт одно имя для поиска по индексам логов. Vector сохраняет время записи
от Docker и передаёт его как `@timestamp`. Elasticsearch создаёт каждый
поток при первой записи по
[встроенному шаблону `logs-*-*`](https://www.elastic.co/docs/solutions/observability/logs/logs-index-template-defaults).

В локальном проекте сборки логов Elasticsearch работает без аутентификации.
Порт 9200 доступен внутри сети Compose. Пример PowerShell отправляет запрос
к локальной production-сборке и ищет запись по ID запроса. Для dev используются
порт development Compose и поток `logs-chat-dev`.

```powershell
$response = Invoke-WebRequest http://127.0.0.1:8080/health
$requestId = $response.Headers['X-Request-ID'][0]
docker compose -f docker/docker-compose.logs.yml exec -T elasticsearch curl -fsS --get --data-urlencode "q=request_id:$requestId" 'http://127.0.0.1:9200/logs-chat-prod/_search?pretty'
```

Сразу после запроса результат может быть пустым. Поиск можно повторить через
несколько секунд. В `hits.hits[]._source` ожидаются `request_id`,
`route: "/health"` и `@timestamp`. Поиск по `q=conversation_message_id:42`,
где `42` — ID сообщения с упоминанием, возвращает HTTP-запись и запись
фонового обработчика.

Данные Elasticsearch хранятся в томе `elasticsearch_data` и сохраняются
после `down`. Ошибка `vm.max_map_count` разбирается в
[настройке памяти Elasticsearch для Docker Desktop](https://www.elastic.co/docs/deploy-manage/deploy/self-managed/vm-max-map-count).

При постоянной работе стека в Elasticsearch нужно задать срок хранения логов dev и prod с автоматическим удалением старых записей.

### Поиск логов в Kibana

Kibana — веб-интерфейс для поиска и просмотра записей в Elasticsearch.
Команда запуска локального стека выполняется из корня проекта.

```powershell
docker compose -f docker/docker-compose.logs.yml up -d --wait
```

После запуска Kibana доступна на <http://127.0.0.1:5601>. Для первого поиска
нужна запись, например запрос к `/health` после начала сбора логов Vector.
Поиск использует *data view* — настройку источника данных и поля времени.

1. В **Stack Management → Data Views** создаются представления для
   `logs-chat-dev` и `logs-chat-prod`. В каждом **Index pattern** содержит имя
   потока, а **Timestamp field** — `@timestamp`.
2. В **Discover** выбирается представление нужного окружения и интервал
   **Last 15 minutes**. В режиме ES|QL поток указывается после `FROM`.
3. Запрос KQL `route: "/health"` показывает записи с `request_id`.
   Для сообщения с упоминанием запрос `conversation_message_id: 42`,
   где `42` — ID сообщения, показывает HTTP-запись и результат обработки
   упоминания.

Представления сохраняются в Elasticsearch. Записи, ранее собранные в
`logs-chat-local`, остаются в старом потоке.
[Настройка data view в Kibana](https://www.elastic.co/docs/explore-analyze/find-and-organize/data-views)
