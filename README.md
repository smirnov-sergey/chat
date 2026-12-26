# Chat

Chat — веб-мессенджер для самостоятельного развёртывания. В нём доступны
личные диалоги, небольшие группы и «Избранное». Сообщения доставляются
в реальном времени, поддерживаются подтверждения прочтения, поиск,
редактирование, удаление и уведомления об упоминаниях.

[Быстрый запуск](#быстрый-запуск) · [API](#api) · [Тестирование](#тестирование) · [Документация](#документация)

## Быстрый запуск

Для локального запуска готового приложения нужен Docker Compose. Команды
выполняются в PowerShell из корня репозитория.

```powershell
if (-not (Test-Path -LiteralPath .env)) { Copy-Item .env-example .env }
```

В корневом `.env` обязательны `POSTGRES_DB`, `POSTGRES_USER`,
`POSTGRES_PASSWORD` и `MAX_PHOTO_SIZE` в байтах (например, `5242880` для 5 МиБ).

### Production

```powershell
docker compose --env-file .env -f docker/docker-compose.yml up --build -d
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/api/health
```

Compose применяет миграции и запускает веб-интерфейс вместе с API.
После ответа `{"status":"ok"}` Chat доступен по адресу <http://127.0.0.1:8080/>.
[Смена порта, остановка и обновление](docker/README.md#production)

### Backend для локальной разработки

Запуск сервера на хосте требует версии из [go.mod](go.mod) или новее.
В дополнение к общим параметрам в `.env` нужны следующие значения.

```dotenv
POSTGRES_HOST=127.0.0.1
POSTGRES_PORT=5432
POSTGRES_SSLMODE=disable
STORAGE_DIR=storage
SESSION_COOKIE_SECURE=false
```

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up -d --wait postgres
go run ./cmd/migrate up
go run ./cmd/chat
```

Проверка сервера выполняется из отдельного терминала. Запрос
`curl.exe -fsS http://127.0.0.1:8080/health` возвращает `{"status":"ok"}`.
[Запуск backend в контейнере с Compose Watch](docker/README.md#development)

### Frontend

Для разработки интерфейса нужна версия Node.js из
[frontend/.node-version](frontend/.node-version). Vite запускается из отдельного
терминала после запуска backend и применения миграций.

```powershell
npm.cmd --prefix frontend ci
npm.cmd --prefix frontend run dev
```

Адрес интерфейса указан в выводе Vite. При нестандартном порте backend в том же
терминале перед запуском Vite задаётся `CHAT_DEV_HTTP_PORT`.
[Устройство интерфейса](docs/FRONTEND_DESIGN.md)

#### Собранный фронтенд вместе с Go

Для локальной раздачи собранного интерфейса нужны установленные npm-зависимости,
запущенная PostgreSQL, применённые миграции и свободный HTTP-порт.

```powershell
npm.cmd --prefix frontend run build
$env:FRONTEND_DIR = 'frontend/dist'
go run ./cmd/chat
```

## Конфигурация

Переменные окружения имеют приоритет над `.env`. Файл читается из рабочей
директории. Имена параметров собраны в [.env-example](.env-example).

| Параметр | Назначение |
| --- | --- |
| `HTTP_ADDR` | HTTP-адрес. По умолчанию `127.0.0.1:8080`. |
| `LOG_LEVEL` | Минимальный уровень логов. Допустимы `DEBUG`, `INFO`, `WARN`, `ERROR`. По умолчанию `INFO`. |
| `SESSION_COOKIE_SECURE` | По умолчанию `true`. Для локального HTTP используется `false`. |
| `STORAGE_DIR`, `MAX_PHOTO_SIZE` | Обязательные параметры для сервера и миграций. Корень файлового хранилища и предел размера фото профиля в байтах. Фото хранятся в `users/photos/`. |
| `MAX_FILE_SIZE` | Предел размера одного вложения в байтах. По умолчанию `10485760` (10 МиБ). Путь хранения файлов переписок — `conversations/files/` внутри `STORAGE_DIR`. |
| `FRONTEND_DIR` | Путь к собранному интерфейсу. По умолчанию пуст. |

[Конфигурация Compose](docker/README.md#что-настроено) · [Настройки PostgreSQL](docker/README.md#база-данных)

При обновлении со старой структуры хранилища сначала перенесите фотографии
по [инструкции](docker/README.md#переход-на-новую-структуру-хранилища).

## Логи

По заголовку `X-Request-ID` можно найти запись запроса в JSON-логах. Пример
для production Compose с идентификатором из ответа.

```powershell
docker compose --env-file .env -f docker/docker-compose.yml logs --no-color --no-log-prefix app |
    Select-String -SimpleMatch '<X-Request-ID из ответа>'
```

[Диагностика запуска](docker/README.md#диагностика-запуска) · [Сбор логов через Vector](docker/README.md#сбор-логов-через-vector)

## API

[OpenAPI](docs/openapi.yaml) · [Запуск и ограничения Swagger UI](docker/README.md#swagger-ui)

## Тестирование

[Тестовое окружение и команды проверок](docs/TESTING.md)

## Документация

- **Эксплуатация.** [Docker, обновление и восстановление](docker/README.md) · [Миграции](migrations/README.md)
- **Разработка.** [Архитектура](docs/ARCHITECTURE.md) · [Доменная модель](docs/DOMAIN_MODEL.md) · [Веб-интерфейс](docs/FRONTEND_DESIGN.md) · [Правила разработки](docs/CONTRIBUTING.md)
- **Проект.** [Roadmap](docs/ROADMAP.md) · [Дальнейшие возможности](docs/FEATURE_DESIGN.md) · [Видение проекта](docs/vision.md)

## Copyright

Copyright © 2026 Sergey Smirnov. All rights reserved.

Chat распространяется без публичной лицензии.
Использование, изменение и распространение требуют отдельного письменного разрешения правообладателя.
