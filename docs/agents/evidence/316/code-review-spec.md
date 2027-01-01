# Code review — Spec axis (#316)

## Scope

- Fixed comparison base: `5fe726221d26f6d8c96c95a78d69ea0f1d31e69a` (merge
  commit of PR #315, branch start).
- Reviewed commits:
  - `199981d2` fix(offline): refresh snapshot and history after accepted writes
    (#316)
  - `86b251bd` fix(offline): address #316 review findings
- Diff command: `git diff 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD`.
- Spec source: GitHub issue #316 «История 13 — Обновлять историю в PWA без
  перезапуска приложения», map issue #291, ADR 0025 (offline history window,
  server time, pending changes excluded, automatic feed update after accepted
  commands and snapshot refresh; missing history in old snapshot = empty;
  online REST contract unchanged; display/content issues in #317 out of scope).

## Initial review at `199981d2`

### (a) Missing or partial

- **Partial regression coverage for modifying an existing entity offline.**
  Spec: «Покрыть регрессионными тестами (unit/Playwright) для нового и
  существующего объекта в PWA/офлайн-режиме.» The added E2E covered offline
  creation of a new item and online editing of an existing item; unit tests
  covered existing items only. The pre-existing offline existing-item test
  (“keeps pending changes out of history…”) passed on the base because its
  snapshot mock waited for command acceptance, so it would not catch this
  defect. Runtime behavior was covered, but no new defect-catching offline
  existing-item regression was added.

### (b) Behaviour not asked for (scope creep)

None. Changes are confined to offline snapshot-refresh bookkeeping and tests,
matching «Область: PWA/офлайн-режим и вкладка «История» (обновление ленты
после создания или изменения сущности)». Refreshing snapshots for prepared
collections even while online is necessary to update local history.

### (c) Implemented but looks wrong

None found. `acceptedWriteEpoch` correctly prevented a snapshot check started
before an accepted write from clearing `confirmAfterWrites`; a check started
after the latest acceptance cleared it. Follow-up refresh remained one-shot as
documented.

Other spec checks passed:

- Pending exclusion intact: pending overlays are not merged into history;
  tests assert pending events/new-item history are absent before acceptance
  and appear only after the refreshed snapshot.
- Online REST contract unchanged: no API/server or history-reader changes;
  the new E2E asserts no `/history` REST requests and snapshot-driven updates.
- History window and old-snapshot behaviour untouched.

## Fixes in `86b251bd`

- The existing offline existing-item E2E (“keeps pending changes out of history
  and refreshes after sync without a reload”) now returns the old snapshot on
  the first reconnect snapshot request, lets the command be accepted only
  after that snapshot was served, and requires the follow-up refreshed
  snapshot (`snapshotRequests > 1`) to bring the new event without a reload.
  Confirmed this test fails with the old client logic and passes with the fix.
- Renamed the new E2E to “accepted queued edit” and extracted shared helpers;
  no behaviour change beyond the reviewed fix.

## Re-review at `86b251bd`

**Final verdict: Spec pass — issue #316 acceptance criteria and verification
requirements are satisfied; no remaining Spec-axis findings.**

- Prior finding resolved: offline existing-item edit/sync with stale snapshot
  race now has a defect-catching regression test, alongside offline new-item
  creation, online prepared-copy existing-item queued edit, and unit tests for
  accepted-write refresh and stale in-flight snapshot follow-up.
- Pending-event exclusion remains asserted before acceptance and in unit tests.
- No scope creep and no wrong implementations found; online REST/history-reader
  paths, pending exclusion, and bounded offline history window are untouched.

## Verification

- Regression proof: new `write-sync.test.ts` test failed on base (`expected
  snapshots.calls length 2, got 1`); new/updated Playwright tests timed out
  waiting for `revision-online-edit` / `revision-created-new` / `revision-sync`
  with the old client logic, then passed with the fix.
- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts lib/offline --exclude '**/parity.test.ts'`
  — 29 files, 296 tests pass.
- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts composables/use-collection-reader.test.ts composables/use-offline-view-version.test.ts composables/use-entity-write.test.ts components/Entity/Tabs.test.ts lib/entity-history.test.ts`
  — 5 files, 23 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts offline-pwa-history.browser.spec.ts --project=chromium --project=firefox --project=webkit --reporter=line`
  — 15 tests pass.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts offline-pwa-actions.browser.spec.ts offline-pwa-collection-switch.browser.spec.ts offline-pwa-edit-stability.browser.spec.ts offline-pwa-files.browser.spec.ts offline-pwa-maintenance.browser.spec.ts offline-pwa-queue.browser.spec.ts offline-pwa-reading.browser.spec.ts offline-pwa-tags-types.browser.spec.ts offline-pwa-templates.browser.spec.ts --project=chromium --reporter=line`
  — 38 tests pass.
- `git diff --check 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD` — clean.
- Skipped: backend `go test` and `lib/offline/parity.test.ts` (frontend-only
  change; parity test needs a live backend on port 7745); full browser suite
  and real-backend `offline-pwa-forms`/attachments/status specs (no demo server
  running in this environment).

## Merge with updated main (`5cf5f8fd`) at `b1af2556`

PR #318 (issue #317) was merged into `main` at
`5cf5f8fd93f4766da9fb4c9d9865a7468bfa724d`; the branch merged `origin/main`
in `b1af25566bfdc4b0e0f33eabf366331ce1e31f6c`.

Conflict resolution:

- Only `frontend/test/e2e/offline-pwa-history.browser.spec.ts` conflicted.
  Imports were combined (`Locator` from #317 plus `offlineWriteResultFixture`
  from #316). Helper functions from both sides were retained:
  `acceptedCommandReply`, `markHistoryPageAlive`,
  `expectHistoryPageAlive` (#316) and `expectOfflineNoticeAfter` (#317).
- All #317 production/test changes from `main` (`History.vue`,
  `entity-history.ts`, tests, vitest config, evidence) are preserved.
- No #316 production logic conflicted; `client.ts` fix and its unit tests
  are unchanged.

**Merge reconciliation verdict: pass** — both #316 and #317 changes remain
intact; no new review findings. Verification on merged HEAD `b1af2556`:

- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts lib/offline --exclude '**/parity.test.ts'`
  — 29 files, 296 tests pass.
- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts components/Entity/History.test.ts lib/entity-history.test.ts lib/entity-tabs.test.ts components/Entity/Tabs.test.ts composables/use-collection-reader.test.ts composables/use-offline-view-version.test.ts composables/use-entity-write.test.ts`
  — 7 files, 32 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts offline-pwa-history.browser.spec.ts entity-history.browser.spec.ts --project=chromium --project=firefox --project=webkit --reporter=line`
  — 30 tests pass.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts offline-pwa-actions.browser.spec.ts offline-pwa-collection-switch.browser.spec.ts offline-pwa-edit-stability.browser.spec.ts offline-pwa-files.browser.spec.ts offline-pwa-maintenance.browser.spec.ts offline-pwa-queue.browser.spec.ts offline-pwa-reading.browser.spec.ts offline-pwa-tags-types.browser.spec.ts offline-pwa-templates.browser.spec.ts --project=chromium --reporter=line`
  — 34 tests pass.
- `git diff --check origin/main...HEAD` — clean.
