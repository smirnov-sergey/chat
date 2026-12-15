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
