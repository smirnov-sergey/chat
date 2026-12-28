# Тестирование

Команды выполняются в PowerShell из корня репозитория. Правила выбора уровня
и написания тестов описаны в [CONTRIBUTING.md](CONTRIBUTING.md#тестирование).
Здесь собраны команды, изоляция тестовых данных и проверяемые сценарии.

## Полный локальный прогон одной командой

При наличии `.env`, Go, Node.js и запущенного Docker Desktop
с Docker Compose 2.24.4 или новее:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-all.ps1
```

В GoLand — конфигурация **All tests**. [Скрипт](../scripts/test-all.ps1)
останавливается при первой ошибке, назначает свободные порты HTTP, PostgreSQL
и Vite, создаёт изолированные Compose-проекты и тома. При любом завершении
удаляет стенд и восстанавливает окружение.

| Проверка | Полный локальный прогон | CI |
| --- | --- | --- |
| Backend | gofmt, go vet, unit и integration | То же, тесты с `-race`, govulncheck |
| Frontend | npm ci, api:check, Vitest, type-check и сборка | То же и аудит production-зависимостей |
| Playwright через Vite | Все сценарии | Все сценарии |
| Playwright через production Compose | Диалог и удаление сообщений | Диалог, проверка HTTP API и веб-сборки |

[Workflow](../.github/workflows/ci.yml) · [Правила CI](CONTRIBUTING.md#ci)

SQL-замеры, проверка резервной копии и ручные проверки интерфейса выполняются
отдельно.

## Unit- и компонентные тесты

Go-тесты в `*_test.go` рядом с кодом запускаются без PostgreSQL. Проверяют
изолированную логику, HTTP-контракты через `httptest`, защиту запросов,
файлы и жизненный цикл приложения.

```powershell
go test ./...
```

Unit- и компонентные тесты frontend запускаются через Vitest после
[установки npm-зависимостей](../README.md#frontend).

```powershell
npm.cmd --prefix frontend test
```

Тесты `*.spec.ts` расположены рядом с кодом в `src/`. Vue Test Utils и DOM-тесты
используют jsdom. Независимые от DOM тесты группировки, отправки и multipart
выполняются в Node.js. Composables проверяются с подменой API, включая
конкурентные запросы и освобождение ресурсов.

API-тесты multipart проверяют сериализацию формы, компонентные тесты — передачу
исходного `File`, подписи и UUID, сохранение выбора и восстановление отправки.
Тесты `ConversationHistory*.spec.ts` разделены по сценариям истории, отправки,
изображений, поиска, чтения, редактирования, удаления и SSE. Тесты списка
переписок разделены на отображение, создание, группы и навигацию.
Общие фикстуры находятся в `historyTestSupport.ts` и `listTestSupport.ts`.
Все тесты frontend входят в strict TypeScript-проверку.

Тесты всего модуля переписок или отдельных компонентных сценариев:

```powershell
npm.cmd --prefix frontend test -- modules/conversations
npm.cmd --prefix frontend test -- ConversationHistory ConversationList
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
STORAGE_DIR=storage
MAX_PHOTO_SIZE=5242880
MAX_FILE_SIZE=10485760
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
их после завершения. Фото и файлы сообщений, включая сценарии `app.Run`,
используют временные каталоги.

## Запуск integration-тестов

Полный набор из `tests/integration` запускается с тегом `integration`.

```powershell
go test -tags=integration -v -count=1 ./tests/integration
```

Репозитории, миграции и HTTP через `app.Run` проверяются с PostgreSQL.
Основные [бизнес-правила](DOMAIN_MODEL.md) и сквозные гарантии:

- **Список переписок.** Граница 50 записей, одинаковое время активности, продолжение по составному курсору, доступ и некорректный курсор.
- **Отправка.** Конкурентный повтор, в том числе после обработки упоминаний: одно сообщение и одна задача.
- **Чтение.** Независимость отметок, максимум группы, список прочитавших, смена состава и отсутствие лишних SSE.
- **Поиск.** Права во всех типах переписок, буквальные метасимволы, устойчивость курсора, отсутствие изменений чтения и SSE.
- **Удаление.** Оба режима, конкуренция, идемпотентность, очистка упоминаний, видимость и адресные SSE.
- **Редактирование.** Неизменность ID, времени создания, порядка и чтения, хеш исходного текста, повтор без SSE, откат, конкуренция с удалением и worker.
- **Файлы.** JPEG/PNG, GET/HEAD/Range, доступ, метаданные, SSE, редактирование и удаление, согласованность БД и хранилища при сбоях и конкурентных UUID.
- **Worker/SSE.** Синхронизация активных сессий и reconnect; сигнал после commit нового уведомления, включая повтор задачи; без сигнала при дубле и откате.

[Проверка резервной копии](../docker/README.md#пробное-восстановление) выполняется отдельно.

Пример запуска конкретного сквозного теста:

```powershell
go test -tags=integration -run '^TestAppRunAuthentication$' -count=1 -v ./tests/integration
```

Миграционные проверки включают сборку и повторный запуск CLI. Для них команда
`go` должна быть в PATH. [Команда прогона миграционных сценариев](../migrations/README.md#тестирование)

## Браузерный сценарий переписки

### Какие сценарии обращаются к API

| Файл в `frontend/e2e/` | Что проверяется |
| --- | --- |
| `direct-conversation.e2e.ts` | Реальный API: доставка, reconnect, прочтение, потеря ответа. Подмены: длинная история, ошибки и прокрутка. |
| `group-conversation.e2e.ts` | Реальный API: приглашения, состав, прочтение и мобильный интерфейс. |
| `saved-messages.e2e.ts` | Реальный API: «Избранное», перезагрузка. |
| `message-search.e2e.ts` | Реальный API: поиск, переход к фрагменту, SSE и мобильная навигация. |
| `message-deletion.e2e.ts` | Реальный API: оба режима удаления, синхронизация и мобильное подтверждение. |
| `message-editing.e2e.ts` | Реальный API: редактирование, SSE, упоминания, восстановление отправки, клавиатура на 320 px. |
| `message-images.e2e.ts` | Реальный API: PNG во всех типах переписок, скачивание оригинала, подписи, поиск, SSE, потеря ответа, удаление и компоновка на 320 px. |
| `user-search.e2e.ts` | Реальный API: автодополнение, группы и приглашения. |
| `mobile-auth.e2e.ts` | Компоновка форм без отправки, без подмен. |
| `mobile-profile.e2e.ts` | Реальный API: регистрация, фото и отмена удаления. |
| `mobile-notifications.e2e.ts` | Реальная регистрация, подмены уведомлений. |

Подробности поведения — в [Frontend Design](FRONTEND_DESIGN.md).
Тестовый прокси обрывает только SSE истории или списка. Подготовка данных
возможна через реальный API, ожидание SSE и worker — по наблюдаемому результату.
Для проверки потери подтверждения Playwright обрывает запрос браузера после
реального HTTP 201. Проверяются восстановление и повтор с тем же UUID (включая
редактированное сообщение), новый UUID для нового сообщения и статусы исходящих.

### Полный браузерный прогон

Playwright выполняет `frontend/e2e/**/*.e2e.ts` в Chromium. Нужен
[`.env` для development Compose](../docker/README.md#development).
Перед первым прогоном устанавливаются зависимости и Chromium.

```powershell
npm.cmd --prefix frontend ci
npm.cmd --prefix frontend exec -- playwright install chromium
```

Для ручного прогона используется отдельный терминал и временный проект
Compose со своими томами. Порты 18080, 15432 и 15173 должны быть свободны,
`CHAT_E2E_BASE_URL` не должен быть задан.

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

Сценарии редактирования и изображений можно запустить отдельно на том же стенде.

```powershell
npm.cmd --prefix frontend run test:e2e -- message-editing message-images
```

Выполни очистку в том же терминале после успеха или ошибки, затем закрой
терминал с тестовыми переменными.

```powershell
docker compose @e2eCompose down --volumes
```

### Проверка production Compose в браузере

В режиме `CHAT_E2E_BASE_URL` Playwright использует уже запущенное приложение
без Vite. В примере порт 18081 должен быть свободен. Нужны установленные
frontend-зависимости, Chromium и [подготовленный `.env`](../docker/README.md#production).

```powershell
$prodTestProject = "chat-prod-e2e-$([guid]::NewGuid().ToString('N').Substring(0, 8))"
$env:CHAT_PROD_HTTP_PORT = '18081'
$env:CHAT_E2E_BASE_URL = "http://127.0.0.1:$env:CHAT_PROD_HTTP_PORT"
$prodTestCompose = @('--env-file', '.env', '-f', 'docker/docker-compose.yml', '-p', $prodTestProject)
docker compose @prodTestCompose up --build -d
curl.exe -fsS --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "$env:CHAT_E2E_BASE_URL/api/health"
npm.cmd --prefix frontend run test:e2e -- direct-conversation message-deletion
```

Это тот же набор, что в локальном полном прогоне. CI запускает
`direct-conversation.e2e.ts` против production, включая сценарии с подменой
ответов.

Очистка после успеха или ошибки в том же терминале.

```powershell
docker compose @prodTestCompose down --volumes
Remove-Item Env:CHAT_E2E_BASE_URL
```

### Диагностика ошибок Playwright

При падении в `frontend/test-results/` сохраняются контекст ошибки и trace.
Trace содержит действия, состояние DOM и сетевые запросы; его можно открыть
после удаления тестового стенда. Используй абсолютный путь к trace.zip.

```powershell
npm.cmd --prefix frontend exec -- playwright show-trace "<путь к trace.zip>"
```

CI сохраняет результаты как артефакты и выводит логи backend. При ошибке
полного локального прогона причину ищи в выводе упавшей проверки
перед итоговой строкой о ненулевом коде завершения скрипта.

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

Проверка форматирования и статический анализ:

```powershell
gofmt -l .
go vet ./...
go vet -tags=integration ./tests/integration
npm.cmd --prefix frontend run api:check
npm.cmd --prefix frontend run type-check
```

Исправление формата изменённых Go-файлов — `gofmt -w <файл>`.
Проверка сборки — `npm.cmd --prefix frontend run build`.

### Race detector

[CI](CONTRIBUTING.md#ci) запускает оба серверных набора с `-race`.
Для локального запуска на Windows необходим поддерживаемый C-компилятор
и CGO. Integration-прогон требует подготовленной тестовой PostgreSQL.

```powershell
go test -race -count=1 -timeout=5m ./...
go test -race -tags=integration -count=1 -timeout=5m ./tests/integration
```

Race detector выявляет конфликты обращения к памяти. Гарантии транзакций,
отмены, завершения goroutines и отсутствия дублей проверяются отдельными
конкурентными сценариями.

## SQL-сценарии производительности

Скрипты используют изолированную схему в транзакции с текущими индексами,
выводят `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)` и откатывают изменения.
Для подготовленной тестовой PostgreSQL выбери нужный сценарий.

```powershell
$scenario = 'message_search' # message_deletion, user_search или notification_indexes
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
Для списка переписок отдельно сравниваются `visible` (литералы) и
`visible_bind` (типы и вид сообщения через параметры) на одинаковых данных.

Скрипт пройден локально, подробные результаты замеров пока не зафиксированы.

### Производительность поиска пользователей

Скрипт [user_search.sql](../tests/performance/user_search.sql) создаёт
изолированную схему в транзакции с 1 000 000 синтетических пользователей
и существующим уникальным индексом по `username` с `COLLATE "C"`.
Проверяются частый и редкий префиксы, одно совпадение ближе к концу индекса
и отсутствующий префикс с индивидуальным и общим планами.

Результаты измерений пока не зафиксированы.

### Частичные индексы уведомлений

[notification_indexes.sql](../tests/performance/notification_indexes.sql) создаёт
150 000 уведомлений с действующими индексами и сравнивает поиск и удаление
упоминаний с литералом и параметром при `force_custom_plan` и `force_generic_plan`.
Удаления откатываются между проверками. Для `ON CONFLICT` проверяется выбор
частичного уникального индекса и ожидаемая ошибка `42P10` с параметром в общем плане.
Результаты измерений пока не зафиксированы.
