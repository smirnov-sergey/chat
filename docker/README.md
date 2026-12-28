# Docker

Команды выполняются в PowerShell из корня репозитория. Подготовка `.env`,
запуск сервера на хосте и запуск Vite описаны в
[быстром запуске](../README.md#быстрый-запуск).

## Development

Для Compose Watch нужны Docker Desktop с Linux containers, BuildKit и
Compose 2.23+. При подготовке `.env` для локального стенда используются
`POSTGRES_SSLMODE=disable` и `SESSION_COOKIE_SECURE=false`.

По умолчанию API публикуется на порту 8080. Если он занят, в терминале
запуска задаётся другой порт, например `$env:CHAT_DEV_HTTP_PORT = '8083'`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up --build --watch
```

Compose Watch пересобирает приложение при изменениях кода. Изменения `.env`
применяются после остановки и повторного запуска. Из отдельного терминала
можно проверить API и применить миграции.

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
| `HTTP_ADDR` | `:8080` внутри контейнера. Публикация HTTP только на loopback |
| `POSTGRES_HOST`, `POSTGRES_PORT` | `postgres:5432` внутри сети Compose |
| `STORAGE_DIR` | `/app/storage`, том `storage`. Каталог `storage/` на хосте относится к запуску вне контейнера |
| `stop_grace_period` | 15 секунд для остановки приложения |

`.env` передаётся контейнерам при запуске. Общие параметры описаны в
[конфигурации](../README.md#конфигурация).

## База данных

Только development публикует PostgreSQL на `127.0.0.1:5432` по умолчанию.
Порт хоста задаётся через `POSTGRES_PORT`. Приложение в контейнере
подключается к `postgres:5432`. `POSTGRES_USER` получает права superuser
при инициализации PostgreSQL в обоих стендах.

Для подключения через `psql` значения `-U`, `-d` и пароль берутся из `.env`.
В примере пользователь и база называются `chat`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec postgres psql -h 127.0.0.1 -U chat -d chat -W
```

## Остановка и данные

Режим Watch завершается через `Ctrl+C`. Контейнеры можно удалить с
сохранением томов.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml down
```

Тома `postgres_data` и `storage` хранят базу и файлы между запусками.
**`down --volumes` удаляет оба тома вместе с данными.** Параметры базы,
пользователя и пароля применяются при первом создании пустого тома.
Смена основной версии PostgreSQL требует миграции данных.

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
docker compose @compose run --rm --no-deps -T --entrypoint sh app -ec 'cd /app/storage; mkdir -p users/photos; for file in *; do [ -f "$file" ] || continue; [ ! -e "users/photos/$file" ] || exit 1; mv -- "$file" users/photos/; done'
```

После успешного переноса запустите приложение обычным способом. Для старого
архива фотографий также требуется перенос после распаковки в корень тома.

## Тестирование

Отдельная база и команды проверок описаны в [TESTING.md](../docs/TESTING.md).

## Swagger UI

```powershell
docker compose -f docker/docker-compose.swagger.yml up
```

Спецификация доступна по адресу <http://localhost:8081/#/>. Остановка —
`Ctrl+C`. Swagger UI и API работают на разных origin. CORS для API
не настроен, поэтому **Try it out** может завершиться ошибкой браузера.
Для запросов подходят интерфейс Chat и `curl.exe`.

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
`chat:local` с сервером, миграциями и фронтендом. У проектов `chat` и
`chat-dev` отдельные тома. Для локального HTTP у cookie отключён `Secure`.

Драйвер `local` ротирует логи `app`, `migrate` и `postgres`, до пяти
файлов по 10 МБ на контейнер.

```powershell
docker inspect --format '{{json .HostConfig.LogConfig}}' (docker compose @prod ps -aq)
docker compose @prod logs postgres migrate app
```

Остановка стенда с сохранением томов.

```powershell
docker compose @prod down
```

### Резервное копирование

Нужны PowerShell 7.4+ и работающий production-стенд. В `$source` указывается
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

Для пробного восстановления нужны пользователь с аватаром, доступная ему
переписка и локальный JPEG или PNG. Следующий блок отправляет контрольное
сообщение с изображением и сохраняет данные для проверки восстановления.
Эти действия нужны только для пробного восстановления.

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

На время копирования `app` останавливается, PostgreSQL продолжает работать.
`chat.dump` и `storage.tar.gz` сохраняются вместе в `$backupDir`.
Архив содержит весь том `storage`, включая `users/photos` и
`conversations/files`. Метаданные файлов сохраняются в дампе PostgreSQL.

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
    $backupComplete = $true
} finally {
    if (-not $keepAppStopped -or -not $backupComplete) {
        docker compose @source start app
    }
}
```

### Пробное восстановление

Используются та же сессия PowerShell, тот же `.env` и образ `chat:local`
исходного приложения. Отдельный Compose-проект создаёт пустые тома.
В примере используется свободный порт 8082.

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
    docker compose @restore up -d
    docker compose @restore ps -a
    $restoreUrl = "http://$(docker compose @restore port app 8080)"
    curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$restoreUrl/api/health"
} finally {
    $env:CHAT_PROD_HTTP_PORT = $sourcePortSetting
}
```

После запуска восстановленного проекта проверяются контрольное сообщение,
метаданные изображения и SHA-256 обоих файлов. Используются данные из блока
перед резервным копированием. Курсор `after_id` позволяет получить нужное
сообщение независимо от количества более новых записей.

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

Очистка удаляет контейнеры и тома только проекта `chat-restore-...`.

```powershell
docker compose @restore down --volumes
```

### Обновление приложения

1. Создать [резервную копию](#резервное-копирование) на текущей версии.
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

После `Exited (0)` у `migrate` и успешного ответа API проверяются вход
существующего пользователя и история. При сбое миграции причина доступна
в `docker compose @source logs migrate`. Для отката после изменения схемы
копия восстанавливается в чистом окружении с предыдущей версией Chat.

## Диагностика запуска

### HTTP-порт занят

При `port is already allocated` команды показывают опубликованные порты
контейнеров и процесс, слушающий 8080.

```powershell
docker ps --format 'table {{.Names}}\t{{.Ports}}'
Get-NetTCPConnection -LocalPort 8080 -State Listen | Select-Object LocalAddress, LocalPort, OwningProcess
```

Другой порт задаётся через `CHAT_PROD_HTTP_PORT` для [production](#production)
или `CHAT_DEV_HTTP_PORT` для [development](#development).

### Приложение не запустилось после миграций

С массивом `$prod` из раздела [Production](#production) проверяются
состояния контейнеров и логи.

```powershell
docker compose @prod ps -a
docker compose @prod logs --tail 50 postgres migrate app
```

Если PostgreSQL готова и `migrate` завершился с кодом 0, причина сбоя
запуска видна в логе `app`.

### Vite открывается, API недоступен

С массивом `$dev` из раздела [Development](#development) проверяется API
напрямую.

```powershell
$devUrl = "http://$(docker compose @dev port app 8080)"
curl.exe -fsS "$devUrl/health"
```

Если прямой запрос проходит, проверяется `/api/health` на адресе Vite.
При ошибке `CHAT_DEV_HTTP_PORT` в терминале Vite сверяется с портом из
`$devUrl`. Изменение применяется после перезапуска Vite.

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
