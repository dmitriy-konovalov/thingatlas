# Code review — Spec axis (#301)

## Scope

- Fixed comparison base: `008d57c0250f44c691086da2a8b54bc7dca13450` (main merge commit of PR #312).
- Branch commits reviewed:
  - `538b6081` feat(history): show bounded history in offline collection copies (#301)
  - `9038d0d4` fix(history): address #301 review findings
- Diff command: `git diff 008d57c0250f44c691086da2a8b54bc7dca13450...HEAD`.
- Spec source: GitHub issue #301 «История 10 — Показывать историю в офлайн-режиме».
- Context: `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/offline-pwa-v1.md`.

## Initial findings at `538b6081`

### (a) Missing or partial

- **Payload unknown fields retained.** Spec: «неизвестные поля по-прежнему
  отбрасывать». `validateHistoryEvent` passed `payload` through `jsonValue`,
  copying every key recursively; unknown keys inside `payload` and `changes`
  entries survived, and payload variants were not validated.

### (b) Not asked for (scope creep)

- **`historyAvailable` added to the snapshot contract.** Spec names fields
  `history?: ...` and `historyWindow?`; `OfflineSnapshotV1` gained
  `historyAvailable?: boolean`, persisted through validation and storage.
- `History.vue` suppresses the filter bar, empty state and timeline when
  history is unavailable and adds `data-truncated`.
- `useCollectionReader.history.info()` / `CollectionHistoryInfo` is new public
  plumbing.

### (c) Implemented but wrong

- **Notice condition ignored `truncated` / window limit.** Spec: «показывать
  пометку, если `historyWindow.truncated` или история ограничена окном».
- **Local history diverged from REST for missing entities.** `getEntityHistory`
  returned an empty page for an entity absent from the snapshot, while REST
  returns `404` after an existence check.
- **Latent marker loss.** `historyAvailable` was derived from
  `input.history !== undefined`; re-validating an old normalized snapshot would
  mark history available.

## Fixes in `9038d0d4`

- Payload variants are validated and rebuilt from documented fields, dropping
  unknown keys inside payloads, placements, named refs and change entries.
- `historyAvailable` removed from `OfflineSnapshotV1` and `validateSnapshot`.
  Presence is carried on `SnapshotOutcome`, persisted on
  `StoredOfflineCopy`/staging, exposed on `OfflineLocalView` and passed to the
  reader. Old copies and old-server responses derive `false` without being
  re-derived from normalized `history: []`.
- Notice condition explicitly includes `historyWindow.truncated === true ||
  months > 0`; offline history is always bounded by the positive-month window.
- Missing entity now throws `OfflineQueryError("not found", 404)` and
  `useCollectionReader` returns 404, matching REST.
- Remaining UI/supporting plumbing is presentational or needed to avoid a
  misleading empty history.

## Re-review at `9038d0d4`

**Final verdict: spec-complete; no blocking findings.**

Remaining non-blocking notes:

- `validateHistoryChange` validates outer change structure (`key`, optional
  `label`, JSON `old`/`new`) but not every `changeValueRules` key pattern and
  per-key value type. The issue only required dropping unknown fields.
- Query validation happens after entity existence locally, so an unknown entity
  with an invalid `kind`/`limit` returns 404 locally versus 422 from REST; a
  negligible edge case.

## Verification

- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts ...`
  — offline/localization unit suite: 33 files, 312 tests pass; after fixes
  focused run: `outcome.test.ts` (18), `collection-reader-history.test.ts` (6),
  `use-collection-reader.test.ts` (4), `saas-locales.test.ts` (17),
  `locale-parity.test.ts` (2) pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts offline-pwa-history.browser.spec.ts --project=chromium --project=firefox --project=webkit`
  — 9 tests pass.
- `git diff --check 008d57c0250f44c691086da2a8b54bc7dca13450...HEAD` — clean.
