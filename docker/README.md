# Docker

## Development

Требуются Docker Desktop с Linux containers, BuildKit и Compose 2.23+.
Команды выполняются из корня репозитория.

Если `.env` ещё нет: `Copy-Item .env-example .env`.
Заполните `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` и
`POSTGRES_PORT` (например, `5432`).
Для локального Go-запуска задайте `POSTGRES_HOST=127.0.0.1` и
`POSTGRES_SSLMODE=disable` (соединение без TLS в development).
Для локального HTTP задайте `SESSION_COOKIE_SECURE=false`;
иначе сессионная cookie предназначена для HTTPS.
Также заполните обязательные параметры хранилища; пример значений и их смысл —
в [конфигурации README](../README.md#конфигурация).

Запуск приложения и PostgreSQL с обновлением Go-кода:

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up --build --watch
```

Проверка запуска из другого терминала.

```powershell
curl.exe -i http://127.0.0.1:8080/health
docker compose --env-file .env -f docker/docker-compose.dev.yml ps
```

Ожидаются `200 OK` от `/health` и статус `healthy` у PostgreSQL.
При уровне `INFO` или `DEBUG` приложение также пишет `PostgreSQL connected`
и `HTTP server listening` с адресом контейнера в поле `addr`.
Проверка `/health` не подтверждает наличие прикладных таблиц.
Перед запросами регистрации и входа отдельно примените миграции:

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec app go run ./cmd/migrate up
```

Миграции не выполняются автоматически при запуске приложения.
Сохраните изменение в Go-файле: приложение должно пересобраться и перезапуститься.
Изменения `.env` применяются повторным `up --build --watch` после остановки.
При пересоздании приложения счётчики ограничителя запросов обнуляются;
сессии сохраняются в PostgreSQL.

## Что настроено

- `app.build` собирает образ из `Dockerfile.dev`; `.env` в образ не копируется.
- `env_file` передаёт `.env` контейнеру; `environment` переопределяет
  `HTTP_ADDR` на `:8080`, чтобы сервер принимал подключения извне контейнера.
- PostgreSQL также читает `.env` через `env_file`. Compose публикует порт хоста
  `5432`, если `POSTGRES_PORT` не задан или пуст. Для другого порта передайте
  корневой `.env` через `--env-file .env`. При запуске из GoLand укажите его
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

SQL-проверка (замените `chat`, если меняли пользователя или имя базы):

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec postgres psql -h 127.0.0.1 -U chat -d chat -W
```

Введите пароль из `.env`, затем `SELECT current_database(), current_user;`.
Выход — `\q`. Healthcheck проверяет готовность базы, но не пароль.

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
Не обновляйте major-версию PostgreSQL поверх старого volume без миграции.

Проверка сохранности: создайте обычную тестовую таблицу со строкой через `psql`,
выполните `down`, запустите Compose снова и убедитесь, что строка сохранилась.
После проверки удалите тестовую таблицу.

## Тестирование

Подготовка отдельной базы и команды тестирования описаны в
[`docs/TESTING.md`](../docs/TESTING.md).

## Swagger UI

```powershell
docker compose -f docker/docker-compose.swagger.yml up
```

Адрес: <http://localhost:8081/#/>. Остановка — `Ctrl+C`.

## Production

Для локального запуска заполните в корневом `.env` параметры `POSTGRES_DB`,
`POSTGRES_USER`, `POSTGRES_PASSWORD` и `MAX_PHOTO_SIZE`. Выполните из корня
репозитория:

```powershell
docker compose -f docker/docker-compose.yml up --build -d
docker compose -f docker/docker-compose.yml ps -a
curl.exe -fsS http://127.0.0.1:8080/health
```

Compose собирает образ `chat:local` с сервером и миграциями. После проверки
готовности PostgreSQL сервис `migrate` запускает `migrate up` из того же
образа. Сервер стартует после успешного завершения миграций. Ожидается,
что `migrate` завершится с кодом 0, а `/health` вернёт HTTP 200.

Сервер доступен на `127.0.0.1:8080`. Если работает development Compose,
сначала освободите этот порт. Для локального HTTP у сессионной cookie
отключён флаг `Secure`. PostgreSQL доступен контейнерам по `postgres:5432`.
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

Выполняйте команды из корня проекта в PowerShell 7.4 или новее.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$source = @('-p', 'chat', '-f', 'docker/docker-compose.yml')
$backupDir = Join-Path $env:USERPROFILE "chat-backups/$(Get-Date -Format 'yyyyMMdd-HHmmss')"
New-Item -ItemType Directory -Path $backupDir | Out-Null
$keepAppStopped = $false
```

Для пробного восстановления перед бэкапом отправьте свежее контрольное
сообщение, запишите ID переписки и загрузите аватар. Сохраните хеш аватара,
который отдаёт API. При обычном бэкапе этот блок можно пропустить.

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

Остановите сервер на время копирования. PostgreSQL продолжает работать.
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

Считайте резервную копию готовой, когда обе команды создания файлов
завершились успешно. Храните дамп и архив аватаров вместе.

### Пробное восстановление

Продолжайте в той же сессии PowerShell с тем же `.env`. Отдельное имя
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

После запуска войдите тем же пользователем. Подставьте ID переписки и текст
контрольного сообщения. Проверьте, что сообщение вернулось из истории,
а хеш скачанного аватара совпал.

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

После проверки удалите контейнеры и тома пробного проекта. Используйте
тот же массив `$restore` с именем `chat-restore-...`.

```powershell
docker compose @restore down --volumes
Remove-Item -LiteralPath $override.FullName
```

### Обновление приложения

Этот порядок рассчитан на обновление Chat с той же major-версией PostgreSQL.

1. Создайте [резервную копию](#резервное-копирование) на текущей версии.
   Перед блоком с `stop app` задайте `$keepAppStopped = $true`. После успешного
   бэкапа сервер останется остановлен до завершения обновления.
2. В той же сессии PowerShell обновите код до нужной версии. Если нужные
   изменения уже опубликованы в текущей ветке, выполните `git pull --ff-only`.
3. Соберите новый образ и запустите Compose. Сервис `migrate` применит новые
   миграции из образа, после чего запустится `app`. База и аватары останутся
   в прежних томах.

```powershell
docker compose @source up --build -d
docker compose @source ps -a
docker compose @source logs --tail 30 migrate app
curl.exe -fsS --retry 10 --retry-connrefused --retry-delay 1 --max-time 5 http://127.0.0.1:8080/health
```

Ожидается, что `migrate` завершится с кодом 0, а `/health` вернёт HTTP 200.
Затем войдите под существующим пользователем и проверьте историю переписки.
Если миграция завершилась с ошибкой, оставьте сервер остановленным
и проверьте причину через `docker compose @source logs migrate`.
Для возврата к предыдущей версии после изменения схемы восстановите копию
в чистом окружении с прежней версией приложения.

## Сбор логов через Vector

Vector запускается отдельно от Chat и читает логи контейнера через Docker API.
В [конфигурации](vector/vector.yaml) три звена.

1. `sources.chat` читает логи сервиса `app` из Compose-проекта `chat`.
2. `transforms.parse_chat` разбирает JSON из строки лога. У обычной текстовой
   строки сохраняется поле `message`.
3. `sinks.console` выводит результат в stdout Vector, а `sinks.elasticsearch`
   отправляет те же записи в Elasticsearch.

Доступ к Docker-сокету используем для локального сбора. Суффикс `:ro`
относится к монтированию сокета. Права на вызовы Docker API он не ограничивает.

Убедитесь, что [Chat запущен](#production), затем из корня репозитория
выполните:

```powershell
docker compose -f docker/docker-compose.logs.yml run --rm --no-deps vector test /etc/vector/vector.yaml
docker compose -f docker/docker-compose.logs.yml up -d --wait
docker compose -f docker/docker-compose.logs.yml logs -f --no-log-prefix vector
```

Дождитесь `Started watching for container logs` и в другом терминале
вызовите `curl.exe -fsS http://127.0.0.1:8080/health`.
В выводе Vector появится JSON-запись с `msg: "request"`, `route: "/health"`
и `request_id`. При успешной отправке сообщения в записи запроса
появится `conversation_message_id`. Если воркер обработает упоминание,
по тому же ID можно найти и его запись.

Для остановки сборщика нажмите `Ctrl+C` в окне просмотра логов и выполните:

```powershell
docker compose -f docker/docker-compose.logs.yml down
```

### Поиск логов в Elasticsearch

Elasticsearch хранит записи в `logs-chat-local`. Это поток данных
(*data stream*) с одним именем для поиска по индексам логов. Vector
сохраняет время записи от Docker, а при отправке передаёт его как
`@timestamp`. Elasticsearch создаёт поток при первой записи по
[встроенному шаблону `logs-*-*`](https://www.elastic.co/docs/solutions/observability/logs/logs-index-template-defaults).

В локальном проекте сборки логов Elasticsearch работает без аутентификации.
Порт 9200 доступен внутри сети Compose. Из PowerShell отправьте новый
запрос к Chat и через контейнер Elasticsearch найдите запись по ID запроса.

```powershell
$response = Invoke-WebRequest http://127.0.0.1:8080/health
$requestId = $response.Headers['X-Request-ID'][0]
docker compose -f docker/docker-compose.logs.yml exec -T elasticsearch curl -fsS --get --data-urlencode "q=request_id:$requestId" 'http://127.0.0.1:9200/logs-chat-local/_search?pretty'
```

Если результат пуст, повторите поиск через несколько секунд. В
`hits.hits[]._source` ожидаются `request_id`, `route: "/health"` и
`@timestamp`. Для группового сообщения с упоминанием замените запрос
по ID запроса на `q=conversation_message_id:42` с ID своего сообщения.
Так находятся и HTTP-запись, и запись фонового обработчика.

Данные Elasticsearch хранятся в томе `elasticsearch_data` и сохраняются
после `down`. Если Docker сообщает об ошибке `vm.max_map_count`, см.
[настройку памяти Elasticsearch для Docker Desktop](https://www.elastic.co/docs/deploy-manage/deploy/self-managed/vm-max-map-count).
