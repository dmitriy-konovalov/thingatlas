# Приёмка офлайн-PWA: матрица проверок, замеры и совместимость с HomeBox

> Документ фиксирует приёмку read-only офлайн-ядра #170–#177. Контракт
> офлайн-записи и обновлённое решение зафиксированы в #241:
> [ADR 0024](adr/0024-offline-write-queue.md) и
> [контракт v1, раздел «Offline writes»](offline-pwa-v1.md#offline-writes);
> автоматическая приёмка записи #255 записана в
> [`docs/agents/evidence/255/README.md`](agents/evidence/255/README.md), а
> физическая проверка остаётся в #256.

Статус: **автоматическая приёмка выполнена 21.12.2026** на срезе
`origin/main` `d7dd138c` (задачи #170–#177, карта #169), ветка приёмки
`feat/178-offline-pwa-acceptance`. **22.12.2026** проведена физическая
проверка на iPhone 13 Pro и зарегистрированы новые дефекты
[#192](https://github.com/dmitriy-konovalov/thingatlas/issues/192),
[#193](https://github.com/dmitriy-konovalov/thingatlas/issues/193),
[#194](https://github.com/dmitriy-konovalov/thingatlas/issues/194),
[#195](https://github.com/dmitriy-konovalov/thingatlas/issues/195). Ранее
найденные
[#187](https://github.com/dmitriy-konovalov/thingatlas/issues/187) и
[#188](https://github.com/dmitriy-konovalov/thingatlas/issues/188) исправлены
PR
[#191](https://github.com/dmitriy-konovalov/thingatlas/pull/191) и
[#190](https://github.com/dmitriy-konovalov/thingatlas/pull/190).

## Автоматическая приёмка офлайн-записи #255 (26.12.2026)

Полный отчёт с командами, матрицей сценариев, составом коллекций и замерами:
[`docs/agents/evidence/255/README.md`](agents/evidence/255/README.md). Срез
проверен на базе `main` `1cbce021` поверх ветки
`feat/255-offline-write-acceptance`: Go-тесты на SQLite и PostgreSQL, Vitest
на SQLite и PostgreSQL, полный Playwright на self-host SQLite и PostgreSQL,
hosted-контракты in-process, совместимость импорта #204/#207/#208/#218.

Сквозной сценарий
[`offline-write-acceptance.browser.spec.ts`](../frontend/test/e2e/offline-write-acceptance.browser.spec.ts)
на реальном backend проходит цепочку «метка → тип → шаблон → предмет → фото →
обслуживание» и массовое перемещение с конкурентным онлайн-конфликтом. В ходе
приёмки найдены и исправлены два ограниченных интеграционных дефекта:
зависимость `maintenance.create` от `entity.createFromTemplate`/`entity.duplicate`
и `Shutdown` общего `mem://`-топика миниатюр после офлайн-загрузки вложения.

Замеры в Chromium (Pixel 7, сеть 4G: 40 мс / 9 Мбит/с на `/api/v1/offline`,
CPU 4×, медиана 3 прогонов; `MEASURE_WRITE=true`):

| Коллекция | Снимок, Б | Отправка: принято (мин–макс) | Отправка: с авто-обновлением | Обновление снимка (`Обновить`) |
| --- | ---: | ---: | ---: | ---: |
| Типовая, 220 сущностей, с файлами | 195 843 | 360 мс (352–371) | 664 мс | 619 мс (1 запрос, 195 851 Б) |
| Типовая, 220 сущностей, без файлов | 181 127 | 342 мс (324–347) | 654 мс | 579 мс (1 запрос, 181 135 Б) |
| Большая, 2 100 сущностей, с файлами | 1 766 943 | 1 662 мс (1 656–1 701) | 4 389 мс | 3 621 мс (1 запрос, 1 766 951 Б) |
| Большая, 2 100 сущностей, без файлов | 1 723 585 | 1 652 мс (1 612–1 851) | 3 974 мс | 2 955 мс (1 запрос, 1 723 593 Б) |

Ответ доменной команды — 1–2 КБ, полный снимок — 0,18–1,77 МБ; наличие файлов
меняет размер снимка на ~2,5–8%. **Полных снимков достаточно для v1**:
планировать дельта-синхронизацию ради текущих порогов не требуется; она нужна
только при коллекциях существенно больше 2 100 сущностей или жёстком бюджете
обновления < 1–2 с. Физические iPhone и Android остаются блокером включения
записи в #256.

## Решение по выпуску

Read-only офлайн-ядро работает для self-host и hosted-контрактов по
автоматическим проверкам: сохранение и обновление копии, статусы
«Онлайн / Офлайн / Синхронизация», запрет записи, локальные карточки, дерево
мест, поиск, QR/AR-маршруты с синтетической камерой и вложения. Онлайн-контракты
не изменились: OpenAPI добавляет только четыре новых маршрута, полный Go,
Vitest и Playwright проходят. Физическая проверка iPhone 13 Pro подтвердила
базовое чтение данных и фото, но выявила дефекты индикатора, миниатюр карточек,
возврата из фона без сети и холодного запуска.

**Карту #169 пока не закрывать.** До выпуска нужно:

1. Исправить найденные на физическом устройстве #192–#195 (направление
   вращения иконки синхронизации, зависание статуса при возврате без сети,
   миниатюры на карточках офлайн, готовность оболочки для холодного запуска и
   требование HTTPS для service worker). Подготовлены отдельные PR
   [#196](https://github.com/dmitriy-konovalov/thingatlas/pull/196),
   [#197](https://github.com/dmitriy-konovalov/thingatlas/pull/197),
   [#198](https://github.com/dmitriy-konovalov/thingatlas/pull/198),
   [#199](https://github.com/dmitriy-konovalov/thingatlas/pull/199).
2. Повторно выполнить приёмочные сценарии на физическом iPhone и физическом
   Android по инструкции в
   [`docs/offline-pwa-client.md`](offline-pwa-client.md#real-device-acceptance-scenarios-for-178)
   и внести результаты в таблицу ниже. Перед холодным запуском убедиться, что
   на `/offline` карточка «Холодный запуск без сети» показывает готовность, а
   PWA открыта по HTTPS (или на `localhost`). Playwright и Xcode Simulator
   этот сценарий не заменяют.

Порог производительности в #169 не согласован; ниже зафиксированы базовые
измерения, а не обещание SLA.

## Расширение контракта #204: `legacyLabelOrigins`

Карта [#204](https://github.com/dmitriy-konovalov/thingatlas/issues/204) и
[ADR 0023](adr/0023-collection-import-and-legacy-label-origins.md) добавили в
контракт офлайн-снимка поле `collection.legacyLabelOrigins` — нормализованный
список прежних адресов этикеток коллекции (API `legacyLabelOrigins`, UI
«Прежние адреса этикеток»). Оно нужно, чтобы QR/AR-сканер и офлайн-резолвер
принимали старые адреса `/item/<uuid>`, `/location/<uuid>`, `/a/<assetId>` и
`/assets/<assetId>` и открывали объект в текущей коллекции без сети; чужие
origin'ы и прочие пути отклоняются. Старые сохранённые снимки без этого поля
читаются как пустой список.

Задачи реализации и приёмки этого расширения: #207 (поле в снимке и
валидаторе), #208 (QR/AR и офлайн-резолвер) и #218 (приёмка на стенде). В
таблице ниже зафиксирован предыдущий срез `origin/main` `d7dd138c` до #207 и
#208; после их влития в матрицу нужно добавить отдельные проверки поля
снимка, обратной совместимости старых снимков и старых адресов этикеток.

## Окружение проверки

| Что | Значение |
| --- | --- |
| ОС | macOS arm64 (21.12.2026) |
| Go | 1.27.4 |
| Node / pnpm | 24.15.0 / 10.28.0 (поле `packageManager` — `pnpm@10.28.0`) |
| Playwright | 1.63.0, Chromium / Firefox / WebKit |
| Xcode / Simulator | Xcode 27.3 (27C47), iOS 26.5 (runtime `23F77`), iPhone 17 Pro (`EF5AF703-9AB7-4A42-976F-00D8C24EF1D2`) |
| PostgreSQL | `postgres:17-alpine` в Docker, отдельная одноразовая БД для тестов |
| SQLite | файл `.data/homebox.db` / `.data/measure.db` (тестовые БД, не production) |
| Production | не использовался |

## Матрица проверок

| Область | Команда / стенд | Факт | Статус |
| --- | --- | --- | --- |
| Backend, SQLite | `cd backend && TMPDIR=/tmp go test ./...` | Все пакеты `ok`, включая `app/api`, `internal/core/services`, `internal/data/repo`, `internal/data/migrations`, `internal/data/revocations`, `internal/data/search`. `TMPDIR=/tmp` нужен на macOS только из-за длины пути Unix-сокета в несвязанном `TestActivationListenerReturnsUnixSocket`; с обычным `TMPDIR` падает ожидаемо только этот тест. | Пройдено |
| Backend, PostgreSQL | Поднять одноразовый `postgres:17-alpine`, затем `TEST_POSTGRES_URL='postgres://postgres:thingatlas-test@127.0.0.1:55439/postgres?sslmode=disable' TMPDIR=/tmp go test -p 1 -count=1 ./internal/data/migrations ./internal/data/repo ./app/api ./internal/data/revocations` | Все пакеты `ok`: миграции (SQLite/PostgreSQL), repo, API, журнал отзывов. Включая `TestOfflineSnapshotPostgresAPI`, `TestOfflineSnapshotSingleReadPointPostgres`, `TestOfflineSnapshotPostgresComposition`; офлайн-изменение #170–#177 не добавляет Goose-миграций. | Пройдено |
| Frontend: сборка PWA | `cd frontend && pnpm run build` | `PWA build check passed: manifest icons are present with matching sizes and types.`; Workbox precache: 194 entries, 5586.34 KiB, `sw.js` и `workbox-*.js` сгенерированы. | Пройдено |
| Frontend: типы и линт | `cd frontend && pnpm run lint:ci && pnpm run typecheck` | `eslint --max-warnings 1`: 0 ошибок, одно существующее предупреждение `locales/zh-TW.test.ts` (prettier); `nuxi typecheck --noEmit` без ошибок. | Пройдено |
| Frontend: интеграция SQLite | `cd backend && go build -o api ./app/api`, запустить `./api` с SQLite, затем `cd frontend && pnpm run test:ci` | 48 файлов, 285 тестов прошли; включая `lib/offline/*`, `parity.test.ts`, бэкап-комплект, PWA cache/manifest/icons, локализацию. | Пройдено |
| Frontend: интеграция PostgreSQL | Запустить `./api` с `HBOX_DATABASE_DRIVER=postgres` на PostgreSQL 17 и `cd frontend && pnpm run test:ci` | 48 файлов, 285 тестов прошли; `parity.test.ts` сравнил локальный поиск со снимком и серверным запросом на PostgreSQL. | Пройдено |
| Playwright, полный набор | `E2E_BASE_URL=http://localhost:7748 pnpm exec playwright test -c ./test/playwright.config.ts --reporter=line` (свежий demo-backend) | **389 passed, 25 skipped, 0 failed** за 1.1 мин: Chromium, Firefox, WebKit и iphone-webkit. Пропуски — платформенные/стендовые тесты, явно помеченные в спеках. | Пройдено |
| Расширение контракта #204: `legacyLabelOrigins` | Контракт: `docs/offline-pwa-v1.md`, `docs/offline-pwa-client.md`, этот документ; задачи #207/#208/#218 | Поле `collection.legacyLabelOrigins` описано в контракте снимка: список нормализованных прежних origin'ов, старые снимки без поля читаются как `[]`, QR/AR и офлайн-резолвер принимают старые адреса только перечисленных origin'ов и только для `/item/<uuid>`, `/location/<uuid>`, `/a/<assetId>` и `/assets/<assetId>`. Реализация и приёмочный прогон относятся к #207, #208 и #218 и в срезе ниже ещё не выполнялись. | Контракт обновлён; проверки ожидаются в #207/#208/#218 |
| Сквозной офлайн-путь | Playwright: `offline-pwa-reading.browser.spec.ts`, `offline-pwa-files.browser.spec.ts`, `offline-pwa-qr-ar.browser.spec.ts`, `offline-pwa-status.browser.spec.ts`, `backup-kit.browser.spec.ts`; полный набор выше | Карточки, дерево мест, список, сохранённый запрос, переключение коллекций, локальный поиск (фильтры/сортировки/пагинация/цена), QR-метки UUID и старые `/a/...`, неоднозначность, явная коллекция, AR-оверлей, скан через встроенный сканер (Chromium, fake camera), холодный офлайн-старт, сохранение фото/файла из локальной копии, отключение офлайна офлайн, бэкап-комплект CSV/ZIP — PASS. В WebKit ожидаемо пропущены холодный старт SW и fake-camera сканер (помечены в спеках). | Пройдено |
| Частичная загрузка, место, сессия, доступ | Vitest (`client.test.ts`, `file-sync.test.ts`, `backup-kit.test.ts`, `search.test.ts`, `files.test.ts`, `guard.test.ts`), Go offline API-тесты | Покрыты: прерванная/неполная загрузка и атомарная замена, сохранение последней копии, нехватка квоты и возобновление, `401`/сессия без удаления копии, временный отказ (hide до подтверждения), окончательный отказ (удаление), журнал отзыва, consent-gate, restore-gate, смена пользователя/коллекции, явный выход без сети, отсутствие очереди записи, внешние ссылки только метаданными, `Cache-Control: no-store`. Все 285 Vitest-тестов и Go-тесты прошли. | Пройдено |
| Hosted / self-host профили | Go: `offline_snapshot_test.go`, `offline_files_test.go`, `offline_backup_kit_test.go` (`TestOffline*HostedOutcomes`, `HostedDeletionAndAppKey`, `HostedConsentGate`, `HostedRestore`, `HostedJournalRevocation`, `HostedRevocationAndDeletion`, `HostedRestoreFileGate`; self-host access/headers/isolation/mid-stream отказ); self-host браузерные прогоны выше | Hosted-матрица и self-host-контракты подтверждены in-process тестами на SQLite и PostgreSQL; production не использовался. Отдельный полный Docker-стенд `stand/hosted-readiness/run.sh` с Keycloak в этом проходе **не запускался** (см. «Пропуски»). | Автотесты пройдены; стенд не запускался |
| Независимый резервный комплект | `backup-kit.browser.spec.ts`, Go `offline_backup_kit_test.go`, `backup-kit.test.ts` | CSV и ZIP создаются только явным онлайн-запросом, ZIP — только с явно выбранными оригиналами; внешние ссылки не входят. Добавлен и пройден в Chromium/Firefox/WebKit тест `keeps downloads readable after clearing browser storage without creating an offline copy`: скачанные CSV и ZIP читаются с диска после очистки `localStorage`, `sessionStorage`, cookies, кэшей и IndexedDB и после закрытия страницы; в IndexedDB `copies` — 0 записей (офлайн-копия не создана). Снимок читается только для списка оригиналов ZIP и не сохраняется как копия. Все 15 тестов `backup-kit.browser.spec.ts` прошли. | Пройдено |
| Xcode iOS Simulator: установка | iPhone 17 Pro, iOS 26.5. Safari → «Ещё» → «Поделиться» → «Показать больше» → «Добавить на экран „Домой“»; переключатель «Открыть как веб-приложение» включён; имя «Атлас вещей»; «Добавить». `xcrun simctl io booted screenshot ...` | В `data/Library/WebClips/*.webclip/Info.plist`: `Title=Атлас вещей`, `URL=http://localhost:7745/home`, `FullScreen=true`. После установки standalone-приложение открыло форму входа (отдельное хранилище от Safari), вход выполнен внутри PWA. | Пройдено |
| Xcode iOS Simulator: запуск без адресной строки | Запуск иконки с домашнего экрана; проверка accessibility-дерева `com.apple.webapp` | В дереве нет `TabBarItemTitle` и `MoreMenuButton` Safari; WebView занимает экран 402×874, заголовок standalone-приложения. | Пройдено |
| Xcode iOS Simulator: офлайн-копия и IndexedDB | `http://localhost:7745/offline` в PWA: «Сохранить офлайн», затем выбрать тип «Фото» и поштучно `offline-note.txt`; `xcrun simctl terminate booted com.apple.webapp`, остановить локальный backend, запустить иконку заново | После сохранения: «Данные готовы», миниатюра сохранена автоматически, после выбора — «Файлы готовы», 6.5 KB из 6.5 KB. После kill процесса и повторного холодного запуска без сервера: статус «Офлайн», те же сохранённые предметы и данные из IndexedDB; вкладка «Места хранения» открывает дерево (`Места хранения`, `Attic`). | Пройдено |
| Xcode iOS Simulator: три состояния | Онлайн после сохранения; офлайн после остановки backend; синхронизация — локальный прокси на 7745 → backend 7746 с задержкой ответа `/snapshot` 8 с, перезапуск PWA | Наблюдались «Онлайн», затем «Офлайн» и «Синхронизация» на перезапуске с задержанным снимком, затем автоматический переход в «Онлайн» после ответа. | Пройдено |
| Xcode iOS Simulator: запрет записи офлайн | Карточка предмета офлайн; плюс Playwright `offline-pwa-status` | В офлайн-карточке кнопки создания вложенного предмета, дополнительные действия и изменения количества `Disabled`; редактируемых полей и доступных write-действий нет. Прямой `GET /item/:id/edit` в Playwright перенаправляет на карточку, форма «Сохранить» отсутствует, массив исходящих write-запросов пуст. В Simulator прямой URL отдельно не открывался. | Пройдено (UI — Simulator, прямой URL — Playwright) |
| Xcode iOS Simulator: локальный поиск | Офлайн-поиск в PWA по запросу `Ecolink` | «Найдено: 1», карточка `Ecolink Z-Wave PIR Motion Sensor` открывается из локальной копии. | Пройдено |
| Xcode iOS Simulator: файлы | Офлайн-карточка предмета: «Фото»; у `offline-note.txt` — «Скачать» и «Открыть» | Фото открылось в диалоге из IndexedDB (`atlas-photo.png`). «Скачать» открыло встроенный просмотр документа `offline-note.txt` (44 Б) без сети. «Открыть» не открыло файл (дефект #188). Суммы стоимости показывают «Загрузка…» (дефект #187). | Частично: файлы читаются, найден #188 |
| Xcode iOS Simulator: ограничения | Не проверялись в Simulator | Камера, QR/AR, реальная производительность, фоновое поведение, вытеснение хранилища и ограничения iOS. В Simulator нет камеры/датчиков; Playwright с fake camera и synthetic AR не заменяет физическое устройство. | Не проверено — физическое устройство |
| Физические iPhone и Android | Инструкция: [`docs/offline-pwa-client.md`](offline-pwa-client.md#real-device-acceptance-scenarios-for-178) | У агента нет физических устройств в этой среде; сценарий не выполнялся. Инструкция опубликована, приёмка оставлена открытой до результата человека. | Ожидает человека |

## Замеры первой загрузки и обновления

Скрипт: [`frontend/scripts/measure-offline-pwa.mjs`](../frontend/scripts/measure-offline-pwa.mjs).
Он создаёт одноразового пользователя и две коллекции через API, затем в
Chromium (Playwright, профиль устройства **Pixel 7**, эмуляция мобильного
устройства) открывает реальный экран `/offline` через локальный
throttling-прокси. Профиль сети применяется к ответам `/api/v1/offline`
(снимок и файлы): задержка **40 мс**, скорость **9 Мбит/с** вниз; CPU
замедлен в **4 раза** через CDP. Оболочка PWA уже загружена до начала замера;
статический shell в замер не входит. Время — от клика до готовности данных и
файлов в UI (включая IndexedDB и отрисовку), медиана и диапазон по 3 прогонам;
байты — сумма `Content-Length` ответов `/api/v1/offline`.

Команда (backend на одноразовой SQLite-базе, например `HBOX_WEB_PORT=7747`):

```bash
cd frontend
MEASURE_BASE_URL=http://127.0.0.1:7747 MEASURE_RUNS=3 \
  MEASURE_OUTPUT=/tmp/offline-pwa-measurements.json \
  node scripts/measure-offline-pwa.mjs
```

Состав коллекций:

- **Типовая**: 220 сущностей (200 предметов + 20 мест), 10 меток; 20 фото с
  оригиналами 226 558 Б каждый и миниатюрами 46 422 Б; 10 документов по
  32 768 Б. Итого вложения: 5 787 280 Б (оригиналы фото 4 531 160 Б,
  миниатюры 928 440 Б, документы 327 680 Б); снимок 174 497 Б.
- **Большая**: 2 100 сущностей (2 000 предметов + 100 мест), 50 меток; 50 фото
  (оригиналы 11 327 900 Б, миниатюры 2 321 100 Б); 50 документов
  (1 638 400 Б). Итого вложения: 15 287 400 Б; снимок 1 584 490 Б.

| Коллекция | Действие | Запросов | Байт ответов | Время, медиана (мин–макс) |
| --- | --- | ---: | ---: | ---: |
| Типовая | Первая загрузка: снимок + все миниатюры по умолчанию | 21 | 1 102 937 | 2 297 мс (2 297–2 434) |
| Типовая | Догрузка оригиналов: типы «Фото» + «Вложение» | 30 | 4 858 840 | 7 205 мс (7 165–7 667) |
| Типовая | Обновление (`Обновить`): только снимок, файлы уже готовы | 1 | 174 497 | 372 мс (369–420) |
| Большая | Первая загрузка: снимок + все миниатюры по умолчанию | 51 | 3 905 590 | 18 688 мс (18 519–19 100) |
| Большая | Догрузка оригиналов: типы «Фото» + «Вложение» | 100 | 12 966 300 | 52 388 мс (52 093–53 492) |
| Большая | Обновление (`Обновить`): только снимок, файлы уже готовы | 1 | 1 584 490 | 2 199 мс (2 150–2 228) |

Факты:

- По умолчанию сохраняются все доступные миниатюры; первая загрузка не
  скачивает оригиналы без выбора типов/файлов.
- Выбор типов «Фото» и «Вложение» догружает ровно 20/30 и 50/50 оригиналов
  для типовой и большой коллекции; каждый файл — отдельный запрос.
- Обновление готовой копии с неизменными вложениями делает ровно **1** запрос
  снимка и не перекачивает файлы; объём равен размеру снимка. Изменение данных
  на сервере использует тот же маршрут и полный снимок (объём меняется на
  размер изменённых записей), а foreground-проверка при возврате связи
  перезапускает этот же сценарий; в Simulator переход «Синхронизация → Онлайн»
  с обновлённым снимком подтверждён отдельно.
- Длительность включает CPU 4×, последовательные запросы файлов и запись в
  IndexedDB; это не бенчмарк разных устройств. Порог в #169 не задан.

## Сравнение diff с `main` и правила HomeBox

Проверяемый продуктовый diff #170–#177 относительно последнего `main` до
офлайн-PWA (`f14fbc35`): 124 файла, +24 930 / −632 строки. Ветка приёмки
поверх `origin/main` `d7dd138c` не меняет продуктовый код (только эта
матрица, инструкция для физических устройств, скрипт замеров и тесты
Playwright).

**Что изменилось в общих файлах (точки для будущих слияний HomeBox):**

- Backend: `backend/app/api/routes.go` — регистрация 4 маршрутов
  `/offline/...` и ветка `Cache-Control: no-store` для них в middleware
  (обычные self-host ответы по-прежнему получают `X-ThingAtlas-Offline-Cache:
  allowed`); `backend/internal/data/repo/repo_group.go` — отдельный метод
  проверки членства для offline; новые обработчики/сервис/repo вынесены в
  `offline.go`, `v1_ctrl_offline.go`, `service_offline*.go`,
  `repo_offline_snapshot.go`. `middleware_app_keys_test.go` добавляет новые
  offline-пути в проверку отказа App keys (они не входят в allowlist).
- Frontend: `nuxt.config.ts` (precache shell + `NetworkOnly` для
  `/api/v1/offline`), `middleware/auth.ts` (офлайн-ветка и запрет write/admin
  маршрутов), `layouts/default.vue` (статус/notice/read-only переключатели),
  `composables/use-api.ts` и `lib/requests/requests.ts` (guard записи),
  `pages/item|location|search|home|assets|a|tag|template|profile` и
  `components/Item|Location|Scanner|Collection|App|ui` (переход на
  `useCollectionReader` и локальные вложения/сканер/AR), `stores/*`,
  локали, `package.json`/`pnpm-lock.yaml` (`zxing-wasm`, `uqr`,
  `fake-indexeddb`), `scripts/verify-pwa-build.mjs`, `workers/barcode-detector.ts`.
  Основной новый код изолирован в `frontend/lib/offline/`,
  `frontend/composables/use-offline-mode.ts`,
  `use-collection-reader.ts`, `use-offline-collection-files.ts`,
  `pages/offline.vue`.
- Документы: `docs/offline-pwa-v1.md`, `docs/offline-pwa-client.md`,
  `docs/adr/0022-offline-collection-copies.md`, `GLOSSARY.md`; в
  `.github/instructions/frontend.instructions.md` зафиксировано исключение для
  типизированных offline-транспортов (`source.ts`, `backup-kit.ts`).

**Проверка сохранения старых онлайн-контрактов:**

- OpenAPI (`docs/public/api/openapi-3.0.json`, сравнение `f14fbc35` →
  `d7dd138c`): было 112 операций, стало 116; добавлены только
  `GET /v1/offline/collections/{collectionId}/snapshot`,
  `GET .../files/{fileId}`, `GET .../backup-kit.csv`,
  `POST .../backup-kit.zip`; удалённых и изменённых операций — **0**.
  Схемы: +8 `Offline*`, удалённых/изменённых — **0**.
- Локали `frontend/locales/{en,ru}.json` и
  `frontend/localization/{en,ru}.json`: только добавленные ключи (+26/+26,
  +75/+75); удалённых и изменённых ключей — 0.
- Миграции: diff `backend/internal/data/migrations` между `f14fbc35` и
  `d7dd138c` пуст; новых Goose-версий офлайн-функция не вводит, тесты миграций
  SQLite/PostgreSQL проходят.
- Онлайн-поведение без сохранённой копии сохраняется: guard записи возвращает
  `null`, если приложение не в read-only; offline lifecycle не запускает
  запросы без активной сохранённой коллекции; полный Go, Vitest и Playwright
  (386 тестов, включая все онлайн-сценарии) прошли.

**Правила интеграции HomeBox (`docs/agents/homebox-release-integration.md`):**
офлайн-изменения не меняют существующие публичные маршруты и не добавляют
миграций, поэтому не создают коллизий номеров Goose. Для будущего слияния
HomeBox конфликтными местами остаются перечисленные выше общие файлы
(особенно `routes.go`, `nuxt.config.ts`, `middleware/auth.ts`,
`use-api.ts`, `requests.ts`, `layouts/default.vue`, общие страницы/локали,
`package.json`/lockfile и сгенерированные OpenAPI/TypeScript-файлы). Сам
перенос стабильного релиза HomeBox в этой задаче не выполнялся: проверки
реального трёхстороннего merge, `task generate` на объединённых исходниках,
обновления копии последней развёрнутой БД и отката не входили в приёмку #178 и
остаются обязательными для отдельного релизного цикла. `task`/`swag`/`goose`
в локальном окружении не установлены, поэтому дрейф `task generate` в этом
проходе не проверялся.

## Найденные проблемы (зарегистрированы отдельно)

- [#187](https://github.com/dmitriy-konovalov/thingatlas/issues/187) —
  офлайн: денежные суммы («Общая стоимость» на главной, «Стоимость покупки» и
  «Цена продажи» в карточке) бесконечно показывают «Загрузка…», потому что
  `useFormatCurrency()` запрашивает `/api/v1/groups` вместо валюты из
  сохранённого снимка. **Исправлено** PR
  [#191](https://github.com/dmitriy-konovalov/thingatlas/pull/191).
- [#188](https://github.com/dmitriy-konovalov/thingatlas/issues/188) — iOS
  installed PWA: кнопка «Открыть» у сохранённого документа не открывает
  файл; «Скачать» открывает встроенный просмотр, фото открывается в диалоге.
  **Исправлено** PR
  [#190](https://github.com/dmitriy-konovalov/thingatlas/pull/190) (просмотр
  сохранённых файлов внутри приложения).
- [#192](https://github.com/dmitriy-konovalov/thingatlas/issues/192) —
  иконка синхронизации `MdiSync` вращается по часовой стрелке, хотя её
  стрелки направлены против часовой. Исправление: PR
  [#196](https://github.com/dmitriy-konovalov/thingatlas/pull/196).
- [#193](https://github.com/dmitriy-konovalov/thingatlas/issues/193) — после
  сворачивания установленной PWA, включения авиарежима и возврата в
  приложение статус бесконечно показывает «Синхронизация» вместо «Офлайн»:
  `handleOffline()` не отменял активную foreground-проверку снимка, проверка
  при возврате из фона не учитывала `navigator.onLine`, а запрос снимка не
  имел таймаута. Исправление: PR
  [#197](https://github.com/dmitriy-konovalov/thingatlas/pull/197).
- [#194](https://github.com/dmitriy-konovalov/thingatlas/issues/194) — без
  сети вещи и фото открываются, но миниатюры на карточках предметов пустые:
  `Card.vue` и `data-table-expanded-row.vue` всегда строили сетевой URL
  вложения вместо blob из IndexedDB. Исправление: PR
  [#198](https://github.com/dmitriy-konovalov/thingatlas/pull/198).
- [#195](https://github.com/dmitriy-konovalov/thingatlas/issues/195) —
  холодный запуск установленной PWA на физическом iPhone после снятия задачи
  без сети показывает сообщение iOS «Включите Wi‑Fi…» и белый экран. Для
  холодного старта нужен активный service worker с precached-оболочкой;
  на insecure `http://`-origin вне `localhost` он не регистрируется, а в
  приложении не было проверки готовности оболочки. Исправление: PR
  [#199](https://github.com/dmitriy-konovalov/thingatlas/pull/199) — карточка
  «Холодный запуск без сети» на `/offline` с диагностикой
  `ready/pending/shell_missing/unsupported/insecure_context` и требование
  HTTPS в инструкции. Требует подтверждения, по какому URL открыта PWA на
  тестовом iPhone.

Стабилизация теста: в `offline-pwa-qr-ar:475` убрано race-ожидание диалога
сканера перед переходом на карточку (декодирование успевало закрыть диалог);
после исправления 40/40 повторов Chromium (`--repeat-each=5`) и полный прогон
Playwright прошли.

## Физическая проверка iPhone 13 Pro (22.12.2026)

Проверял пользователь на физическом iPhone 13 Pro, установленная PWA из
Safari; версия iOS и схема URL в отчёте не указаны. Результаты:

| Сценарий | Фактически | Дефект |
| --- | --- | --- |
| Индикатор синхронизации | Иконка вращается в сторону, противоположную стрелкам | #192 |
| Карточки предметов без сети (режим полёта, Wi‑Fi выключен) | Вещи показываются, фото открываются, но миниатюры на карточках не показываются | #194 |
| Сворачивание PWA → авиарежим → возврат в приложение | Статус не «Офлайн», а бесконечная «Синхронизация» | #193 |
| Полное закрытие PWA (снять задачу) → авиарежим → запуск с иконки | Сообщение iOS «Включите Wi‑Fi для доступа к данным» и белый экран | #195 |

QR/AR и документы в этом физическом прогоне отдельно не отражены; Android
ещё не проверялся. После слияния исправлений #192–#195 и новой сборки
физический прогон нужно повторить по инструкции.

## Пропуски и что они не доказывают

| Пропуск | Причина / что остаётся |
| --- | --- |
| Физические iPhone и Android | iPhone 13 Pro проверен пользователем 22.12.2026 (см. раздел выше): найдены #192–#195, требуется повторный прогон после исправлений. Android не проверялся. Инструкция опубликована в [`docs/offline-pwa-client.md`](offline-pwa-client.md#real-device-acceptance-scenarios-for-178). QR/AR и ограничения Android ещё не подтверждены физически. |
| Камера, QR/AR, реальная производительность, фон и вытеснение хранилища в Simulator | Simulator не даёт камеру/датчики, сеть идёт через Mac. Эти пункты остаются на физических устройствах; synthetic Playwright-проверки не являются доказательством. |
| Полный hosted Docker-стенд `stand/hosted-readiness/run.sh` | Не запускался в этом локальном проходе; hosted-контракты покрыты Go-тестами `TestOffline*Hosted*` на обоих движках, но реальный Keycloak/HTTPS-стенд и его PWA-сценарий остаются отдельной проверкой на тестовом окружении, не production. |
| `task generate` и перенос релиза HomeBox | `task`/`swag`/`goose` не установлены; реальное слияние HomeBox, проверка дрейфа генерации, обновление копии последней БД и откат относятся к отдельному релизному циклу по `docs/agents/homebox-release-integration.md`. Дифф офлайн-функции не меняет миграции и существующие операции OpenAPI. |

## Физические устройства — заполнить после ручной приёмки

| Устройство | ОС / браузер | Дата | Холодный офлайн-старт | QR/AR | Вложения | Итог / ссылка на свидетельство |
| --- | --- | --- | --- | --- | --- | --- |
| iPhone 13 Pro | iOS (версия не указана) / Safari PWA | 22.12.2026 | Не пройдено: белый экран и сообщение iOS «Включите Wi‑Fi…» после снятия задачи (#195) | Не отражено в отчёте | Вещи и фото показываются; миниатюры на карточках пустые (#194); документы не отражены | Дефекты #192–#195; требуется повторный прогон после исправлений |
| Android (модель) | Android x.y / Chrome PWA | | | | | |

Инструкция для обеих платформ — в
[`docs/offline-pwa-client.md`](offline-pwa-client.md#real-device-acceptance-scenarios-for-178).
