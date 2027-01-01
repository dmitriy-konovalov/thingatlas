# Code review — Spec axis (#314)

## Scope

- Fixed comparison base: `d26aab4c8c63ba3cb845e8068286c9889a1a0b45` (merge
  commit of PR #313, current `main`).
- Reviewed commits:
  - `4827a8dd` feat(history): fit entity tabs on mobile (#314)
  - `88e0836c` fix(history): address #314 review findings
- Diff command: `git diff d26aab4c8c63ba3cb845e8068286c9889a1a0b45...HEAD`.
- Spec source: GitHub issue #314 «История 12 — Уместить вкладки карточки в
  экран мобильного», map issue #291, and the agreed grilling decisions
  (shared adaptive tabs, mobile 2-column grid, tab order, localization overlay).

## Review at `4827a8dd`

### (a) Missing or partial requirements

No implementation gaps found. Verified against the spec:

- Shared adaptive `Entity/Tabs.vue` component used on the item card, location
  details page, and location history page.
- Tab orders match: item `details → maintenance → edit → history` (`edit`
  omitted read-only), location `details → history`; history is last.
- Mobile grid: `grid-cols-2` below `sm`; odd last tab gets `col-span-2` (3-tab
  read-only case); `sm:inline-flex` restores the single desktop row. Touch
  targets use `min-h-10` (40px); labels wrap without truncation
  (`whitespace-normal break-words`).
- Active tab is derived from the current route path; history tab content is
  untouched; new copy is added only to `frontend/localization/{en,ru}.json`.
- Tests cover tab order and active state, and Playwright covers 320/390px
  overflow and existing history flows.

### (b) Behaviour not asked for (scope creep)

None. Changes are limited to the shared tab bar, its route helper,
localization, tests, and replacing the three existing tab-bar call sites.

### (c) Implemented but looks wrong

No correctness defects found.

Non-blocking observations:

- Process requirement «Перед проектированием и вёрсткой прочитать и применить
  скилл `frontend-design`» is not verifiable from the diff alone; the skill
  was loaded and applied before layout work.
- The new Playwright test exercises the 4-tab item and 2-tab location bars,
  not the 3-tab read-only mobile geometry; the component test verifies
  `col-span-2` on the last tab, so the requirement is covered at unit level.
- Desktop uses hand-replicated `ButtonGroup` rounding selectors
  (`data-button=true`) instead of reusing `ButtonGroup`; visually equivalent
  in current markup, slightly more fragile if button attributes change.

## Re-review at `88e0836c`

**Final verdict: Spec pass — no findings.** The follow-up only extracts
`mergeCatalogs` into `frontend/test/support/locale-catalogs.ts` and removes
query/hash stripping from `normalizeEntityTabPath`; `route.path` never contains
those, so active-tab matching and all spec-facing behavior are unchanged. No
scope creep introduced. All previously reviewed requirements remain satisfied.

## Verification at `88e0836c`

- `cd frontend && pnpm exec vitest run --config ./test/vitest.config.ts lib/entity-history.test.ts lib/entity-tabs.test.ts components/Entity/Tabs.test.ts localization/saas-locales.test.ts locales/locale-parity.test.ts lib/offline/collection-reader-history.test.ts composables/use-collection-reader.test.ts`
  — 7 files, 44 tests pass.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://127.0.0.1:3000 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts offline-pwa-history.browser.spec.ts --reporter=line`
  — 21 tests pass across chromium, firefox, and webkit.
