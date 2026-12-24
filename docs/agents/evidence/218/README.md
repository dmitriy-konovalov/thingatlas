# Приёмка #218: импорт коллекции, старые метки и большие ZIP

Карта: #204. Дата проверки: 2026-12-24.

Реальный архив из #204 использован только локально. В репозиторий, PR и этот
отчёт не добавлены архив, его имя и путь, UUID из имени файла и данные из него;
ниже приведены только обезличенные факты и агрегированные значения.

## Стенды и конфигурация

- **Self-hosted, SQLite** (`http://localhost:8787`): собранный `api` из текущей
  ветки, production-сборка Nuxt в `backend/app/api/static/public`, SQLite,
  файловое хранилище, `HBOX_WEB_MAX_IMPORT_SIZE=2048`. Использован для импорта
  реального архива, коллизий, legacy-меток, QR/AR (онлайн и офлайн), размеров и
  приёмочных API-проверок.
- **Hosted/cloud, PostgreSQL** (`http://localhost:8788`): тот же `api-cloud`,
  собранный с `-ldflags "-X main.commit=…"`, PostgreSQL 16 для рабочей БД,
  отдельный PostgreSQL 16 для журнала отзыва, HTTPS-заглушка статуса аккаунта,
  локальный `TrustProxy`-заголовок `X-Forwarded-Proto: https`, MCP-приватный
  listener на `127.0.0.1:17746`. Использован для App key, ZIP/CSV-ролей,
  отозванного ключа, MCP-отказа и импорта на PostgreSQL.
- **Production-конфигурация** из `dmitriy-konovalov/thingatlas-deploy`
  (`origin/main`, коммит `9201dcb`): `CORE_MAX_IMPORT_SIZE=2048` в
  `production/site.env.example`, `HBOX_WEB_MAX_IMPORT_SIZE: "${CORE_MAX_IMPORT_SIZE:-2048}"`
  в `production/core.yml`, `request_body @import { max_size 2049MiB }` для
  `/api/v1/group/import` в `production/Caddyfile`; набор `tests/test_production_compose.py`
  проходит (60 тестов). Локально поднят Caddy с тем же лимитом `2049MiB` перед
  self-hosted сервером.
- **Локальный сервер с уменьшенным лимитом** (`http://localhost:8789`,
  `HBOX_WEB_MAX_IMPORT_SIZE=5`) использован только для проверки `413`.

## Команды и проверки

Базовые команды:

```bash
cd frontend && pnpm install --frozen-lockfile --store-dir "$HOME/.pnpm-store"
pnpm run build
cp -r frontend/.output/public backend/app/api/static/public/
cd backend && go build -o "$TMP/api" ./app/api
go test ./...
go vet ./...
TEST_POSTGRES_URL='postgresql://…' go test ./internal/core/services \
  -run TestPostgresImportHomeBoxV0271FixturePreserveIDs -count=1
cd frontend && pnpm run typecheck && pnpm run lint:ci
pnpm exec playwright test -c ./test/playwright.config.ts \
  test/e2e/legacy-label-scanning.browser.spec.ts \
  test/e2e/hosted-import.browser.spec.ts \
  test/e2e/offline-pwa-qr-ar.browser.spec.ts \
  --project=chromium --grep-invert "bundled worker"
cd <thingatlas-deploy> && python3 -m unittest tests.test_production_compose
```

Основные приёмочные запросы (выполнялись локальными временными скриптами вне
репозитория; `<…>` — обезличенные значения):

```bash
# Импорт реального архива из #204 с сохранением ID
curl -X POST "$BASE/api/v1/group/import?preserveIds=true" \
  -H "Authorization: Bearer $TOKEN" -H "X-Tenant: $COLLECTION" \
  -F 'file=@$REAL_ARCHIVE'

# Повторный импорт того же архива в другую коллекцию
curl -X POST "$BASE/api/v1/group/import?preserveIds=true" \
  -H "Authorization: Bearer $TOKEN" -H "X-Tenant: $EMPTY_COLLECTION" \
  -F 'file=@$REAL_ARCHIVE'

# Old QR/AR метки
curl -X PUT "$BASE/api/v1/groups" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"…","currency":"USD","legacyLabelOrigins":["https://homebox.tazik.pro"]}'
curl "$BASE/api/v1/labelmaker/item/$ITEM_ID" \
  -H "Authorization: Bearer $TOKEN"

# App key: ZIP и CSV
curl -X POST "$BASE/api/v1/group/import?preserveIds=true" \
  -H "Authorization: Bearer $APP_KEY_TOKEN" -H "X-Tenant: $COLLECTION" \
  -F 'file=@$REAL_ARCHIVE'
curl -X POST "$BASE/api/v1/entities/import" \
  -H "Authorization: Bearer $APP_KEY_TOKEN" -H "X-Tenant: $COLLECTION" \
  -F 'csv=@inventory.csv'

# Отзыв ключа
curl -X DELETE "$BASE/api/v1/users/self/app-keys/$APP_KEY_ID" \
  -H "Authorization: Bearer $OWNER_SESSION"
```

