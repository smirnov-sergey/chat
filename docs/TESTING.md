# Тестирование

Команды выполняются в PowerShell из корня репозитория.

## Unit- и компонентные тесты

Модульные и HTTP-тесты серверной части расположены рядом с кодом и запускаются
без PostgreSQL. Они проверяют валидацию, бизнес-правила, HTTP-контракты,
защиту запросов и обработку файлов.

```powershell
go test ./...
```

Компонентные тесты frontend запускаются через Vitest после
[установки npm-зависимостей](../README.md#frontend).

```powershell
npm.cmd --prefix frontend test
```

## Подготовка integration-тестов

Если корневого `.env` ещё нет, он создаётся из шаблона.

```powershell
Copy-Item .env-example .env
```

Пример конфигурации для локальной PostgreSQL. Вместо `YOUR_PASSWORD`
используется пароль локальной базы.

```dotenv
POSTGRES_HOST=127.0.0.1
POSTGRES_PORT=5432
POSTGRES_DB=chat
POSTGRES_USER=chat
POSTGRES_PASSWORD=YOUR_PASSWORD
POSTGRES_SSLMODE=disable
POSTGRES_TEST_DB=chat_test
STORAGE_DIR=storage/files
MAX_PHOTO_SIZE=5242880
```

В существующий `.env` с настройками development достаточно добавить
`POSTGRES_TEST_DB`. Имя должно оканчиваться на `_test` и отличаться от
`POSTGRES_DB`. Тесты читают корневой `.env` независимо от рабочей директории.
Переменные окружения имеют приоритет, в том числе пустые значения.
При неверной конфигурации или недоступной базе прогон завершается ошибкой.

Запуск PostgreSQL и однократное создание тестовой базы. В команде `createdb`
имя пользователя и базы берутся из `POSTGRES_USER` и `POSTGRES_TEST_DB`.

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml up -d --wait postgres
```

```powershell
docker compose --env-file .env -f docker/docker-compose.dev.yml exec postgres createdb -U chat chat_test
```

Пользователю PostgreSQL нужно право создавать схемы в тестовой базе.
Integration-тесты используют случайные схемы через `search_path` и удаляют
их после завершения. Сценарии с фото используют временные каталоги.

## Запуск integration-тестов

Полный набор из `tests/integration` запускается с тегом `integration`.

```powershell
go test -tags=integration -v -count=1 ./tests/integration
```

Тесты проверяют работу репозиториев и ограничения PostgreSQL, миграции,
блокировки и откат операций. Сквозные сценарии через `app.Run` используют
HTTP-сервер и PostgreSQL для проверки сессий, профиля, переписок, уведомлений
и восстановления после обрыва SSE. Параллельные повторы отправки из двух
сессий проверяют сохранение одного сообщения, создание одной задачи упоминания
и отсутствие повторной задачи после обработки уведомления.

Сценарий чтения проверяет независимые отметки участников прямого диалога,
права доступа, SSE-сигналы во всех активных сессиях обоих участников,
отсутствие повторных сигналов при неизменной отметке и получение актуальной
отметки через список переписок после переподключения. Для групп и «Избранного»
проверяется отсутствие поля с отметкой собеседника.

Сценарий `group read receipts` проверяет максимальную отметку остальных
участников, список прочитавших и права доступа к нему, SSE-сигналы всем
участникам и нескольким сессиям отправителя. Проверяются повторные и устаревшие
отметки, восстановление после переподключения, исключение участника и повторное
вступление с новой отметкой чтения. Для прямых диалогов и «Избранного»
проверяется отсутствие группового поля.

Отдельный прогон сквозных сценариев.

```powershell
go test -tags=integration -run '^TestAppRunAuthentication$' -count=1 -v ./tests/integration
```

Миграционные проверки включают сборку и повторный запуск CLI. Для них команда
`go` должна быть в PATH. [Команда прогона миграционных сценариев](../migrations/README.md#тестирование)

## Браузерный сценарий переписки

### Какие сценарии обращаются к API

| Файл в `frontend/e2e/` | Реальный API и подмена ответов |
| --- | --- |
| `direct-conversation.e2e.ts` | Четыре сценария используют реальный API и PostgreSQL — обмен с восстановлением SSE, исчезновение метки «Непрочитано» после прочтения последнего сообщения, восстановление отправки после потери HTTP-ответа и обновление подтверждений прочтения в истории и списке переписок. Остальные подменяют ответы через `stubLongHistory` и `page.route`, чтобы проверить прокрутку, непрочитанные, поле ввода и восстановление после ошибок отправки и загрузки истории. |
| `group-conversation.e2e.ts` | Реальный API для проверки приглашений, переписки, обновления подтверждений прочтения и списка прочитавших в группе из трёх участников, исключения пользователей, мобильного интерфейса и управления с клавиатуры. |
| `saved-messages.e2e.ts` | Реальный API для отправки сообщения в «Избранное» и проверки после перезагрузки. |
| `mobile-auth.e2e.ts` | Подмены нет. Проверяется доступность кнопок на ширине 320 px без отправки форм входа и регистрации. |
| `mobile-profile.e2e.ts` | Реальный API для регистрации, загрузки фото и проверки отмены удаления. |
| `mobile-notifications.e2e.ts` | Регистрация через реальный API. Список уведомлений, следующая страница и ответ на отметку о прочтении подменяются через `page.route`. |

В сценариях переподключения тестовый прокси временно обрывает SSE истории или
списка переписок. Остальные запросы продолжают передаваться серверу Chat.

В сценарии потери ответа Playwright передаёт POST реальному API и после
получения HTTP 201 обрывает запрос браузера. Проверяются обновление истории,
повтор с прежним UUID, отправка того же текста как нового сообщения и статусы
сохранённых исходящих сообщений.

### Полный браузерный прогон

Нужен [`.env` для development Compose](../docker/README.md#development).
Перед первым прогоном устанавливаются зависимости и Chromium.

```powershell
npm.cmd --prefix frontend ci
npm.cmd --prefix frontend exec -- playwright install chromium
```

Для каждого прогона используется отдельный терминал и временный проект
Compose со своими томами, HTTP-портом 18080 и портом PostgreSQL 15432.

```powershell
$e2eProject = "chat-e2e-$([guid]::NewGuid().ToString('N').Substring(0, 8))"
$env:CHAT_DEV_HTTP_PORT = '18080'
$env:POSTGRES_PORT = '15432'
$e2eCompose = @('--env-file', '.env', '-f', 'docker/docker-compose.dev.yml', '-p', $e2eProject)
docker compose @e2eCompose up -d --build --wait
docker compose @e2eCompose exec -T app go run ./cmd/migrate up
```

При незаданной `CHAT_E2E_BASE_URL` Playwright запускает Vite на порту 15173
и ждёт ответа `/api/health`. Проверка готовности нужна и при запуске
отдельного сценария с подменой ответов.

```powershell
npm.cmd --prefix frontend run test:e2e
```

Очистка в том же терминале удаляет только временный проект и его тома.

```powershell
docker compose @e2eCompose down --volumes
```

### Проверка production Compose в браузере

В режиме `CHAT_E2E_BASE_URL` Playwright использует уже запущенное приложение
без Vite. В примере порт 18081 должен быть свободен.
[Подготовка `.env` для production Compose](../docker/README.md#production)

```powershell
$prodTestProject = "chat-prod-e2e-$([guid]::NewGuid().ToString('N').Substring(0, 8))"
$env:CHAT_PROD_HTTP_PORT = '18081'
$env:CHAT_E2E_BASE_URL = "http://127.0.0.1:$env:CHAT_PROD_HTTP_PORT"
$prodTestCompose = @('-f', 'docker/docker-compose.yml', '-p', $prodTestProject)
docker compose @prodTestCompose up --build -d
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$env:CHAT_E2E_BASE_URL/api/health"
npm.cmd --prefix frontend run test:e2e -- direct-conversation
```

GitHub Actions запускает полный набор через Vite в задаче **Frontend**.
Задача **Production Compose** запускает весь `direct-conversation.e2e.ts`
против собранного приложения, включая сценарии с подменой ответов.

Очистка временного стенда в том же терминале.

```powershell
docker compose @prodTestCompose down --volumes
Remove-Item Env:CHAT_E2E_BASE_URL
```

## Измерение покрытия

После подготовки тестовой PostgreSQL команды собирают покрытие серверного
кода модульными, HTTP- и integration-тестами. Отчёт сохраняется во временный
каталог.

```powershell
go test -tags=integration -count=1 '-coverpkg=./...' -coverprofile="$env:TEMP\chat-coverage.out" ./...
go tool cover -func="$env:TEMP\chat-coverage.out"
go tool cover -html="$env:TEMP\chat-coverage.out"
```

`-coverpkg` учитывает вызовы из других пакетов. Итоговый процент показывает
строка `total`. CLI миграций запускается отдельным процессом и в этот
`coverprofile` не попадает.

## Форматирование и статические проверки

```powershell
gofmt -w .
go vet ./...
go vet -tags=integration ./tests/integration
```

[CI](CONTRIBUTING.md#ci) проверяет оба серверных набора с `-race`. Для
локального запуска race detector на Windows нужен поддерживаемый
C-компилятор.
