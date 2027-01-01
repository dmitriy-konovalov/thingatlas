# Code review — Standards axis (#301)

## Scope

- Fixed comparison base: `008d57c0250f44c691086da2a8b54bc7dca13450` (main merge commit of PR #312).
- Branch commits reviewed:
  - `538b6081` feat(history): show bounded history in offline collection copies (#301)
  - `9038d0d4` fix(history): address #301 review findings
- Diff command: `git diff 008d57c0250f44c691086da2a8b54bc7dca13450...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`, `docs/offline-pwa-v1.md`,
  `.github/pull_request_template.md`, plus the Fowler smell baseline.

## Initial findings at `538b6081`

### Hard — documented contract breach

- `frontend/lib/offline/snapshot-validation.ts` (`validateHistoryEvent`):
  accepted any JSON object as `payload`. `docs/offline-pwa-v1.md` § Offline
  history window requires each event to carry the REST fields defined by
  `docs/contracts/entity-history-v1.schema.json`, whose `historyEvent` rules
  require `from`/`to` for `moved`, non-empty `changes` for `updated`, and the
  created payload shape. `docs/offline-pwa-v1.md` § Typed outcomes also says a
  snapshot with missing required fields is an unknown outcome and must never be
  applied.
- `frontend/localization/ru.json`: the new Russian copy did not use glossary
  interface terms. `GLOSSARY.md` requires «История сущности» for entity history
  and «Офлайн-окно истории» for offline history window; `docs/agents/domain.md`
  requires using glossary terms.

### Judgement calls — baseline smells

- `validateHistoryWindow` duplicated the per-field default merge in
  `normalizeHistoryWindow`.
- `HISTORY_TIMESTAMP_PATTERN` / `historyTimestampKey` duplicated RFC 3339 UTC
  timestamp parsing already in `snapshot-validation.ts`.
- String sets in the validator duplicated the history union types in `types.ts`.
- E2E `seedOffline` was a third near-copy of existing offline E2E helpers.
- `History.vue` used a literal `12` fallback instead of the shared default
  window constant.

## Fixes in `9038d0d4`

- `validateHistoryPayload` now validates `moved`, `updated` and
  `created`/`imported`/`duplicated` variants and rebuilds them from documented
  fields, dropping unknown keys in payloads, placements, named refs and change
  entries. Tests cover rejection and secret dropping.
- Russian copy now includes glossary titles «История сущности» and
  «Офлайн-окно истории» alongside the exact body messages mandated by issue
  #301.
- `validateHistoryWindow` reuses `normalizeHistoryWindow`; timestamp helpers
  moved to `frontend/lib/offline/timestamps.ts` and shared by validator and
  reader; history kind/source/actor tuples live in `types.ts` with derived
  types; `History.vue` uses `DEFAULT_OFFLINE_HISTORY_WINDOW.months`.
- E2E `seedOffline` duplication remains an accepted judgement call: it mirrors
  existing offline specs rather than expanding scope.

## Re-review at `9038d0d4`

**Final verdict: Standards pass.** No remaining hard violations of documented
standards.

Remaining non-blocking judgement calls:

- The history-presence fallback
  `historyAvailable ?? Array.isArray(snapshot.history)` is repeated in
  `client.ts`, `store.ts` and `use-collection-reader.ts`; a shared helper would
  keep old-snapshot handling from drifting.
- The notice condition `truncated === true || months > 0` is effectively
  unconditional because validated months are positive; kept explicit to mirror
  the issue wording.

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