## Результаты по критериям приёмки

### 1. Импорт реального архива из #204 и совпадение данных

- [x] `POST /api/v1/group/import?preserveIds=true` в пустую коллекцию
  self-hosted SQLite: `202`, фоновая задача `completed`.
- [x] Manifest/counts совпали: **7 сущностей**, **3 вложения**
  (`photo`/`attachment`/`thumbnail`), **1 запись обслуживания**, **3 тега**,
  **1 пользовательское поле**, **2 типа**; `entity_templates`,
  `template_fields`, `notifiers` пусты как в архиве.
- [x] Сверены все строки всех экспортируемых таблиц с исходным архивом:
  первичные ключи (сущности, места хранения, типы, теги, поля, обслуживание,
  вложения) и все связи/родители/локации/`tag_entities`/`default_tag_ids`
  совпали; изменены только `group_*`-колонки на целевую коллекцию и пути
  файлов на целевую коллекцию.
- [x] Иерархия: дерево локаций `/api/v1/entities/tree` совпало с родительскими
  связями архива; все 7 сущностей открываются по сохранённым UUID, `parent` и
  `location` у деталей совпали; статистика: `3` предмета, `4` места хранения,
  `3` тега.
- [x] Поиск `/api/v1/entities?q=…` нашёл импортированную сущность по имени с
  сохранённым UUID; `/entities/{id}/path` возвращает путь.
- [x] Скачивание вложений через API: все 3 файла (включая thumbnail) вернули
  байты, совпадающие с архивом, с корректными `Content-Type`; связь
  `photo → thumbnail` присутствует.
- [x] Размеры: `attachments.size_bytes` каждого из 3 вложений совпал с
  фактическими байтами; `groups.attachment_bytes` = сумма уникальных
  восстановленных файлов = **6 273 709 байт** (агрегированная величина, не
  персональные данные); offline-снимок отдаёт `sizeBytes` для вложений и
  thumbnail, а страница `/offline/files` показывает отформатированные размеры,
  совпадающие с `sizeBytes` снимка.
- [x] `maintenance_entries` привязана к нужной сущности; пользовательское поле
  и его значение привязаны к нужной сущности; типы/теги/цвета совпали.
- [x] Hosted/PostgreSQL: ZIP-импорт тем же архивом через App key владельца с
  `preserveIds=true` завершился `completed`, восстановлено 3 предмета + 4
  места хранения = 7 сущностей.

### 2. `legacyLabelOrigins` и старые QR/AR-метки

Примечание: отметки `[x]` в этом разделе означают проверку браузерной
автоматизацией Chromium (fake-camera + decoder); физическое устройство,
реальная камера/AR и бумажная печать остаются неподтверждёнными и перечислены
в разделе пропусков.

- [x] `legacyLabelOrigins` установлен в `["https://homebox.tazik.pro"]` через
  `PUT /api/v1/groups`; повторное чтение `/api/v1/groups` и offline-снимок
  содержат это значение.
- [x] Онлайн, Chromium Playwright с fake-camera и QR-матрицами, независимо
  сгенерированными `qrencode` из старых URL: обычный сканер открыл старую
  метку предмета, метку места хранения, метку `/a/<assetId>` и вариант
  `/assets/<assetId>`, перейдя на сохранённые UUID и показав импортированные
  заголовки. Чужой origin (`https://evil.example/...`) отклонён.
- [x] Онлайн AR: старые метки предмета, места хранения и `/a/<assetId>`
  показали AR-карточки с импортированными именами и открыли записи по
  сохранённым UUID; чужой origin не показал карточку.
- [x] Офлайн: через реальный интерфейс `/offline` сохранена копия коллекции
  (реальный snapshot + файлы), затем сеть отключена (`context.setOffline(true)`
  + активированный service worker). Обычный сканер открыл старые метки
  предмета, места хранения и `/a/<assetId>` из сохранённой копии; AR с
  встроенным decoder-воркером открыл старые метки предмета и места хранения из
  сохранённой копии.
