# Code review — Standards axis (#316)

## Scope

- Fixed comparison base: `5fe726221d26f6d8c96c95a78d69ea0f1d31e69a` (merge
  commit of PR #315, branch start).
- Reviewed commits:
  - `199981d2` fix(offline): refresh snapshot and history after accepted writes
    (#316)
  - `86b251bd` fix(offline): address #316 review findings
- Diff command: `git diff 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/frontend.instructions.md`, `docs/agents/domain.md`,
  `docs/agents/issue-tracker.md`, ADR 0022, ADR 0024, ADR 0025,
  `docs/offline-pwa-v1.md`, `GLOSSARY.md`,
  `.github/pull_request_template.md`, plus the Fowler smell baseline.

## Initial review at `199981d2`

**No hard violations of documented standards found.**

Only `frontend/lib/offline/client.ts`,
`frontend/lib/offline/write-sync.test.ts`, and
`frontend/test/e2e/offline-pwa-history.browser.spec.ts` changed. All changes
relate to #316; no unrelated files or scope drift. Behaviour matches ADR 0025
decision 6 (history only after acceptance, server time) and the offline
contract's snapshot-refresh rules.

Judgement calls — baseline smells:

- **Mysterious Name / domain-term collision** in `client.ts`:
  `acceptedWriteEpoch` reused “epoch”, which in `GLOSSARY.md` means Replay
  epoch (`instanceEpoch`); the local const also shadowed the field.
- **Data Clumps (minor)** in `client.ts`: `acceptedWriteEpoch` and
  `confirmAfterWrites` were always updated and read together for one refresh
  invariant.
- **Duplicated Code** in the E2E spec: both `onCommand` handlers rebuilt the
  same accepted-result envelope, and both tests duplicated snapshot syncing
  and the `__historyMarker` no-reload assertion.
- **Domain terminology** in the E2E spec: the title said “accepted online edit”
  and IDs used `online-edit`, while the event source is `"offline"` (the
  write-prepared queue path).
- **Duplicated Code (minor)** in `write-sync.test.ts`: the new `historyEvent`
  helper duplicates helpers in `collection-reader-history.test.ts` and the E2E
  spec.

## Fixes in `86b251bd`

- Renamed `acceptedWriteEpoch` / local shadow to
  `acceptedWriteCount` / `checkWriteCount`, avoiding the Replay epoch glossary
  collision.
- Extracted `acceptedCommandReply`, `markHistoryPageAlive`, and
  `expectHistoryPageAlive` helpers in the E2E spec; the existing sync test
  reuses the accepted-command helper.
- Renamed the existing-item E2E test and identifiers from “online edit” to
  “queued edit” to match the `offline` history source.
- Kept the local `historyEvent` helper in `write-sync.test.ts` as an accepted
  judgement call: sharing a fixture helper across unrelated existing tests is
  out of scope for this fix.

## Re-review at `86b251bd`

**Final verdict: Standards pass.** No blocking standards violations; only
minor, non-blocking judgement calls remain:

- `acceptedWriteCount` and `confirmAfterWrites` are still mutated and read as
  one invariant; a small refresh-state method could encapsulate them.
- E2E `acceptedCommandReply` hardcodes `stateRevision: 43` and server times
  and takes `resultName: string`; acceptable for a focused test helper.
- “queued edit” is not the glossary's exact “Offline command”, but is clear
  and no longer misleading.

## Verification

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
