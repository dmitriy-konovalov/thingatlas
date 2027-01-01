# Code review — Standards axis (#320)

## Scope

- Fixed comparison base: `1a4ac283` (merge commit of PR #319, branch start).
- Reviewed commits:
  - `c17d7ded` fix(history): rename offline history source to app (#320)
  - `bcb53f88` fix(history): address #320 review findings
- Diff command: `git diff 1a4ac283...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/frontend.instructions.md`, `docs/agents/domain.md`,
  `docs/agents/issue-tracker.md`, ADR 0025, `GLOSSARY.md`,
  `docs/offline-pwa-v1.md`, plus the Fowler smell baseline.

## Initial review at `c17d7ded`

**No hard violations of documented standards found.**

The change follows AGENTS.md (English identifiers/comments; generated Ent,
contract, OpenAPI and `data-contracts.ts` artifacts included; SQLite and
PostgreSQL migrations and migration tests added; ADR 0025 and GLOSSARY
updated), backend-internal-data (Ent schema source, both engine migrations,
existing-data verification), backend-internal-core-services, frontend
instructions (strings in existing `localization/` overlay catalogs; API types
regenerated) and `.github/AGENTS.md` (new Postgres test names exist and match
the package list).

Baseline smells (judgement calls):

- **Duplicated Code — frontend helpers.** `normalizeHistorySource` in
  `frontend/lib/entity-history.ts` and
  `normalizeOfflineSnapshotHistorySource` in `frontend/lib/offline/types.ts`
  were identical. Offline code already imports `../entity-history`.
- **Duplicated Code / Divergent Change — `store.ts`.** History-source
  normalization was grafted onto label-settings normalization, repeated the
  predicate in `some` and `map`, and used a `snapshot.history!` assertion with
  a conditional spread.
- **Primitive Obsession — domain types erased to `string`.** Helpers returned
  `string`, forcing casts at call sites.
- **Shotgun Surgery — retirement rule spread across layers.** Normalizing
  `offline → app` in actor normalization, both history writers and output
  mapping was redundant defense; read/import boundary normalization is the
  documented need.
- **Duplicated Code — migration test.** The 12-column
  `INSERT INTO entity_history_events` SQL was repeated six times.
- **Divergent Change — `service_exports.go` `remapImportRow`.** A table-name
  special case mutates `row["source"]`, but it mirrors the existing
  `attachments` case and is consistent with nearby code.

## Fixes in `bcb53f88`

- Removed `normalizeOfflineSnapshotHistorySource`; `snapshot-validation.ts`,
  `store.ts` and `History.vue` reuse `normalizeHistorySource` from
  `lib/entity-history.ts`.
- Extracted `normalizeSnapshotHistory` in `store.ts`, removing the repeated
  predicate, non-null assertion and redundant spread.
- Removed write-path normalization from `normalizeHistoryActor`,
  `entHistoryEventWriter.createHistoryEvent` and `sqlHistoryEventWriter`;
  normalization remains at read (`newEntityHistoryEvent`) and archive import
  (`service_exports.go`) boundaries. Removed the obsolete write-normalization
  repo test.
- Extracted `insertSQLiteHistoryEvent` and `insertPostgresHistoryEvent` in the
  migration test.
- `History.vue` `eventHasDifferentMeta` now compares normalized sources; the
  component test asserts one group for a mixed `app`/`offline` revision.
- Restored the pre-existing `TestPostgresEntityHistoryMigration` out of the CI
  regex so only the new migration test is added.
- Recorded the rollback limitation in ADR 0025 (`app → offline` on downgrade).

Remaining non-blocking judgement calls: helper return types remain `string`
with casts at typed boundaries; backend compares the retired literal
`"offline"` directly. Neither is a documented-standard breach.

## Re-review at `bcb53f88`

**Final verdict: Standards pass.** No documented-standard violations and no
blocking findings. All prior actionable findings are resolved; only minor
non-blocking Primitive Obsession/duplication judgement calls remain.

## Verification

- `PATH="$HOME/go/bin:$PATH" task generate` — pass; generated diff unchanged.
- `cd backend && TMPDIR=/tmp go test ./... -count=1` — pass (the first run
  failed only `TestActivationListenerReturnsUnixSocket` because the macOS
  Unix-socket path exceeded the limit under the long default temp directory;
  rerun with `TMPDIR=/tmp` passed).
- `cd backend && TEST_POSTGRES_URL=... go test -p 1 -count=1 ./internal/data/migrations -run 'Test(SQLite|Postgres)EntityHistorySourceAppMigration$' -v`
  — both engines pass upgrade, rollback, existing rows, constraints, indexes
  and cascades.
- `cd backend && TEST_POSTGRES_URL=... go test -p 1 -count=1 ./internal/core/services ./internal/data/repo ./app/api -run '...'`
  — affected SQLite/PostgreSQL history, import, contract and API tests pass.
- `cd frontend && pnpm exec vitest run --config ./test/vitest.config.ts ...`
  — 9 affected test files, 110 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0 with one pre-existing warning in
  `locales/zh-TW.test.ts`; changed files lint clean.
- `cd frontend && TEST_SHUTDOWN_API_SERVER=false E2E_BASE_URL=http://localhost:7745 pnpm exec playwright test -c ./test/playwright.config.ts --project=chromium --reporter=line entity-history.browser.spec.ts offline-pwa-history.browser.spec.ts`
  — 10 tests pass (run before and after review fixes).
