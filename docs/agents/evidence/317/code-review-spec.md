# Code review — Spec axis (#317)

## Scope

- Fixed comparison base: `5fe726221d26f6d8c96c95a78d69ea0f1d31e69a` (merge
  commit of PR #315, current `main`).
- Reviewed commits:
  - `ac32fb8e` fix(history): deduplicate placement fields and move offline notice (#317)
  - `fe649286` fix(history): address #317 review findings
- Diff command: `git diff 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD`.
- Spec source: GitHub issue #317 «История 14 — Исправить дубли полей
  перемещения и порядок предупреждения в истории», map issue #291 and
  ADR 0025.

## Initial review at `ac32fb8e`

**Verdict: Approve. No spec findings.**

### (a) Missing or partial requirements

None. All acceptance criteria are covered:

- Deduplication of «Родительский контейнер» when location and parent share an
  id is implemented for `moved` (both `from` and `to`) in `History.vue` via
  `historyPlacementShowsParent`, and for `created`/`imported`/`duplicated` in
  `historyCreatedDetails` (`entity-history.ts`). Distinct refs still show both
  rows.
- `history-offline-window` was moved after the timeline, load-more button, and
  empty state, with text, `role="status"`, `data-truncated`, and
  `showOfflineWindowNotice` condition unchanged. `history-online-only` is
  untouched.
- Regression tests cover moved from/to, created/imported/duplicated,
  timeline/load-more/empty notice order, online and offline Playwright
  scenarios (including geometric order and a bounding-box check offline).
  Targeted unit tests pass: 14/14 (`lib/entity-history.test.ts`,
  `components/Entity/History.test.ts`).

### (b) Scope creep

None. Changes are limited to `History.vue`, `entity-history.ts`, their
unit/E2E tests, and the test-only `vitest.config.ts` addition of
`unplugin-icons` required to render `History.vue` in SSR tests. The added
`data-testid` attributes support the required assertions.

### (c) Implemented but wrong

None. Two edge cases are worth noting but are not defects:

- Both `location` and `parent` null still render both rows. This matches the
  spec’s wording «если `location` и `parent` совпадают (один и тот же
  объект/id)» — nulls are not the same object/id — and preserves «Если
  значения различаются — показывать оба как сейчас».
- Comparing by `id` only (ignoring name) matches «один и тот же объект/id» and
  is explicitly unit-tested.

## Re-review at `fe649286`

**Final verdict: Approve — Spec verdict unchanged.**

- `fe649286` touches only `frontend/lib/entity-history.ts` and
  `frontend/components/Entity/History.test.ts`.
- Renaming `sameHistoryNamedRef` to `sameHistoryNamedEntityId` has no
  behavioral effect.
- Removing `!hasLocation ||` is behavior-preserving: when `location` is unset,
  `historyNamedRef(payload.location)` is `null`, so
  `historyPlacementShowsParent` returns `true` and the parent row still renders.
- Test-only cleanup (English base catalog, removed redundant assertion) does
  not weaken spec coverage.
- Targeted unit tests still pass: 14/14.
- No spec findings introduced; requirements for deduplication and notice
  ordering remain fully met.

## Verification at `fe649286`

- `cd frontend && pnpm exec vitest run --config ./test/vitest.config.ts lib/entity-history.test.ts components/Entity/History.test.ts components/Entity/Tabs.test.ts lib/offline/collection-reader-history.test.ts composables/use-collection-reader.test.ts`
  — 5 files, 27 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://127.0.0.1:3103 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts offline-pwa-history.browser.spec.ts --reporter=line --workers=4`
  — 24 tests pass across chromium, firefox and webkit (8 per browser).
- Regression check: with the base `History.vue` and `entity-history.ts`
  temporarily restored and the new tests kept, 5 tests failed; with the fix
  restored, 14/14 targeted tests pass.
- `git diff --check 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD` — clean.
