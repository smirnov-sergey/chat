# Chat

Chat — веб-мессенджер для самостоятельного развёртывания. Пользователи могут
общаться в реальном времени, вести личные и групповые переписки и возвращаться
к сохранённой истории.

[Быстрый запуск](#быстрый-запуск) · [Разработка](#разработка) · [API](#api) ·
[Тестирование](#тестирование) · [Документация](#документация)

## Возможности

Диалоги, группы, приглашения, «Избранное», профиль и уведомления. Текст и
файлы JPEG, PNG и PDF с необязательной подписью доставляются в реальном времени.
Доступны просмотр изображений, скачивание файлов, поиск, редактирование текста
и подписей, удаление и подтверждения прочтения. HTTP API поддерживает также DOCX.
[Текущее состояние и дальнейшие задачи](docs/ROADMAP.md)

## Быстрый запуск

Нужны Docker Desktop с Linux containers и Docker Compose. Команды
выполняются в PowerShell из корня репозитория.

Перед первым запуском создайте конфигурацию из шаблона:

```powershell
if (-not (Test-Path -LiteralPath .env)) { Copy-Item .env-example .env }
```

[Шаблон](.env-example) содержит параметры локального стенда. Установите
собственный `POSTGRES_PASSWORD` до первой инициализации PostgreSQL.

### Production

```powershell
docker compose --env-file .env -f docker/docker-compose.yml up --build -d
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 http://127.0.0.1:8080/api/health
```

После ответа `{"status":"ok"}` откройте <http://127.0.0.1:8080/> и
зарегистрируйтесь. Compose применяет миграции и запускает веб-интерфейс
вместе с API на одном адресе.

Production-стенд публикует HTTP на loopback. PostgreSQL работает внутри
сети Compose. Пользовательские данные и файлы сохраняются в отдельных
томах `postgres_data` и `storage`.

[Смена порта и остановка](docker/README.md#production) ·
[Обновление](docker/README.md#обновление-приложения) ·
[Резервное копирование](docker/README.md#резервное-копирование) ·
[Восстановление](docker/README.md#пробное-восстановление)

## Разработка

### Backend для локальной разработки

Запуск сервера на хосте требует версии из [go.mod](go.mod) или новее.
Используйте параметры локального стенда из `.env-example`:
`POSTGRES_HOST=127.0.0.1`, `POSTGRES_PORT=5432`, `POSTGRES_SSLMODE=disable`,
`STORAGE_DIR=storage`, `SESSION_COOKIE_SECURE=false`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up -d --wait postgres
go run ./cmd/migrate up
go run ./cmd/chat
```

Проверка из отдельного терминала:

```powershell
curl.exe -fsS http://127.0.0.1:8080/health
```

Альтернативный сценарий — [backend в контейнере с Compose Watch](docker/README.md#development).

### Frontend

Для разработки интерфейса нужна версия Node.js из
[frontend/.node-version](frontend/.node-version). После запуска backend
и применения миграций откройте отдельный терминал.

```powershell
npm.cmd --prefix frontend ci
npm.cmd --prefix frontend run dev
```

Адрес интерфейса указан в выводе Vite. Запросы к `/api` проксируются на
backend. При нестандартном порте задайте `CHAT_DEV_HTTP_PORT` перед запуском
Vite. [Устройство интерфейса](docs/FRONTEND_DESIGN.md)

#### Собранный frontend вместе с backend

Нужны установленные npm-зависимости, запущенная PostgreSQL, применённые
миграции и свободный HTTP-порт.

```powershell
npm.cmd --prefix frontend run build
$env:FRONTEND_DIR = 'frontend/dist'
go run ./cmd/chat
```

## Конфигурация

Переменные окружения имеют приоритет над `.env`. Файл читается из рабочей
директории. Полный список параметров — в [.env-example](.env-example).

| Параметр | Назначение |
| --- | --- |
| `HTTP_ADDR` | HTTP-адрес. По умолчанию `127.0.0.1:8080`. |
| `LOG_LEVEL` | Минимальный уровень логов. Допустимы `DEBUG`, `INFO`, `WARN`, `ERROR`. По умолчанию `INFO`. |
| `SESSION_COOKIE_SECURE` | По умолчанию `true`. Для локального HTTP используется `false`. |
| `POSTGRES_*` | Параметры подключения к PostgreSQL. |
| `STORAGE_DIR` | Обязательный корень файлового хранилища. Фото находятся в `users/photos/`, файлы переписок — в `conversations/files/`. |
| `MAX_PHOTO_SIZE` | Обязательный предел размера фотографии профиля в байтах. |
| `MAX_FILE_SIZE` | Предел размера файла сообщения в байтах. По умолчанию `10485760` (10 МиБ). |
| `FRONTEND_DIR` | Путь к собранному интерфейсу. По умолчанию пуст. |

[Конфигурация Compose](docker/README.md#что-настроено) ·
[Настройки PostgreSQL](docker/README.md#база-данных)

При обновлении со старой структуры хранилища сначала перенесите фотографии
по [инструкции](docker/README.md#переход-на-новую-структуру-хранилища).

## Логи

По заголовку `X-Request-ID` можно найти запись запроса в JSON-логах. Пример
для production Compose с идентификатором из ответа.

```powershell
docker compose --env-file .env -f docker/docker-compose.yml logs --no-color --no-log-prefix app |
    Select-String -SimpleMatch '<X-Request-ID из ответа>'
```

[Диагностика запуска](docker/README.md#диагностика-запуска) ·
[Сбор логов через Vector](docker/README.md#сбор-логов-через-vector)

## API

HTTP-контракт описан в [OpenAPI](docs/openapi.yaml), включая маршруты,
схемы запросов и ответов, ошибки и события SSE.
[Запуск и ограничения Swagger UI](docker/README.md#swagger-ui).

## Тестирование

Полный локальный прогон из корня репозитория:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-all.ps1
```

Скрипт проверяет backend, frontend и браузерные сценарии в изолированных
Compose-окружениях. Также доступна конфигурация GoLand **All tests**.
[Требования, состав прогона и отдельные команды](docs/TESTING.md).

## Документация

- Эксплуатация — [Docker](docker/README.md), [миграции](migrations/README.md).
- Разработка — [архитектура](docs/ARCHITECTURE.md), [доменная модель](docs/DOMAIN_MODEL.md), [frontend](docs/FRONTEND_DESIGN.md), [правила](docs/CONTRIBUTING.md), [тестирование](docs/TESTING.md).
- Продукт — [Roadmap](docs/ROADMAP.md), [Future Design](docs/FEATURE_DESIGN.md), [Vision](docs/vision.md).

## Copyright

Copyright © 2026 Sergey Smirnov. All rights reserved.

Chat распространяется без публичной лицензии.
Использование, изменение и распространение требуют отдельного письменного разрешения правообладателя.
