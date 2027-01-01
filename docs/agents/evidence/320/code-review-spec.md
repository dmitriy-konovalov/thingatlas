# Code review — Spec axis (#320)

## Scope

- Fixed comparison base: `1a4ac283` (merge commit of PR #319, branch start).
- Reviewed commits:
  - `c17d7ded` fix(history): rename offline history source to app (#320)
  - `bcb53f88` fix(history): address #320 review findings
- Diff command: `git diff 1a4ac283...HEAD`.
- Spec sources: GitHub issue #320 «История 15 — Заменить источник истории
  «офлайн» на «приложение»», Wayfinder map #291, ADR 0025, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json` and examples,
  `docs/offline-pwa-v1.md` (history window section).

## Initial review at `c17d7ded`

### (a) Missing or partial

None found. All issue bullets were covered: `repo.HistorySourceApp = "app"`
with `HistorySourceOffline` removed and all offline write paths switched;
Ent schema enum `web/api/mcp/app/import/system` with regenerated code;
SQLite/PostgreSQL migration pair `20261231000000`/`20261231000001` with
upgrade/downgrade tests on both engines including existing rows; contract
schema/examples and regenerated Swagger/OpenAPI/TS; ADR 0025 amendment and
GLOSSARY term; frontend mapping, en «App»/ru «Приложение», legacy `offline`
normalized in snapshots, reader, store, UI, archive import and read paths;
tests for migrations, repo/API/offline commands, localization/display,
contract, and Playwright.

### (b) Behaviour not asked for (scope creep)

- `.github/workflows/partial-backend.yaml` also added the pre-existing
  `TestPostgresEntityHistoryMigration` to the partial-backend regex; the spec
  only requires migration tests for the new change.
- Normalization was applied on write paths too (`normalizeHistoryActor`,
  `createHistoryEvent`, `sqlHistoryEventWriter`), not only on read/import as
  stated: «нормализовать в `app` при чтении/импорте». This could mask new code
  still using the retired value instead of failing the constraint.
- `History.vue` swaps the source icon from `MdiCloudOffOutline` to
  `MdiCellphone`; reasonable under «бейдж/подписи источника».

### (c) Implemented but questionable

- Rollback maps every `app` row back to `offline` (both engines). The mapping
  is inherently lossy and was not recorded as a limitation anywhere, while the
  spec allowed «rollback (или обосновать ограничение)».
- `History.vue` `eventHasDifferentMeta` compared raw `event.source`; a mixed
  revision with legacy `offline` and `app` events could render split metadata.
- Frontend normalization helper duplicated across `lib/entity-history.ts` and
  `lib/offline/types.ts` (minor maintenance risk).

## Fixes in `bcb53f88`

- CI regex now adds only `TestPostgresEntityHistorySourceAppMigration`; the
  pre-existing `TestPostgresEntityHistoryMigration` was removed from the
  added list.
- Write-path normalization removed; `NormalizeHistorySource` applies only at
  read (`newEntityHistoryEvent`) and archive import (`service_exports.go`)
  boundaries. The write-normalization repo test was removed; archive-import
  and migration tests still cover legacy data.
- ADR 0025 now records: «Rolling back the migrations converts `app` back to
  `offline`, so events recorded after the upgrade take the retired source on a
  downgrade.»
- `History.vue` compares normalized sources in `eventHasDifferentMeta`;
  `History.test.ts` asserts one group for a mixed `app`/`offline` revision.
- Removed the duplicate helper and reused `normalizeHistorySource`.

## Re-review at `bcb53f88`

**Final verdict: Spec pass.** All prior findings are resolved. No remaining or
new gaps found against issue #320, map #291, ADR 0025, GLOSSARY and the
contracts.

## Verification

- `PATH="$HOME/go/bin:$PATH" task generate` — pass; generated artifacts
  unchanged and contain `HistorySourceApp` / `SourceApp` with no `offline`
  source values.
- `cd backend && TMPDIR=/tmp go test ./... -count=1` — pass.
- SQLite and PostgreSQL migration tests
  (`TestSQLiteEntityHistorySourceAppMigration`,
  `TestPostgresEntityHistorySourceAppMigration`) — pass upgrade with existing
  `offline`/`web` rows, constraint replacement, rollback, re-upgrade, indexes
  and cascades.
- `TestHistorySource...` replaced by coverage in migration tests, legacy
  archive import tests (`TestCollectionImportHistorySynthesis` /
  `TestPostgresCollectionImportHistorySynthesis`), API/offline command tests
  (`TestEntityHistoryOfflineUpdateCaptureAndReplay`,
  `TestEntityHistoryOffline...`, repo implicit/related history tests) and
  `TestEntityHistoryContractSources`.
- Frontend unit tests (9 files, 110 tests), typecheck, lint — pass.
- Playwright chromium history specs (`entity-history.browser.spec.ts`,
  `offline-pwa-history.browser.spec.ts`) — 10 tests pass; UI shows
  «Приложение» for `source: app`.
