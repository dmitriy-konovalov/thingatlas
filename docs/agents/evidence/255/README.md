# Приёмка офлайн-записи #255: сквозные сценарии, совместимость и замеры

Карта: #240. Дата проверки: 2026-12-26. Проверяемая база: `main`
`1cbce021` (последний влитый PR #269). Проверенный срез до правок по ревью: `2e6e273c`; финальный проверенный срез
после правок по ревью: `a763106e` в ветке `feat/255-offline-write-acceptance`.
Сырой вывод замеров сохранён рядом: [`measurements-255.json`](measurements-255.json)
(снят на `2e6e273c`, `MEASURE_BUILD` не задавался; правки ревью не меняют
поведение замера). Отчёты двух осей ревью:
[`code-review-standards.md`](code-review-standards.md) и
[`code-review-spec.md`](code-review-spec.md) — обе PASS.

Статус: **автоматическая приёмка пройдена для self-host на SQLite и
PostgreSQL** (Go, Vitest, Playwright) и для **hosted-контрактов in-process на
SQLite/PostgreSQL**; hosted UI-спеки общего Playwright используют мокнутый API
и не заменяют реальный hosted-стенд (см. «Пропуски»). Новый сквозной
real-backend сценарий записи выполнен в Chromium и Firefox; в Playwright
WebKit он пропущен из-за ограничения эфемерного контекста Playwright (Blob в
IndexedDB), WebKit-сценарии записи покрыты существующими mock/unit-тестами, а
физический WebKit — #256. Физические iPhone и Android остаются отдельными
задачами #256 и блокером включения записи.

## Окружение

| Что | Значение |
| --- | --- |
| ОС | macOS arm64 (26.12.2026) |
| Go | 1.27.4 |
| Node / pnpm | 24.15.0 / 10.28.0 (`packageManager` — `pnpm@10.28.0`) |
| Playwright | 1.63.0 (Chromium / Firefox / WebKit / iphone-webkit) |
| PostgreSQL | `postgres:17-alpine` в Docker, одноразовые БД, `127.0.0.1:55439` |
| SQLite | одноразовые файлы БД в `.data`-подобных временных каталогах |
| Production | не использовался |

## Команды проверки

Финальная сборка и линтеры:

```bash
cd frontend
pnpm install --frozen-lockfile --store-dir "$HOME/.pnpm-store"
pnpm run build
cd ../backend
go build -o api ./app/api
cd ../frontend
pnpm run lint:ci
pnpm run typecheck

cd ../backend
TMPDIR=/tmp go test ./...
TMPDIR=/tmp go test -race ./internal/data/repo ./internal/core/services \
  -run 'TestOffline|TestPublishJobsTopicReuse' -count=1
go vet ./...
cd ..
bash .github/scripts/verify-license-notices.sh
```

PostgreSQL-backed Go-проверки (одноразовый контейнер `postgres:17-alpine`):

```bash
TEST_POSTGRES_URL='postgres://postgres:thingatlas-test@127.0.0.1:55439/postgres?sslmode=disable' \
  TMPDIR=/tmp go test -p 1 -count=1 ./internal/data/migrations ./internal/data/repo \
  ./internal/core/services ./internal/data/revocations
TEST_POSTGRES_URL='postgres://postgres:thingatlas-test@127.0.0.1:55439/postgres?sslmode=disable' \
  TMPDIR=/tmp go test -p 1 -count=1 ./app/api -run 'TestOffline'
```

Интеграция Vitest на SQLite и PostgreSQL: сервер `backend/api` без
`HBOX_DEMO`, с `HBOX_OFFLINE_EPOCH_FILE`, отдельная БД, затем:

```bash
cd frontend
TEST_SHUTDOWN_API_SERVER= pnpm exec vitest --run \
  --config ./test/vitest.config.ts --no-file-parallelism
```

Playwright self-host (SQLite и PostgreSQL, свежий demo-backend с
`HBOX_OFFLINE_EPOCH_FILE`, `HBOX_DEMO=true`, отключённым rate limit):

```bash
cd frontend
E2E_BASE_URL=http://127.0.0.1:7748 TEST_SHUTDOWN_API_SERVER= \
  pnpm exec playwright test -c ./test/playwright.config.ts --reporter=line
```

Сквозной приёмочный сценарий записи (новый, #255):

```bash
cd frontend
E2E_BASE_URL=http://127.0.0.1:7748 TEST_SHUTDOWN_API_SERVER= \
  pnpm exec playwright test -c ./test/playwright.config.ts \
  test/e2e/offline-write-acceptance.browser.spec.ts --reporter=line
```

Замеры (одноразовый SQLite-backend на `127.0.0.1:7747`):

```bash
cd frontend
MEASURE_BASE_URL=http://127.0.0.1:7747 MEASURE_WRITE=true MEASURE_RUNS=3 \
  MEASURE_OUTPUT=/tmp/offline-write-measurements.json \
  node scripts/measure-offline-pwa.mjs
```

## Результаты проверок

| Область | Команда / стенд | Факт | Статус |
| --- | --- | --- | --- |
| Backend, SQLite | `TMPDIR=/tmp go test ./...` | Все пакеты `ok`; включая новые `TestOfflineWriteImportCompatibilitySQLite`, `TestOfflineAttachmentUploadKeepsThumbnailTopicOpen` и все offline-тесты API/repo/services/migrations. | Пройдено |
| Backend, PostgreSQL | `TEST_POSTGRES_URL=… go test -p 1 -count=1 ./internal/data/migrations ./internal/data/repo ./internal/core/services ./internal/data/revocations` и `./app/api -run 'TestOffline'` | Все пакеты `ok`: миграции SQLite/PostgreSQL, repo (включая все `*Postgres` offline-командные тесты, replay/epoch, файлы и `TestOfflineAttachmentUploadKeepsThumbnailTopicOpen`), services (включая `TestPostgresOfflineWriteImportCompatibility` и импортные fixture-тесты), revocations, offline API (включая `TestOfflineSnapshotPostgresAPI`, `TestOfflineCommandPostgresAPI`, `TestOfflineCommandPostgresHostedAPI`, `TestOfflineCommandMutationsPostgresAPI`, hosted restore/consent/commercial/attachment gates). | Пройдено |
| Go race (изменённые offline-пакеты) | `go test -race ./internal/data/repo ./internal/core/services -run 'TestOffline\|TestPublishJobsTopicReuse'` | `repo` и `services` `ok` под `-race`. | Пройдено |
| Backend, сборка и vet | `go build -o api ./app/api`, `go vet ./...` | Успешно, без замечаний. | Пройдено |
| Frontend: сборка PWA | `cd frontend && pnpm run build` | `PWA build check passed: manifest icons are present with matching sizes and types.`; precache 206 entries, 6005.93 KiB; `sw.js` и `workbox-*.js` сгенерированы. | Пройдено |
| Frontend: типы и линт | `pnpm run lint:ci && pnpm run typecheck` | ESLint: 0 ошибок, одно существующее предупреждение `locales/zh-TW.test.ts` (prettier); `nuxi typecheck --noEmit` без ошибок. После правок ревью `a763106e` повторены. | Пройдено |
| Frontend: offline unit-набор после правок ревью | `pnpm exec vitest run lib/offline composables/use-maintenance-writes.test.ts --config ./test/vitest.config.ts` | 30 файлов, 281 тест прошли после вынесения общего предиката создания сущности. | Пройдено |
| Frontend: Vitest SQLite | API на SQLite без demo, `vitest --run --config ./test/vitest.config.ts --no-file-parallelism` | 72 файла, 487 тестов прошли; включая `maintenance-forms.test.ts`, все `lib/offline/*` (shared fixtures, write-store, write-sync, queue-resolution, attachment-writes-sync, template/reference sync), `parity.test.ts`, локализацию и API-интеграцию. | Пройдено |
| Frontend: Vitest PostgreSQL | API на PostgreSQL 17 без demo, тот же запуск | 72 файла, 487 тестов прошли; `parity.test.ts` сравнил локальный поиск со снимком и сервером на PostgreSQL, persistence/очередь/снимок работают с PostgreSQL. | Пройдено |
| Playwright, self-host SQLite | Полный набор против свежего backend (`--reporter=line`) | `538 passed, 1 flaky (прошёл на retry), 37 skipped, 0 failed` за 1.8 мин в Chromium, Firefox, WebKit и iphone-webkit; включая новые `offline-write-acceptance.browser.spec.ts` (сценарий цепочки — Chromium/Firefox, WebKit skipped из-за ограничения Playwright WebKit; сценарий смены пользователя — Chromium/Firefox/WebKit). Flaky-тест: существующий `mobile-header` — прошёл на retry. Пропуски — платформенные/стендовые тесты, явно помеченные в спеках. | Пройдено |
| Playwright, self-host PostgreSQL | Полный набор против свежего backend на PostgreSQL 17 | `537 passed, 2 flaky (прошли на retry), 37 skipped, 0 failed` за 1.7 мин в Chromium, Firefox, WebKit и iphone-webkit; включая новые `offline-write-acceptance.browser.spec.ts` (сценарий цепочки — Chromium/Firefox, WebKit skipped; сценарий смены пользователя — Chromium/Firefox/WebKit). Flaky-тесты: существующие `atlas-theme` и `offline-pwa-forms` (quota) — прошли на retry. | Пройдено |
| Hosted / hosted-профили | Go `TestOffline*Hosted*`, `TestOfflineCommandHosted*`, `TestOfflineAttachmentCommandHosted*`, `TestCloudHostedImportRolesAndIsolation`, hosted API-тесты; Playwright hosted UI-спеки общего набора (`hosted-analytics`, `hosted-app-keys`, `hosted-import`, `hosted-no-collections`, `hosted-notifications`, `hosted-profile-usage`) | Hosted-матрица доступа, сессий, consent/commercial/restore gates, отзыва, удаления, App keys/MCP, импорта и очереди подтверждена in-process тестами на SQLite и PostgreSQL. Перечисленные Playwright-спеки hosted-режима **мокают `/api/v1/**`** и проверяют только UI-ветки; реальный hosted-стенд с Keycloak/HTTPS и отдельный hosted-браузерный прогон офлайн-записи в этом проходе не выполнялись (см. «Пропуски»). | In-process контракты пройдены; реальный hosted-стенд не запускался |
| Импорт #204/#207/#208/#218 | `TestOfflineWriteImportCompatibilitySQLite`, `TestPostgresOfflineWriteImportCompatibility`, `TestImportHomeBoxV0271Fixture*`, `TestPostgresImportHomeBoxV0271Fixture*`, `offline-pwa-qr-ar.browser.spec.ts` (legacy origin), `legacy-label-scanning.browser.spec.ts`, `offline-pwa-reading.browser.spec.ts` (`/a/{assetId}`) | Синтетический архив HomeBox v0.27.1 с `preserveIds=true` даёт записываемый снимок: сохранённые ID, версии записей, шаблоны, обслуживание, вложения, `legacyLabelOrigins`; offline-команда `entity.update` применяется к импортированной записи под сохранённым ID на SQLite и PostgreSQL, новый снимок сохраняет старые адреса этикеток и версию. Старые копии без `write`/`legacyLabelOrigins` читаются read-only; старые `/a/...` и legacy-origin метки работают офлайн; обычный REST и импорт не сломаны. | Пройдено |
| License / hygiene | `verify-license-notices.sh`, `git diff --check` | Уведомления AGPLv3 на месте; пробельных ошибок нет. | Пройдено |

## Сквозные операции и сценарии

Новый `frontend/test/e2e/offline-write-acceptance.browser.spec.ts` выполняет на
реальном backend в отдельной коллекции цепочку:

`метка → тип объекта → шаблон → предмет из шаблона (с новой меткой и типом) →
локальное фото → запись обслуживания → массовое перемещение двух подтверждённых
предметов с конкурентным онлайн-перемещением одного из них → переподключение`.

Проверяется, что все 8 команд уходят через offline-маршруты (без REST-мутаций),
зависимые команды ждут свои зависимости, 7 команд приняты, массовая операция
даёт 1 `applied` и 1 явный `conflict` (`placement_changed`), серверный снимок
содержит согласованную цепочку, фото-байты совпадают с загруженными, а
конкурентное онлайн-значение не перезаписано. Сценарий также проверяет, что
`legacyLabelOrigins` сохраняются в записываемом снимке.

| Операция / область | Сквозной сценарий | Результат |
| --- | --- | --- |
| Предметы и места: create/update/move/delete/duplicate, формы, перезапуск без сети, потерянный ответ после commit | `offline-pwa-forms.browser.spec.ts`, `offline-pwa-actions.browser.spec.ts` | Пройдено |
| Метки и типы объектов: create/update/delete, локальный поиск и переименование | `offline-pwa-tags-types.browser.spec.ts`, новый acceptance-сценарий | Пройдено |
| Шаблоны: create/update/delete, создание предмета из шаблона, basis/version и зависимость | `offline-pwa-templates.browser.spec.ts`, новый acceptance-сценарий | Пройдено |
| Вложения: фото/документы/внешние ссылки, metadata update, primary photo, delete, отложенная загрузка, retry потерянного ответа, 413 и quota | `offline-pwa-attachments.browser.spec.ts`, новый acceptance-сценарий | Пройдено |
| Обслуживание: create/update/complete/delete, недоступная связанная запись, онлайн-only настройки уведомлений | `offline-pwa-maintenance.browser.spec.ts`, новый acceptance-сценарий | Пройдено |
| Карточки/списки: quick quantity, duplicate, delete, печать локальных QR, массовое действие с конфликтом | `offline-pwa-actions.browser.spec.ts`, новый acceptance-сценарий | Пройдено |
| Старые/скрытые копии остаются read-only; обычный REST-форма работает | `offline-pwa-forms.browser.spec.ts` (old and hidden copies…), `offline-pwa-status.browser.spec.ts` | Пройдено |
| Старые метки и `legacyLabelOrigins`; QR/AR; read-only сценарии; изоляция коллекций | `offline-pwa-qr-ar.browser.spec.ts`, `legacy-label-scanning.browser.spec.ts`, `offline-pwa-reading.browser.spec.ts`, `offline-pwa-files.browser.spec.ts`, Go `TestOffline*Isolation`/`TestOffline*Headers`/`TestOffline*Access` | Пройдено |

| Сквозной сценарий из критериев | Где проверен | Результат |
| --- | --- | --- |
| Перезапуск в авиарежиме | `offline-pwa-forms.browser.spec.ts` (реальный backend, `context.setOffline`, закрытие/открытие страницы, service worker), `offline-pwa-actions/templates/attachments`, unit cold-start/write-store | Пройдено |
| Переключение коллекций и пользователя | `offline-pwa-reading.browser.spec.ts` (выбор сохранённой коллекции, `?collection`), `offline-pwa-queue.browser.spec.ts` (A/B в одном интерфейсе и глобальный остаток), новый acceptance-сценарий (новая коллекция через селектор; браузерная смена пользователя: очередь пользователя A не отправляется под пользователем B, копия/очередь/оверлеи/outgoingFiles удаляются, серверная запись A не меняется — Chromium/Firefox/WebKit), unit `write-sync` (смена активной коллекции), `write-store`/`client` (другой пользователь/коллекция, stale tab, purge предыдущего principal) | Пройдено |
| Две вкладки | `offline-pwa-queue.browser.spec.ts` (вторая вкладка закрывает работу после удаления копии), unit `write-sync`/`write-store` (lease, takeover с тем же `commandId`, одна операция не принадлежит двум вкладкам) | Пройдено |
| Сетевые обрывы до и после commit | `offline-pwa-forms.browser.spec.ts` (локальное сохранение до сети; ответ `entity.create` сброшен после серверного commit и повторён), `offline-pwa-attachments.browser.spec.ts` (потерянный multipart-ответ после commit, повтор с тем же ID/байтами), unit retry/backoff и Go concurrent replay | Пройдено |
| Истечение сессии | `offline-pwa-queue.browser.spec.ts` (`401` сохраняет копию и очередь, UI просит войти), unit `write-sync` (session barrier), Go `401 session_unverified` | Пройдено |
| Временное и окончательное закрытие | `offline-pwa-queue.browser.spec.ts` (подтверждённая потеря доступа удаляет копию, очередь, вложения, результаты и leases), `offline-pwa-forms.browser.spec.ts` (скрытая копия read-only), unit `client`/`write-store` (временный отказ скрывает, свежий `200` возвращает, окончательный удаляет), Go hosted consent/commercial/suspended/restore/revocation | Пройдено |
| Повторное приглашение с очередью и без | `offline-pwa-queue.browser.spec.ts` (новая membership-инкарнация: перенос только допустимых существующих правок с новыми ID, исключения delete/move/bulk/uncertain; коллекция без очереди не показывает перенос), Go `membership_changed`, unit `queue-resolution`/`write-store` | Пройдено |
| Откат сервера | Go `TestOfflineSnapshotHostedRestoreRotatesJournalEpoch`, `TestOfflineSnapshotHostedRestoreWriteBasis`, `TestOfflineCommandHostedRestoreWritePaused`, `TestOfflineEpochServiceAction`, `TestSelfHostOfflineEpochRotateCLI`, repo `TestOfflineCommandReplayWindowAndEpoch*`, `TestOfflineAttachmentCommandHostedCommercialAndRestore`; unit `write-transport` (`outcome_unknown`/`epoch_closed`), `queue-review`/`write-store`; UI `offline-pwa-queue.browser.spec.ts` (неизвестное старое создание «Требует проверки», сверка/отклонение) | Пройдено |
| Квоты и отсутствие места на устройстве | `offline-pwa-forms.browser.spec.ts` (ошибка сохранения при `QuotaExceededError` без локального изменения), `offline-pwa-attachments.browser.spec.ts` (`QuotaExceededError` без локального вложения; `413` с сохранением файла до решения), unit `client`/`file-sync`/`write-store`/`write-interface`, Go `TestOfflineAttachmentUploadTooLargeCleansStaging`, `TestOfflineCommandAttachmentCommercialLimit*`, ceiling/limit tests. Отсутствие места моделируется `QuotaExceededError` IndexedDB и серверными лимитами; заполнение физического диска устройства не выполнялось (остаётся #256) | Пройдено (симуляция квоты/лимитов) |
| Совместимость импорта #204/#207/#208/#218 | Go import fixture + новые compatibility-тесты SQLite/PostgreSQL; Playwright QR/AR, legacy-labels, reading, backup kit | Пройдено |

## Замеры отправки и обновления снимка

Скрипт: [`frontend/scripts/measure-offline-pwa.mjs`](../../../../frontend/scripts/measure-offline-pwa.mjs)
(режим `MEASURE_WRITE=true`, `MEASURE_RUNS=3`; сырой JSON —
[`measurements-255.json`](measurements-255.json)). Он создаёт одноразового
пользователя и четыре коллекции через API, затем в Chromium (Playwright,
профиль **Pixel 7**, эмуляция мобильного устройства) работает через локальный
throttling-прокси. Профиль сети применяется к ответам `/api/v1/offline/*`:
задержка **40 мс**, скорость **9 Мбит/с** вниз; CPU замедлен в **4 раза** через
CDP. Оболочка PWA уже загружена до измеряемых действий.

В режиме `MEASURE_WRITE=true` для каждой коллекции копия с файлами
готовится один раз (`save` + выбор типов/загрузка оригиналов; эти величины
в таблицу #255 не входят — read-only замеры `firstSave`/`origins`/`refresh`
по-прежнему выполняются скриптом без `MEASURE_WRITE` и записаны в приёмке
#178). Затем три раза измеряются:

- **Отправка команды (`writeSend`)** — сохранение правки названия предмета
  офлайн, затем переподключение (событие `online`, одновременно идёт
  foreground-проверка снимка и отправка очереди). Время `accepted` — от
  переподключения до статуса «Принято сервером»; `settled` — до завершения
  одновременного обновления снимка. В запросах фазы учитываются и `POST
  /commands` (ответ ~1–2 КБ), и автоматический `GET /snapshot` (полный снимок).
- **Обновление после команды (`writeRefresh`)** — явный клик «Обновить» на
  `/offline` после принятия; ровно один запрос полного снимка, файлы не
  перекачиваются.

Состав коллекций (те же 220/2 100 сущностей и метки, что в read-only приёмке,
плюс варианты без файлов):

| Коллекция | Сущностей | Меток | Вложения | Снимок, Б | Вложения, Б |
| --- | ---: | ---: | --- | ---: | ---: |
| `typical` (с файлами) | 220 (200 предметов + 20 мест) | 10 | 20 фото (оригиналы 4 531 160 + миниатюры 928 440), 10 документов (327 680) | 195 843 | 5 787 280 |
| `typicalNoFiles` (без файлов) | 220 | 10 | 0 | 181 127 | 0 |
| `large` (с файлами) | 2 100 (2 000 предметов + 100 мест) | 50 | 50 фото (оригиналы 11 327 900 + миниатюры 2 321 100), 50 документов (1 638 400) | 1 766 943 | 15 287 400 |
| `largeNoFiles` (без файлов) | 2 100 | 50 | 0 | 1 723 585 | 0 |

| Коллекция | Действие | Запросов | Байт ответов (медиана) | Время, медиана (мин–макс) |
| --- | --- | ---: | ---: | ---: |
| `typical` (с файлами) | Отправка команды: до «Принято сервером» (`accepted`) | 2 (команда + авто-снимок) | 197 799 (команда 1 948 + снимок 195 843 + заголовки/обвязка) | 360 мс (352–371) |
| `typical` (с файлами) | Та же отправка: до завершения авто-обновления (`settled`) | 2 | 197 799 | 664 мс (659–678) |
| `typical` (с файлами) | Явное обновление снимка (`writeRefresh`) | 1 (только снимок) | 195 851 | 619 мс (581–646) |
| `typicalNoFiles` (без файлов) | Отправка команды (`accepted`) | 2 | 182 477 (команда 1 342 + снимок 181 127) | 342 мс (324–347) |
| `typicalNoFiles` (без файлов) | Отправка команды (`settled`) | 2 | 182 477 | 654 мс (632–656) |
| `typicalNoFiles` (без файлов) | Явное обновление снимка (`writeRefresh`) | 1 | 181 135 | 579 мс (575–579) |
| `large` (с файлами) | Отправка команды (`accepted`) | 2 | 1 768 900 (команда 1 950 + снимок 1 766 943) | 1 662 мс (1 656–1 701) |
| `large` (с файлами) | Отправка команды (`settled`) | 2 | 1 768 900 | 4 389 мс (4 352–4 438) |
| `large` (с файлами) | Явное обновление снимка (`writeRefresh`) | 1 | 1 766 951 | 3 621 мс (3 338–3 694) |
| `largeNoFiles` (без файлов) | Отправка команды (`accepted`) | 2 | 1 724 937 (команда 1 344 + снимок 1 723 585) | 1 652 мс (1 612–1 851) |
| `largeNoFiles` (без файлов) | Отправка команды (`settled`) | 2 | 1 724 937 | 3 974 мс (3 928–4 162) |
| `largeNoFiles` (без файлов) | Явное обновление снимка (`writeRefresh`) | 1 | 1 723 593 | 2 955 мс (2 953–3 005) |

Примечание: `accepted` для `large` больше, чем `typical`, хотя ответ команды
всего ~2 КБ: на 2 100 сущностях само применение результата и пересчёт
локального представления/оверлея в IndexedDB под CPU 4× занимают ~1,3 с сверх
сети. В `settled` и `writeRefresh` входит загрузка полного снимка (1,7 МБ).
Объём команды в ответе на `large` — 1 950 Б, снимок — 1 766 943 Б (разница
~906×); на `typical` — 1 948 Б против 195 843 Б (~100×).

Факты и вывод по дельта-синхронизации:

- Полный снимок метаданных стоит **~0,2 МБ для 220 сущностей** и
  **~1,7 МБ для 2 100 сущностей**; наличие файлов в коллекции меняет размер
  снимка лишь на ~15 КБ (typical) / ~43 КБ (large), то есть ~8% / ~2,5%:
  снимок определяется метаданными, а не файлами.
- Отправка одной доменной команды — это **1 запрос `POST /commands` с
  ответом ~1–2 КБ**; при переподключении клиент одновременно (в рамках
  контракта foreground-синхронизации) отправляет команду и обновляет полный
  снимок. Принятие команды занимает **0,34–0,36 с** на типовой и
  **1,65–1,66 с** на большой коллекции; завершение одновременного обновления
  снимка — 0,65 с и ~4,0–4,4 с соответственно.
- Явное обновление после команды делает ровно **1 запрос снимка** и не
  перекачивает файлы; на большой коллекции это ~3,0–3,6 с (2,1 тыс.
  сущностей, 4G 9 Мбит/с, CPU 4×, Pixel 7). Наличие скачанных оригиналов
  файлов не влияет на число запросов и объём обновления снимка (кроме
  небольшого роста метаданных вложений).
- Разница между размером ответа команды (~2 КБ) и временем `accepted`
  (1,66 с на большой коллекции) включает сетевую задержку/троттлинг и
  клиентскую обработку под CPU 4×; отдельного инструментирования клиентских
  фаз (IndexedDB/оверлей) в этом прогоне не было, поэтому раскладывать эту
  разницу на компоненты по этим данным нельзя.
- **Вывод:** согласованного порога производительности нет (в #169 он не
  задан). На измеренном масштабе полные снимки дают ~0,6 с обновления на
  типовой и ~3,0–3,6 с на большой коллекции; отправка команды не становится
  узким местом по объёму (1–2 КБ). Для v1 **полных снимков достаточно**, и
  отдельная дельта-синхронизация не требуется, чтобы приёмка считалась
  пройденной. Если продукт введёт целевой бюджет обновления большой
  коллекции заметно ниже ~3 с (например, 1–2 с) или коллекции существенно
  больше 2 100 сущностей, дельта-синхронизация станет оправданной; это
  решение по порогу/масштабу, а не вывод из отсутствующего SLA. Замеры —
  ориентир на синтетическом профиле, не SLA.

## Найденные дефекты и ограниченные исправления

### 1. Запись обслуживания на локально созданном из шаблона/дубликате предмете

Обнаружено новым сквозным сценарием: `maintenance.create` для предмета,
созданного командой `entity.createFromTemplate`, не получал зависимость от
команды создания предмета. При одновременной отправке независимых команд
обслуживание уходило раньше создания и возвращало `record_missing`, оставаясь
в `conflict` без локального изменения. Причина: `pendingEntityCreateDependencies`
в `frontend/lib/offline/maintenance-forms.ts` учитывал только `entity.create`.
Исправление ограниченное: зависимость теперь учитывает также
`entity.createFromTemplate` и `entity.duplicate` (оба создают локальную запись
предмета); предикат создания сущности вынесен в общий
`isOfflineEntityCreationOperation` (`write-queue.ts`) и переиспользован в
`maintenance-forms.ts`, `entity-forms.ts`, `attachment-writes.ts`. Добавлен
unit-тест на оба вида. Проверено, что с прежним предикатом (`entity.create`
только) тест падает: `1 failed | 11 passed` (`expected [] to deeply equal
['pending-entity.createFromTemplate']`), с исправлением — `12 passed`. Новый
сквозной сценарий подтверждает, что обслуживание применяется после создания
предмета.

### 2. Офлайн-загрузка вложения отключала общий поток миниатюр

Обнаружено при последовательных REST- и offline-загрузках вложений в одном
процессе (замерный скрипт после приёмочного сценария): после принятой
`attachment.createFile` последующая обычная REST-загрузка вложения падала с
`500 pubsub: Topic has been Shutdown`, потому что
`notifyOfflineAttachmentCreated` вызывал `topic.Shutdown(ctx)` для общего
singleton-топика `mem://`. Тот же класс дефекта уже исправлялся для экспорта
(#1592). Исправление ограниченное: удалён `Shutdown` в
`backend/internal/data/repo/repo_offline_attachment_upload.go`; добавлен
регрессионный тест `TestOfflineAttachmentUploadKeepsThumbnailTopicOpen`
(подтверждено, что с возвращённым `Shutdown` тест падает по таймауту второго
сообщения, с исправлением проходит). Затронуты оба развёртывания с
`mem://`-pubsub по умолчанию.

### 3. Скрипт замеров отставал от экрана настроек файлов

`frontend/scripts/measure-offline-pwa.mjs` искал переключатели типов файлов на
карточке `/offline`, хотя после #175 они находятся на `/offline/files`.
Скрипт обновлён: открывает экран файлов, выбирает типы там и возвращается на
`/offline` для замера обновления; добавлены режим `MEASURE_WRITE`, коллекции
без файлов, измерение отправки и обновления после команды. Это инструмент
приёмки, не продуктовый дефект.

## Пропуски и что они не доказывают

| Пропуск | Причина / что остаётся |
| --- | --- |
| Физические iPhone и Android | У агента нет физических устройств; автоматические Playwright/Go/Vitest проверки не заменяют прогон #256. Проверка на устройствах остаётся блокером включения офлайн-записи по умолчанию и закрытия карты #240. |
| WebKit в новом `offline-write-acceptance` | Playwright WebKit в эфемерном контексте не сохраняет `Blob` в IndexedDB (локальная загрузка фото возвращает `storage_error`); это ограничение среды Playwright, отмечено в спеке и не проявляется в Chromium/Firefox. Физический WebKit проверяется в #256; отдельные офлайн-сценарии вложений/файлов также явно пропускают WebKit по той же причине. |
| Реальный hosted-стенд (Docker/Keycloak/HTTPS) и hosted-браузерный прогон офлайн-записи | В этом проходе hosted-контракты проверены in-process Go-тестами на SQLite/PostgreSQL и UI-спеками hosted-режима с мокнутым API; реальный `stand/hosted-*` стенд и hosted-браузерный сценарий офлайн-записи не запускались. Для полной hosted-приёмки нужен отдельный прогон на тестовом стенде, не production. |
| Полный `./app/api` с `TEST_POSTGRES_URL` без фильтра | На проверяемой базе `1cbce021` содержит несвязанный с офлайн-записью baseline-дефект `TestPreparationCancellationIsJournaled` (SQLite-синтаксис `datetime('now')` при PostgreSQL-журнале); заведена отдельная задача [#271](https://github.com/dmitriy-konovalov/thingatlas/issues/271). В CI PostgreSQL-прогон `app/api` фильтруется по именам тестов. Офлайн-тесты `app/api` на PostgreSQL запускались через `-run 'TestOffline'` и прошли; полный SQLite `go test ./...` прошёл. |
| `task generate` / изменения схемы | Схема, миграции и OpenAPI не менялись; генератор не запускался. `task` в окружении не установлен, как и в предыдущей приёмке #178. |
| Реальная производительность на устройстве и вытеснение хранилища | Замеры синтетические (Pixel 7, CPU 4×, 4G-профиль), не SLA; квоты и отсутствие места проверены через смоделированные `QuotaExceededError` и серверные лимиты, а не заполнением физического диска. |

## Физические устройства (#256)

| Устройство | ОС / браузер | Дата | Результат |
| --- | --- | --- | --- |
| iPhone | iOS / Safari PWA | — | Ожидает прогона #256 |
| Android | Android / Chrome PWA | — | Ожидает прогона #256 |

Критических дефектов проверяемого среза, мешающих автоматическому прогону,
после двух ограниченных исправлений выше не осталось. Блокер включения —
подтверждение на физических iPhone и Android в #256 (холодный запуск, камера,
фон, реальные квоты/вытеснение хранилища и производительность).
