# Тестирование

Команды выполняются в PowerShell из корня репозитория.

## Полный локальный прогон одной командой

При наличии `.env`, Go, Node.js и запущенного Docker Desktop
с Docker Compose 2.24.4 или новее:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-all.ps1
```

В GoLand этот же скрипт запускается конфигурацией **All tests** из меню Run.

Скрипт проверяет форматирование, `go vet`, unit- и integration-тесты,
типы OpenAPI, компонентные тесты, сборку, полный браузерный набор через
Vite и сценарии диалога и удаления сообщений через production Compose.
Docker автоматически назначает свободные порты HTTP и PostgreSQL, Vite
также получает свободный порт. Для обоих стендов используются временные
проекты Compose с отдельными томами. При завершении или ошибке скрипт
удаляет созданный стенд и восстанавливает переменные окружения.

Ручные команды для отдельных проверок приведены ниже. SQL-замеры
производительности проводятся отдельно.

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

Набор проверяет репозитории, миграции, ограничения PostgreSQL, блокировки и
откаты. Сквозные сценарии через `app.Run` используют реальный HTTP-сервер
и PostgreSQL. Помимо [бизнес-правил](DOMAIN_MODEL.md) проверяются конкурентные
сценарии и границы транзакций.

- Повторы отправки из нескольких сессий сохраняют одно сообщение и одну задачу.
- Редактирование и удаление согласованы с повторной отправкой и параллельной
  обработкой упоминаний. Worker сигнализирует после commit нового уведомления.
- Отметки чтения, видимость, поиск и SSE учитывают текущие права и состояние
  данных, включая повторные запросы и переподключение.

Отдельный прогон сквозных сценариев.

```powershell
go test -tags=integration -run '^TestAppRunAuthentication$' -count=1 -v ./tests/integration
```

Миграционные проверки включают сборку и повторный запуск CLI. Для них команда
`go` должна быть в PATH. [Команда прогона миграционных сценариев](../migrations/README.md#тестирование)

## SQL-сценарии производительности

Скрипты используют изолированную схему в транзакции с текущими индексами,
выводят `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)` и откатывают изменения.
Для подготовленной тестовой PostgreSQL выбери нужный сценарий.

```powershell
$scenario = 'message_search' # message_deletion или user_search
Get-Content -Raw "tests/performance/$scenario.sql" |
    docker compose --env-file .env -f docker/docker-compose.dev.yml exec -T postgres psql -X -U chat -d chat_test