- [x] Новые метки: PNG `/api/v1/labelmaker/item/{id}`,
  `/api/v1/labelmaker/location/{id}` и `/api/v1/labelmaker/asset/{assetId}`
  декодированы ZXing; QR содержит URL текущего хоста (`http://localhost:8787/...`),
  а не старый `homebox.tazik.pro`.

### 3. Повторный импорт с `preserveIds=true` и полный откат

- [x] SQLite: повторный импорт того же архива в другую коллекцию принят в
  очередь (`202`), но фоновая задача завершилась `failed` с ошибкой коллизии
  первичного ключа. Целевая коллекция осталась пустой (`0` сущностей,
  `groups.attachment_bytes=0`), первая коллекция не изменилась (7 сущностей,
  `attachment_bytes=6 273 709`), набор файлов в хранилище не изменился.
- [x] PostgreSQL: та же проверка на hosted-стенде — задача `failed` с
  коллизией `entity_types`, целевая коллекция пуста и `attachment_bytes=0`,
  исходная коллекция сохранила 7 сущностей и `attachment_bytes=6 273 709`,
  staged/restored файлы не остались.

### 4. App key: роли, отзыв и MCP

- [x] Владелец с `write` (hosted App key): ZIP-импорт — `202` и `completed`
  (7 сущностей в PostgreSQL); CSV-импорт — `204`, создан 1 предмет.
- [x] Участник коллекции с `write` (hosted App key): CSV-импорт — `204`,
  создан 1 предмет; ZIP-импорт в пустую коллекцию — `403`
  `only group owners can import`, коллекция осталась пустой.
- [x] Ключ с `read`: ZIP-импорт и CSV-импорт — `403` `app_key_forbidden`;
  ключ не может импортировать.
- [x] Отозванный ключ не выполняет фоновый импорт: ZIP-загрузка принята
  (`202`) пока ключ активен, затем ключ отозван (`DELETE` → `204`); фоновая
  задача (стоявшая в очереди за синтетическим blocker-импортом) завершилась
  `failed` с `app key is no longer authorized`; целевая коллекция пуста,
  `attachment_bytes=0`; в строке импорта записан `app_key_id`.
- [x] MCP-отказ: приватный MCP-listener с валидным channel-токеном на
  `POST /api/v1/group/import` и `POST /api/v1/entities/import` вернул `403`
  `app_key_forbidden` (маршруты импорта исключены из MCP allowlist).

### 5. Большие ZIP, медленная загрузка, лимиты и `413`

- [x] ZIP > 10 МиБ через веб: валидный синтетический архив 12 МиБ загружен
  через реальный UI `collection/tools` в Chromium; отображались состояние
  загрузки и прогресс, `preserveIds` передан, импорт завершён `completed`,
  создано 4 сущности. При CDP-ограничении исходящей скорости загрузка заняла
  **24,2 с** (> 10 с).
- [x] ZIP > 10 МиБ через API: синтетический архив 128 МиБ принят на cloud-
  стенде (`202`, задача `completed`); 12 МиБ импорт через локальный Caddy с
  production-лимитом `2049MiB` завершён `completed`.
- [x] Искусственно медленная загрузка > 10 с через API: multipart-тело 12 МиБ
  отправлялось частями **15,1 с** на сервер с дефолтными read/write timeout
  10 с; ответ `202`, импорт `completed`.
- [x] `413`: на локальном сервере с `HBOX_WEB_MAX_IMPORT_SIZE=5` (лимит тела
  6 МБ с multipart-обвязкой) загрузка 12 МиБ вернула `413` с ошибкой
  `uploaded file exceeds the size limit of 6291456 bytes`.
- [x] `413` прокси: локальный Caddy с production-правилом
  `max_size 2049MiB` вернул `413 Request Entity Too Large` на запрос с
  `Content-Length: 2148532225` (2049 МиБ + 1 байт).
- [x] Production-конфигурация `thingatlas-deploy`: `CORE_MAX_IMPORT_SIZE=2048`,
  проброс `HBOX_WEB_MAX_IMPORT_SIZE` в core, Caddy `2049MiB`; 60 unittest-тестов
  production-compose прошли. Фактический деплой и внешний CDN/прокси не
  проверялись (вне репозитория).

