# Code review — Spec axis (#251)

## Scope

- Fixed comparison base: `7ad81a52`.
- Reviewed commits: `9374d5a2`, re-review `047505b2`.
- Diff command: `git diff 7ad81a52...HEAD`.
- Spec sources: GitHub issue #251, map #240 decisions, `docs/adr/0024-offline-write-queue.md`,
  `docs/offline-pwa-v1.md` (Offline writes, maintenance matrix, access/reminders, observable
  checks), `docs/contracts/offline-write-v1.examples.json`.

## Initial Spec review (`9374d5a2`)

Missing / partial:

1. **Notification settings were not explicitly refused offline on the client.**
   `docs/offline-pwa-v1.md:1118-1120`: "Notifiers and maintenance notification/reminder
   settings … remain online-only … direct offline attempts are refused."
   `frontend/pages/collection/index/notifiers.vue:47-90` had no offline/write-prepared guard:
   on a write-prepared offline copy the page still rendered editable controls and
   `updateHostedSetting` optimistically toggled `hostedRemindersEnabled` before the API failed
   and reverted. Only the server unknown-command case was tested.
2. **Hosted reminder test bypassed the hosted command route.** The service test called
   `repos.Entities.ExecuteOfflineCommand` directly, so hosted auth/commercial/consent gates
   were not exercised on the reminder path; the HTTP test only checked `CountScheduled`, not
   an actual hosted reminder run.

Scope creep: none material. `overlay.ts` entity-delete cascade and the `EditModal` duplicate
`itemId` fallback are required for maintenance correctness.

Implemented but wrong:

1. **`maintenance.delete` added an entity-existence precondition absent from the contract.**
   `docs/offline-pwa-v1.md:1090`: "Entry exists and `expectedVersion` matches; belongs to
   collection/entity" (contrast update, line 1089: "entity still exists"). The backend refused
   deletion with an entity `record_missing` whenever the linked item was absent, and the UI
   disabled Delete for `itemUnavailable`.
2. **Maintenance write lock order broke PostgreSQL concurrency discipline.**
   `docs/offline-pwa-v1.md:1717-1721`: "Every command runs atomically on SQLite and PostgreSQL:
   preconditions are checked against current rows inside the write transaction, including
   concurrently committed REST/MCP/import/other-command changes". `executeOfflineCommandOnce`
   pre-locked the addressed row before the group row only for `entity.update`; maintenance
   update/delete locked `groups` first and then wrote `maintenance_entries`, whose trigger
   updates `groups`, opposite to concurrent online maintenance edits.

## Resolution (`047505b2`)

1. `frontend/pages/collection/index/notifiers.vue` now detects saved offline/read-only/unconfirmed
   copies and browser offline state, shows an explicit online-only notice, disables hosted/self-host
   controls, and refuses every mutation handler early. Localization strings added in `en.json` and
   `ru.json`; Playwright covers the offline guard.
2. Hosted API test now runs the hosted reminder service after accepting a maintenance entry via
   the HTTP command route (commercial gates, foreign refusal and snapshot all exercised on the
   same fixture); self-host API test uses a fixed reminder date and checks `GetScheduled` /
   `CountScheduled` before and after acceptance and removal.
3. `maintenance.delete` no longer checks parent entity existence server-side; the UI keeps Delete
   enabled for an unavailable linked item while item-bound edit/complete/duplicate remain disabled.
   E2E covers the unavailable item state and enabled delete control.
4. `executeOfflineCommandOnce` now pre-locks the addressed `maintenance_entries` row (collection
   scoped through its entity's group) before locking `groups` for `maintenance.update` and
   `maintenance.delete`, matching ordinary REST lock order.

## Re-review result at `047505b2`

Four initial findings verified fixed. One partial remained: self-host reminder delivery was
exercised only through repository queries. Resolution: the self-host `BackgroundService`
notifier delivery test was added, sending before the accepted command (no request), after
accepted create (one request containing the entry), and after accepted delete (no new request).

## Final re-review result at `26bbbb69`

**Spec axis clean.** `TestSelfHostBackgroundNotifierSeesAcceptedOfflineMaintenanceCommands`
exercises `BackgroundService.SendNotifiersToday` with an active webhook notifier: no
delivery before accepted `maintenance.create`, one delivery containing the accepted entry
afterward, and no new delivery after accepted `maintenance.delete`. The previous self-host
reminder-delivery partial is resolved; the other four findings remain fixed; no remaining
Spec findings under issue #251, ADR 0024, or `docs/offline-pwa-v1.md`.

## Verification

- `go test ./internal/data/repo -run TestOfflineCommandMaintenance` — pass (SQLite; PostgreSQL
  skipped because `TEST_POSTGRES_URL` is not set).
- `go test ./app/api -run TestOfflineCommandMaintenance` — pass.
- `go test ./internal/core/services -run TestHostedMaintenanceRemindersSeeAcceptedOfflineCommands` — pass.
- Frontend unit tests (`maintenance-forms`, `maintenance-local`, `use-maintenance-writes`,
  localization parity) — 40/40 pass.
- Playwright `offline-pwa-maintenance.browser.spec.ts` — 9/9 pass across chromium, firefox, webkit.
- `pnpm run typecheck` and `pnpm run lint:ci` — pass (one pre-existing warning in `locales/zh-TW.test.ts`).