```

### Производительность поиска сообщений

Скрипт [message_search.sql](../tests/performance/message_search.sql) создаёт
1 111 000 сообщений в четырёх переписках. Частое совпадение встречается в
каждом десятом сообщении, редкое — в каждом десятитысячном.

Результаты одного прогона на PostgreSQL 18.7 в локальном Docker. Указано
время выполнения SQL-запроса в миллисекундах (без HTTP и передачи ответа).

| Сообщений в переписке | Частое совпадение | Редкое совпадение | Нет совпадений |
| ---: | ---: | ---: | ---: |
| 1 000 | 1,102 | 1,771 | 1,710 |
| 10 000 | 0,994 | 16,860 | 15,893 |
| 100 000 | 1,117 | 84,333 | 638,987 |
| 1 000 000 | 24,168 | 889,909 | 637,500 |

Следующая страница частых совпадений в переписке из 1 000 000 сообщений
заняла 0,876 мс. Время зависит от распределения совпадений, плана запроса,
кеша и ресурсов PostgreSQL.

При частых совпадениях `LIMIT 51` позволяет рано завершить обратное
сканирование индекса. В первых запросах использовался индекс
`(conversation_id, id)`. Для некоторых последующих выполнений
подготовленного запроса PostgreSQL выбрал общий план (`$1`, `$2`, `$3` в
фильтре) с параллельным обратным сканированием первичного ключа. При поиске
отсутствующего текста в переписке из 100 000 сообщений этот план проверил
примерно 1 111 000 строк всей таблицы (370 333 строки на каждый из трёх
исполнителей). Ограничение количества результатов само по себе такую
стоимость запроса не исключает.

Для текущего масштаба Chat сохраняется поиск через `ILIKE` и существующие
индексы. При росте истории и частоты поисковых запросов нужно повторно
измерить задержки, включая редкие и отсутствующие совпадения, и проверить
выбор общего плана перед решением об индексации текста.

### Производительность удаления сообщений

Скрипт [message_deletion.sql](../tests/performance/message_deletion.sql)
создаёт 1 200 000 сообщений в 102 группах в изолированной схеме с текущими
индексами. Сравниваются запросы до и после добавления фильтра удалений,
затем запросы с глобальными и персональными удалениями, в том числе при
удалении последних 500 сообщений в крупнейшей группе.

Проверяются история и дочитывание, поиск, список и поиск по UUID с
индивидуальным и общим планами.

Скрипт пройден локально, подробные результаты замеров пока не зафиксированы.

### Производительность поиска пользователей

Скрипт [user_search.sql](../tests/performance/user_search.sql) создаёт
изолированную схему в транзакции с 1 000 000 синтетических пользователей
и существующим уникальным индексом по `username` с `COLLATE "C"`.
Проверяются частый и редкий префиксы, одно совпадение ближе к концу индекса
и отсутствующий префикс с индивидуальным и общим планами.

Результаты измерений пока не зафиксированы.

## Браузерный сценарий переписки

### Какие сценарии обращаются к API

| Файл в `frontend/e2e/` | Сценарии |
| --- | --- |
| `direct-conversation.e2e.ts` | Реальный API и подмены для длинной истории, ошибок и прокрутки. Доставка, прочтение, восстановление отправки. |
| `group-conversation.e2e.ts` | Реальный API. Приглашения, состав группы, история, прочтение и мобильный интерфейс. |
| `saved-messages.e2e.ts` | Реальный API. «Избранное» и перезагрузка. |
| `message-search.e2e.ts` | Реальный API. Поиск, пагинация, фрагмент истории и мобильная навигация. |
| `message-deletion.e2e.ts` | Реальный API. Области удаления, поиск, упоминания, переподключение и мобильный интерфейс. |
| `message-editing.e2e.ts` | Реальный API. Редактирование во всех типах переписок, синхронизация, упоминания, потеря ответа и клавиатура на ширине 320 px. |
| `user-search.e2e.ts` | Реальный API. Автодополнение, создание диалога и группы, приглашения и мобильный интерфейс. |
| `mobile-auth.e2e.ts` | Компоновка форм без отправки, без подмен. |
| `mobile-profile.e2e.ts` | Реальный API. Регистрация, фото и отмена удаления. |
| `mobile-notifications.e2e.ts` | Реальная регистрация, подмены запросов уведомлений. |

В сценариях переподключения тестовый прокси временно обрывает SSE истории или
списка переписок. Остальные запросы продолжают передаваться серверу Chat.

В сценариях потери ответа Playwright передаёт POST реальному API и после
получения HTTP 201 обрывает запрос браузера. Проверяются обновление истории,
повтор с прежним UUID, в том числе после изменения сохранённого сообщения,
отправка того же текста как нового сообщения и статусы сохранённых исходящих
сообщений.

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

При незаданной `CHAT_E2E_BASE_URL` Playwright запускает Vite на порту
`CHAT_E2E_VITE_PORT` (по умолчанию 15173) и ждёт ответа `/api/health`.
Порт backend задаёт `CHAT_DEV_HTTP_PORT` (по умолчанию 18080).
Проверка готовности нужна и при запуске отдельного сценария с подменой ответов.

```powershell
npm.cmd --prefix frontend run test:e2e
```

Сценарии редактирования можно запустить отдельно на том же стенде.

```powershell
npm.cmd --prefix frontend run test:e2e -- message-editing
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
