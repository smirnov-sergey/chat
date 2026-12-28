# Docker

PowerShell из корня репозитория, для backup и restore — 7.4+.
[Подготовка `.env` и быстрый запуск](../README.md#быстрый-запуск).

| Профиль | Compose-файл | Назначение |
| --- | --- | --- |
| Production (`chat`) | [`docker-compose.yml`](docker-compose.yml) | Готовое приложение с web-интерфейсом и автоматическими миграциями. |
| Development (`chat-dev`) | [`docker-compose.dev.yml`](docker-compose.dev.yml) | Backend, PostgreSQL и Compose Watch. |
| Тесты | [`docker-compose.test.yml`](docker-compose.test.yml) | Дополнение к development и production для изоляции тестовых портов. |
| Swagger UI (`chat-swagger`) | [`docker-compose.swagger.yml`](docker-compose.swagger.yml) | Просмотр OpenAPI. |
| Логи (`chat-logs`) | [`docker-compose.logs.yml`](docker-compose.logs.yml) | Vector, Elasticsearch и Kibana. |

[Production](#production) · [Development](#development) ·
[Резервное копирование](#резервное-копирование) ·
[Восстановление](#пробное-восстановление) · [Обновление](#обновление-приложения) ·
[Диагностика](#диагностика-запуска)

## Production

Порт 8080 используется по умолчанию. При одновременной работе с development
можно задать другой порт через `CHAT_PROD_HTTP_PORT` в `.env` или перед
запуском в терминале, например `$env:CHAT_PROD_HTTP_PORT = '8084'`.

```powershell
$prod = @('--env-file', '.env', '-f', 'docker/docker-compose.yml')
docker compose @prod up --build -d
docker compose @prod ps -a
$prodUrl = "http://$(docker compose @prod port app 8080)"
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$prodUrl/api/health"
```

Ожидаются `healthy` у PostgreSQL, `Exited (0)` у `migrate`, `Up` у `app`
и `{"status":"ok"}` от API. Интерфейс доступен по `$prodUrl`. Compose собирает
`chat:local` с backend, миграциями и frontend. Веб-интерфейс и API работают
на одном origin, для локального HTTP у cookie отключён `Secure`.

Остановка стенда с сохранением томов.

```powershell
docker compose @prod down
```

## Development

Для Compose Watch нужны Docker Desktop с Linux containers, BuildKit и
Compose 2.23+. При подготовке `.env` для локального стенда используются
`POSTGRES_SSLMODE=disable` и `SESSION_COOKIE_SECURE=false`.

По умолчанию API публикуется на порту 8080. Другой порт можно задать в
`.env` или в терминале запуска, например `$env:CHAT_DEV_HTTP_PORT = '8083'`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up --build --watch
```

Compose Watch пересобирает приложение при изменениях кода. Изменения `.env`
применяются после повторного запуска. В отдельном терминале проверьте API
и примените миграции.

```powershell
$dev = @('--env-file', '.env', '-f', 'docker/docker-compose.dev.yml')
docker compose @dev ps
$devUrl = "http://$(docker compose @dev port app 8080)"
curl.exe -fsS "$devUrl/health"
docker compose @dev exec -T app go run ./cmd/migrate up
```

От PostgreSQL ожидается `healthy`. Ответ `{"status":"ok"}` подтверждает
готовность HTTP. Для регистрации и входа нужны применённые миграции.
При нестандартном порте API `CHAT_DEV_HTTP_PORT` также задаётся в терминале
[Vite](../README.md#frontend).

## Что настроено

| Настройка | Значение в Compose |
| --- | --- |
| HTTP | `:8080` в контейнере, публикация на loopback. |
| PostgreSQL | `postgres:5432`, том `postgres_data`. |
| Файлы | `/app/storage`, том `storage`; каталог `storage/` на хосте используется вне контейнера. |
| Production | `chat:local`, пользователь `10001:10001`, frontend в `/app/frontend`. |
| Остановка | `stop_grace_period` 15 секунд. |

[Общие параметры](../README.md#конфигурация).

## База данных

Только development публикует PostgreSQL на `127.0.0.1:5432` по умолчанию.
Порт хоста задаётся через `POSTGRES_PORT`. Приложение в контейнере
подключается к `postgres:5432`. `POSTGRES_USER` получает права superuser
при инициализации PostgreSQL в обоих стендах.

Для диагностики через `psql` значения `-U`, `-d` и пароль берутся из `.env`.
В примере пользователь и база называются `chat`. Для production используйте
`docker-compose.yml`. Запросы к рабочим данным выполняйте в режиме чтения.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec postgres psql -h 127.0.0.1 -U chat -d chat -W
```

```sql
BEGIN READ ONLY;
-- диагностические SELECT
ROLLBACK;
```

## Остановка и данные

Режим Watch завершается через `Ctrl+C`. Контейнеры можно удалить с
сохранением томов.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml down
```

Тома `postgres_data` и `storage` хранят базу и файлы между запусками,
отдельно для production и development. **`down --volumes` удаляет оба тома
вместе с данными выбранного проекта.** Перед сбросом сохраните проверенную
резервную копию. Параметры базы, пользователя и пароля применяются при
первом создании пустого тома. Смена основной версии PostgreSQL требует
миграции данных.

## Переход на новую структуру хранилища

При обновлении с версии, где фотографии находились непосредственно в
`STORAGE_DIR`, остановите приложение и сохраните резервную копию данных.
Имена файлов и ссылки в PostgreSQL сохраняются.

Для запуска на хосте со старым стандартным путём `storage/files` выполните
следующие команды перед первым запуском новой версии.

```powershell
if (Test-Path -LiteralPath storage/users/photos) { throw 'Каталог фотографий уже существует' }
New-Item -ItemType Directory -Force -Path storage/users | Out-Null
Move-Item -LiteralPath storage/files -Destination storage/users/photos
```

Затем укажите `STORAGE_DIR=storage` в `.env`. При нестандартном пути перенесите
старый каталог фотографий в `users/photos` внутри выбранного корня.

В Compose имя тома `storage` сохраняется, меняется только его точка
монтирования на `/app/storage`. Для существующего тома production выполните
следующие команды. Для development используйте `docker/docker-compose.dev.yml`.

```powershell
$compose = @('--env-file', '.env', '-f', 'docker/docker-compose.yml')
docker compose @compose stop app
docker compose @compose build app
docker compose @compose run --rm --no-deps -T --entrypoint sh app -ec 'cd /app/storage; mkdir -p users/photos; for file in *; do [ -f "$file" ] || continue; [ ! -e "users/photos/$file" ] || exit 1; done; for file in *; do [ -f "$file" ] || continue; mv -- "$file" users/photos/; done'
```

Перед переносом команда проверяет конфликты имён для всех файлов.
После успешного переноса запустите приложение обычным способом. Для старого
архива фотографий также требуется перенос после распаковки в корень тома.

## Тестирование

Отдельная база и команды проверок описаны в [TESTING.md](../docs/TESTING.md).

## Swagger UI

```powershell
docker compose -f docker/docker-compose.swagger.yml up
```

Спецификация доступна по адресу <http://localhost:8081/#/>. Остановка —
`Ctrl+C`, удаление контейнера —
`docker compose -f docker/docker-compose.swagger.yml down`. Swagger UI и API работают на разных origin. CORS для API
не настроен, поэтому **Try it out** может завершиться ошибкой браузера.
Для запросов подходят интерфейс Chat и `curl.exe`.

## Резервное копирование

Копия PostgreSQL (`chat.dump`) и всего тома (`storage.tar.gz`) хранится
в защищённом каталоге вне Docker-томов.

### Подготовка

Выполните команды на работающем production-стенде. В `$source` указывается
имя исходного Compose-проекта, стандартное — `chat`.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$source = @('--env-file', '.env', '-p', 'chat', '-f', 'docker/docker-compose.yml')
$appContainer = docker compose @source ps -q app
if (-not $appContainer) { throw 'Приложение исходного проекта не запущено' }
$sourceUrl = "http://$(docker compose @source port app 8080)"
$appImage = docker inspect --format '{{.Image}}' $appContainer
$storageVolume = docker inspect --format '{{range .Mounts}}{{if eq .Destination "/app/storage"}}{{.Name}}{{end}}{{end}}' $appContainer
if (-not $storageVolume) { throw 'Том файлового хранилища исходного проекта не найден' }
$backupDir = Join-Path $env:USERPROFILE "chat-backups/$(Get-Date -Format 'yyyyMMdd-HHmmss')"
New-Item -ItemType Directory -Path $backupDir | Out-Null
$keepAppStopped = $false
```

### Контрольные данные для пробного восстановления

Этот блок нужен для полной сквозной проверки после восстановления. Для
обычного резервного копирования переходите к [созданию копии](#создание-копии).

Нужны пользователь с аватаром, доступная ему переписка и локальный JPEG или PNG.
Команды отправляют контрольное сообщение, сохраняют метаданные и хеши файлов.

```powershell
$credential = Get-Credential -Message 'Пользователь Chat с контрольным сообщением и аватаром'
$login = @{
    username = $credential.UserName
    password = $credential.GetNetworkCredential().Password
} | ConvertTo-Json
$profile = Invoke-RestMethod "$sourceUrl/api/auth/login" -Method Post `
    -ContentType 'application/json' -Body $login -SessionVariable sourceSession
$photoPath = "/api/users/$($profile.id)/photo"
$samplePhoto = Join-Path $backupDir 'avatar-original.bin'
Invoke-WebRequest "$sourceUrl$photoPath" -WebSession $sourceSession -OutFile $samplePhoto
$photoHash = (Get-FileHash $samplePhoto -Algorithm SHA256).Hash

$conversationID = [long](Read-Host 'ID контрольной переписки')
$image = Get-Item -LiteralPath (Read-Host 'Путь к JPEG или PNG')
$expectedText = 'Контрольное сообщение с изображением'
$message = Invoke-RestMethod "$sourceUrl/api/conversations/$conversationID/messages" `
    -Method Post -WebSession $sourceSession -Form @{
        client_message_id = [guid]::NewGuid().ToString()
        text = $expectedText
        file = $image
    }
if (-not $message.file -or $message.id -le 0 -or $message.file.id -le 0) {
    throw 'В ответе отсутствует контрольное сообщение с файлом'
}
$filePath = "/api/conversations/$conversationID/messages/$($message.id)/files/$($message.file.id)"
$sampleFile = Join-Path $backupDir 'message-file-original.bin'
Invoke-WebRequest "$sourceUrl$filePath" -WebSession $sourceSession -OutFile $sampleFile
$fileHash = (Get-FileHash $sampleFile -Algorithm SHA256).Hash
if ($fileHash -ne (Get-FileHash -LiteralPath $image.FullName -Algorithm SHA256).Hash) {
    throw 'Содержимое контрольного файла отличается от исходного изображения'
}
$fileMetadata = $message.file | ConvertTo-Json -Depth 5 -Compress
```

### Создание копии

На время копирования `app` останавливается, PostgreSQL продолжает работать.
В это время не изменяйте данные напрямую в БД или томе. Метаданные файлов
входят в дамп, аватары и оригиналы файлов сообщений — в архив storage.

```powershell
docker compose @source stop app
$backupComplete = $false
try {
    docker compose @source run --rm --no-deps -T --entrypoint sh `
        --volume "${backupDir}:/backup" postgres -ec `
        'PGPASSWORD="$POSTGRES_PASSWORD" pg_dump -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc -f /backup/chat.dump'

    docker run --rm --user 0:0 `
        --volume "${backupDir}:/backup" `
        --mount "type=volume,source=$storageVolume,target=/storage,readonly" `
        $appImage tar -czf /backup/storage.tar.gz -C /storage .
    docker compose @source run --rm --no-deps -T --entrypoint pg_restore `
        --volume "${backupDir}:/backup:ro" postgres --list /backup/chat.dump | Out-Null
    docker run --rm --user 0:0 --volume "${backupDir}:/backup:ro" `
        $appImage tar -tzf /backup/storage.tar.gz | Out-Null

    @{
        image_id = $appImage
        database_sha256 = (Get-FileHash (Join-Path $backupDir 'chat.dump') -Algorithm SHA256).Hash
        storage_sha256 = (Get-FileHash (Join-Path $backupDir 'storage.tar.gz') -Algorithm SHA256).Hash
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $backupDir 'backup-info.json') -Encoding utf8
    $backupComplete = $true
} finally {
    if (-not $keepAppStopped -or -not $backupComplete) {
        docker compose @source start app
    }
}
```

Сценарий проверяет читаемость дампа и архива, сохраняет их SHA-256 и ID образа
в `backup-info.json`. Храните эти три файла вместе. Полноценная проверка
согласованности данных выполняется восстановлением в отдельном проекте.

## Пробное восстановление

Восстанавливайте данные в новый Compose-проект с пустыми томами и прежней
версией приложения. Используйте конфигурацию PostgreSQL исходного стенда.
В примере порт 8082 должен быть свободен.

### Проверка копии

В той же сессии доступен `$backupDir`. При восстановлении позднее задайте
путь к сохранённому каталогу, включите обработку ошибок и загрузите метаданные.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
# $backupDir = (Resolve-Path '<каталог резервной копии>').Path
$backupInfo = Get-Content -Raw (Join-Path $backupDir 'backup-info.json') | ConvertFrom-Json
$appImage = $backupInfo.image_id
if ((Get-FileHash (Join-Path $backupDir 'chat.dump') -Algorithm SHA256).Hash -ne $backupInfo.database_sha256 -or
    (Get-FileHash (Join-Path $backupDir 'storage.tar.gz') -Algorithm SHA256).Hash -ne $backupInfo.storage_sha256) {
    throw 'Контрольные суммы резервной копии не совпадают'
}
```

Для старой копии без `backup-info.json` пропустите сверку хешей и укажите
`$appImage` по исходному образу. Проверка данных выполняется восстановлением.

Для восстановления после обновления сохраните прежний образ. В отдельном
окружении его можно перенести через `docker image save` / `docker image load`
и назначить тег `chat:local` по сохранённому `image_id`.

### Развёртывание восстановленной копии

```powershell
if ((docker image inspect --format '{{.Id}}' chat:local) -ne $appImage) {
    throw 'Образ chat:local отличается от образа исходного приложения'
}
$restoreProject = "chat-restore-$([guid]::NewGuid().ToString('N').Substring(0, 8))"
$restore = @('--env-file', '.env', '-p', $restoreProject, '-f', 'docker/docker-compose.yml')

docker compose @restore up -d --wait postgres
docker compose @restore run --rm --no-deps -T --entrypoint sh `
    --volume "${backupDir}:/backup:ro" postgres -ec `
    'PGPASSWORD="$POSTGRES_PASSWORD" pg_restore -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" --single-transaction /backup/chat.dump'

docker compose @restore run --rm --no-deps -T --user 0:0 `
    --volume "${backupDir}:/backup:ro" app tar -xzf /backup/storage.tar.gz `
    --numeric-owner --same-permissions -C /app/storage

$sourcePortSetting = $env:CHAT_PROD_HTTP_PORT
try {
    $env:CHAT_PROD_HTTP_PORT = '8082'
    docker compose @restore up -d --no-build
    docker compose @restore ps -a
    $restoreUrl = "http://$(docker compose @restore port app 8080)"
    curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$restoreUrl/api/health"
} finally {
    $env:CHAT_PROD_HTTP_PORT = $sourcePortSetting
}
```

### Проверка данных

После готовности API откройте `$restoreUrl` в браузере, проверьте вход и
существующие переписки. Если [контрольные данные](#контрольные-данные-для-пробного-восстановления)
подготовлены в этой сессии, дополнительно проверьте сообщение, метаданные
изображения и SHA-256 файлов.

```powershell
Invoke-RestMethod "$restoreUrl/api/auth/login" -Method Post -ContentType 'application/json' `
    -Body $login -SessionVariable restoredSession | Out-Null
$afterID = $message.id - 1
$history = Invoke-RestMethod "$restoreUrl/api/conversations/$conversationID/messages?after_id=$afterID" `
    -WebSession $restoredSession
$restoredMessage = $history.messages | Where-Object { $_.id -eq $message.id }
if (-not $restoredMessage -or $restoredMessage.text -cne $expectedText -or
    $restoredMessage.client_message_id -ne $message.client_message_id -or
    $restoredMessage.created_at -ne $message.created_at) {
    throw 'Контрольное сообщение отсутствует или изменилось'
}
if (($restoredMessage.file | ConvertTo-Json -Depth 5 -Compress) -cne $fileMetadata) {
    throw 'Метаданные восстановленного файла сообщения отличаются'
}

$restoredFile = Join-Path $backupDir 'message-file-restored.bin'
Invoke-WebRequest "$restoreUrl$filePath" -WebSession $restoredSession -OutFile $restoredFile
if ((Get-FileHash $restoredFile -Algorithm SHA256).Hash -ne $fileHash) {
    throw 'Хеш восстановленного файла сообщения не совпал'
}

$restoredPhoto = Join-Path $backupDir 'avatar-restored.bin'
Invoke-WebRequest "$restoreUrl$photoPath" -WebSession $restoredSession -OutFile $restoredPhoto
if ((Get-FileHash $restoredPhoto -Algorithm SHA256).Hash -ne $photoHash) {
    throw 'Хеш восстановленного аватара не совпал'
}
```

После проверки пробную копию можно удалить. Перед командой проверьте значение
`$restoreProject`. Данные проекта `chat-restore-...` будут удалены.

```powershell
docker compose @restore down --volumes
```

## Обновление приложения

1. Создать и проверить [резервную копию](#резервное-копирование) на текущей версии.
   Перед `stop app` задать `$keepAppStopped = $true`, чтобы после успешного
   копирования приложение осталось остановленным.
2. Обновить код в той же сессии. Для обновления текущей ветки из удалённого
   репозитория подходит `git pull --ff-only`.
3. Пересобрать образ и запустить Compose с прежними томами и той же основной
   версией PostgreSQL.

```powershell
docker compose @source up --build -d
docker compose @source ps -a
docker compose @source logs --tail 30 migrate app
$sourceUrl = "http://$(docker compose @source port app 8080)"
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$sourceUrl/api/health"
```

После `Exited (0)` у `migrate` и успешного ответа API проверьте вход,
историю и файлы существующего пользователя. Сохраняйте резервную копию и
прежний образ до завершения проверки. При сбое миграции причина доступна
в `docker compose @source logs migrate`. Для отката после изменения схемы
копия восстанавливается в чистом окружении с предыдущей версией Chat.

## Диагностика запуска

### HTTP-порт занят

```powershell
docker ps --format 'table {{.Names}}\t{{.Ports}}'
Get-NetTCPConnection -LocalPort 8080 -State Listen | Select-Object LocalAddress, LocalPort, OwningProcess
```

Другой порт задаётся через `CHAT_PROD_HTTP_PORT` или `CHAT_DEV_HTTP_PORT`.

### Приложение не запустилось после миграций

```powershell
docker compose @prod ps -a
docker compose @prod logs --tail 50 postgres migrate app
```

Проверьте готовность PostgreSQL, код завершения `migrate` и лог `app`.

### Vite открывается, API недоступен

```powershell
$devUrl = "http://$(docker compose @dev port app 8080)"
curl.exe -fsS "$devUrl/health"
```

Если прямой запрос проходит, проверьте `/api/health` на адресе Vite,
сверьте `CHAT_DEV_HTTP_PORT` с портом из `$devUrl` и перезапустите Vite.

## Логи контейнеров

Сервисы production пишут логи в stdout и stderr. Драйвер `local` ротирует
их до пяти файлов по 10 МБ на контейнер. Для просмотра и проверки параметров
используйте `$prod` или `$dev` из разделов запуска.

```powershell
docker compose @prod logs --tail 100 postgres migrate app
docker compose @dev logs -f app
docker inspect --format '{{json .HostConfig.LogConfig}}' (docker compose @prod ps -aq)
```

Файлы логов управляются Docker, резервная копия данных их не включает.
[Поиск HTTP-запроса по X-Request-ID](../README.md#логи).

## Сбор логов через Vector

[Конфигурация Vector](vector/vector.yaml) читает логи `app` из проектов
`chat-dev` и `chat`, разбирает JSON и отправляет записи в stdout и
Elasticsearch. Монтирование Docker-сокета с `:ro` не ограничивает вызовы
Docker API. Стек предназначен для локального использования.

```powershell
docker compose -f docker/docker-compose.logs.yml run --rm --no-deps vector test /etc/vector/vector.yaml
docker compose -f docker/docker-compose.logs.yml up -d --wait
docker compose -f docker/docker-compose.logs.yml logs -f --no-log-prefix vector
```

После начала сбора запрос к `/health` создаёт запись с `request_id`. Для
перечитывания конфигурации используется
`docker compose -f docker/docker-compose.logs.yml restart vector`.

```powershell
docker compose -f docker/docker-compose.logs.yml down
```

### Поиск логов в Elasticsearch

Логи хранятся в потоках `logs-chat-dev` и `logs-chat-prod`. Elasticsearch
доступен внутри сети Compose. Пример ищет запись по ID запроса к production
на порту 8080.

```powershell
$response = Invoke-WebRequest http://127.0.0.1:8080/health
$requestId = $response.Headers['X-Request-ID'][0]
docker compose -f docker/docker-compose.logs.yml exec -T elasticsearch curl -fsS --get --data-urlencode "q=request_id:$requestId" 'http://127.0.0.1:9200/logs-chat-prod/_search?pretty'
```

Запись может появиться с задержкой. Для сопоставления отправки сообщения и
записи фонового обработчика используется `conversation_message_id`. Том
`elasticsearch_data` сохраняется после `down`. Для длительной работы нужен
срок хранения логов. [Настройка `vm.max_map_count`](https://www.elastic.co/docs/deploy-manage/deploy/self-managed/vm-max-map-count)

### Поиск логов в Kibana

Kibana доступна по <http://127.0.0.1:5601> после запуска стека логов.
Для каждого потока `logs-chat-dev` и `logs-chat-prod` в **Stack Management →
Data Views** используется поле времени `@timestamp`. В **Discover**
пример KQL-запроса — `route: "/health"` за **Last 15 minutes**.
[Настройка data view в Kibana](https://www.elastic.co/docs/explore-analyze/find-and-organize/data-views)
