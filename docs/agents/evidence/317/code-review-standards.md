# Code review — Standards axis (#317)

## Scope

- Fixed comparison base: `5fe726221d26f6d8c96c95a78d69ea0f1d31e69a` (merge
  commit of PR #315, current `main`).
- Reviewed commits:
  - `ac32fb8e` fix(history): deduplicate placement fields and move offline notice (#317)
  - `fe649286` fix(history): address #317 review findings
- Diff command: `git diff 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD`.
- Standards sources: `AGENTS.md`, `.github/instructions/frontend.instructions.md`,
  `CONTRIBUTING.md`, `frontend/localization/README.md`, ADR 0014, ADR 0025,
  `docs/agents/domain.md`, `GLOSSARY.md`, plus the Fowler smell baseline.

## Initial review at `ac32fb8e`

**Verdict: no hard documented-standard violations.**

Checked against `AGENTS.md` (English identifiers/comments, focused regression
tests), `.github/instructions/frontend.instructions.md` (explicit component
imports, TypeScript `<script setup>`, existing locale keys, styling and
accessibility preserved, Vitest/Playwright entry points), localization
README/ADR 0014 (no locale or overlay edits), ADR 0025 (dedup is display-only;
stored delta/snapshot contract untouched), and `CONTRIBUTING.md` (scope stays
on #317). No ADR or glossary update is required for a presentation fix.

### Baseline smells / judgement calls

1. **Duplicated Code (redundant guard)** — `frontend/lib/entity-history.ts`:
   `if (!hasLocation || historyPlacementShowsParent({ location, parent }))`.
   When `hasLocation` is false, `location` is `null`, so
   `historyPlacementShowsParent` already returns `true`. The `!hasLocation ||`
   branch duplicates the helper’s “parent shown when location is unset” rule.
2. **Mysterious Name** — `frontend/lib/entity-history.ts`:
   `sameHistoryNamedRef` implies equality of the whole `HistoryNamedRef`, but
   it compares only `id` (tests deliberately treat same-id/different-name as
   equal). Rename to reflect entity identity or document the id-only rule.
3. **Duplicated Code (minor, pre-existing shape touched in hunk)** —
   `frontend/components/Entity/History.vue`: the location and parent move rows
   repeat the same `icon + dt + dd` block. Two explicit rows are idiomatic
   here.
4. **Test consistency (minor, not a standards breach)** —
   `frontend/components/Entity/History.test.ts`:
   `en: mergeCatalogs({}, englishOverrides)` omits upstream `en.json`, unlike
   sibling `Tabs.test.ts` and ADR 0014’s upstream-then-overlay loading; and
   `expect(hasTestId(html, "history-offline-window")).toBe(true)` is
   immediately repeated via `expect(html).toContain(...)`.

## Fixes in `fe649286`

- Renamed `sameHistoryNamedRef` to `sameHistoryNamedEntityId` and clarified the
  doc comment that comparison is by entity id.
- Removed the redundant `!hasLocation ||` guard in `historyCreatedDetails`;
  it now calls `historyPlacementShowsParent({ location, parent })` directly.
- `History.test.ts` now merges upstream `en.json` with the English overlay
  (`mergeCatalogs(en, englishOverrides)`) and drops the duplicate
  `history-offline-window` assertion.
- Kept the explicit two-row move markup in `History.vue` as an accepted
  judgement call: the rows have different icons and labels, and extracting a
  component for two rows would be over-engineering.

## Re-review at `fe649286`

**Final verdict: approve on the Standards axis; no remaining findings.**

All prior findings are resolved:

1. **Duplicated Code / redundant guard** — fixed; `historyCreatedDetails`
   calls `historyPlacementShowsParent` directly. With absent `location`,
   `location` is `null` and the helper still returns `true`, matching the tests
   for `{ parent: shelf }` and `{ location: null, parent: null }`.
2. **Mysterious Name** — fixed; `sameHistoryNamedEntityId` clearly states
   id-only entity comparison, and the `historyPlacementShowsParent` doc comment
   says “entity ids differ”.
3. **Test consistency** — fixed; English catalogs now merge upstream `en.json`
   with `englishOverrides`, matching `Tabs.test.ts` and ADR 0014, and the
   duplicate assertion is removed.
4. **Move-row markup duplication** — accepted judgement call, not re-raised.

No new standards violations or baseline smells found in the current diff.
Documented standards remain satisfied: frontend instructions, localization
README/ADR 0014, ADR 0025, `AGENTS.md` and `CONTRIBUTING.md`. No decision
record is needed for this presentation fix.

## Verification at `fe649286`

- `cd frontend && pnpm exec vitest run --config ./test/vitest.config.ts lib/entity-history.test.ts components/Entity/History.test.ts components/Entity/Tabs.test.ts lib/offline/collection-reader-history.test.ts composables/use-collection-reader.test.ts`
  — 5 files, 27 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://127.0.0.1:3103 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts offline-pwa-history.browser.spec.ts --reporter=line --workers=4`
  — 24 tests pass across chromium, firefox and webkit.
- `git diff --check 5fe726221d26f6d8c96c95a78d69ea0f1d31e69a...HEAD` — clean.