## Автоматизированные проверки

- Go focused: импорт фикстуры/`preserveIds`, коллизии, бухгалтерия вложений,
  App key import/REST/allowlist/MCP, лимиты загрузки, legacy origins — **PASS**
  (`go test ./internal/core/services ./app/api -run '…'`).
- PostgreSQL focused: `TestPostgresImportHomeBoxV0271FixturePreserveIDs`
  (preserve_ids + regenerate_ids) — **PASS**.
- `go vet ./...` — **PASS**.
- Frontend `pnpm run typecheck` — **PASS** (код возврата 0).
- Frontend `pnpm run lint:ci` — **PASS** (0 ошибок; 1 существующее
  предупреждение `zh-TW.test.ts`).
- Vitest (`use-label-resolver`, `labels`, `backups`, `parity`) — **PASS**:
  3 файла прошли сразу, `parity.test.ts` прошёл против локального
  self-hosted сервера на порту `7745`; 19 тестов успешно.
- Playwright (`legacy-label-scanning`, `hosted-import`, `offline-pwa-qr-ar`
  без cold-start-теста с demo-сервером) — **PASS**: 18 тестов успешно.
- `./.github/scripts/verify-license-notices.sh` — **PASS**.
- `thingatlas-deploy`: `python3 -m unittest tests.test_production_compose` —
  **PASS** (60 тестов).
- Полный `go test ./...` — все пакеты прошли, кроме одного
  environment-зависимого теста `TestActivationListenerReturnsUnixSocket` в
  `backend/app/api`: на macOS длинный путь `TMPDIR` в `/var/folders/...`
  превышает лимит длины Unix-socket path; повторный запуск
  `TMPDIR=/tmp go test ./app/api -run TestActivationListenerReturnsUnixSocket`
  — **PASS**, к изменениям ветки отношения не имеет.

## Пропуски и что требует подтверждения человеком

Автоматизированные проверки на стендах и в Chromium завершены; следующие
пункты **не подтверждены фактической проверкой** и требуют человека/внешнего
окружения:

1. **Физическое устройство и реальная камера/AR.** Старые QR-метки проверены в
   Chromium через Playwright fake-camera (`getUserMedia` с canvas-потоком), в
   обычном сканере и AR-режиме, онлайн и офлайн. Реальное сканирование
   телефоном/камерой, включая AR-наложение на физическом устройстве, не
   выполнялось. Нужно на устройстве с камерой открыть стенд с импортированной
   коллекцией, отсканировать старые метки предмета и места хранения (и метку
   `/a/<assetId>`) онлайн и офлайн, в QR- и AR-режиме, и подтвердить переходы.
2. **Печать новых меток на физическом принтере.** PNG новых меток декодированы
   ZXing и содержат новый хост; реальная печать/сканирование бумажной метки не
   выполнялись.
3. **Превышение production-лимита 2048 МиБ реальным файлом > 2 ГиБ.** Лимит
   core проверен с уменьшенным `HBOX_WEB_MAX_IMPORT_SIZE` (фактический `413`),
   лимит Caddy — запросом с `Content-Length` 2049 МиБ + 1 байт (фактический
   `413`); реальный файл размером > 2 ГиБ через production-прокси не
   загружался. Также не проверялись внешний CDN/edge-прокси вне репозитория.
4. **Реальный production-деплой.** Проверена конфигурация `deploy` и локальная
   реплика HTTPS-границы; фактический production-стенд/домен не использовался.
   Реальный архив и его данные остались только в локальном временном
   окружении.

## Code review

Проведены два независимых ревью через skill `code-review`: стандарты проекта
(`code-review-standards.md`) и соответствие задаче (`code-review-spec.md`).
Результаты обоих ревью сохранены в этих файлах.

Замечания исправлены в этой же ветке:

- добавлены оба файла с результатами ревью, чтобы ссылки не были битыми, и
  обновлён этот раздел;
- убраны отдельные отформатированные размеры вложений из отчёта, оставлена
  только обезличенная агрегированная проверка `attachment_bytes`;
- явно отмечено, что `[x]` для QR/AR означает браузерную автоматизацию, а
  физические устройство/камера/AR/печать остаются неподтверждёнными.

Повторная проверка после исправлений (diff только документационный):
`git diff --check`, наличие обоих файлов ревью и скан на данные реального
архива — чисто; поведенческий код не менялся, поэтому результаты
автоматизированных проверок выше остаются в силе.
