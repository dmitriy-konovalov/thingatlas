# Code review — Spec axis (#300)

## Scope

- Fixed comparison base: `9c28e742047db3d5cc557447ba3457a3c1fb1321` (merge
  commit of PR #305, current base).
- Reviewed commits: `d0594822` (initial implementation), `a01b1453` (review
  fixes), `21b10cff` (locale duplicate cleanup), `52332a6c` (remove unused
  created-payload helper). Final code state is `52332a6c`.
- Diff command: `git diff 9c28e742...HEAD`.
- Spec sources: GitHub issue #300, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json`, and
  `docs/contracts/entity-history-v1.examples.json`.

## Initial review at `d0594822`

(a) Requirements missing or partial: none found. The reader method, shared
`Entity/History.vue` component, item and location routes, en/ru localization,
read-only presentation, and Playwright coverage of open/filter/load-more/empty/
source/author/mobile match the issue.

(b) Behaviour not asked for (scope creep):

- **Read-only badge.** Spec: «История только для чтения: не показывать
  элементы редактирования/удаления событий.» The diff added an unrequested
  `history.read_only` badge. Harmless, but extra UI beyond hiding edit/delete
  controls.
- **New “Details” tab and duplicate navigation on locations.** Spec: «Место: в
  `frontend/pages/location/[id]/index/index.vue` добавить кнопку/вкладку
  «История» на `/location/{id}/history`». The diff added a two-tab bar using a
  new `history.tabs.details` key duplicating `items.details`, and
  `location/.../history.vue` rendered its own separate header/back-link +
  active “History” button instead of sharing that tab bar.

(c) Implemented but looks wrong:

- **Russian glossary terminology.** `GLOSSARY.md`: “In the Russian interface,
  use «Источник истории».” `ru.json` set `history.source.label` to «Источник»;
  the section heading used «История» where the glossary term is «История
  сущности» (the tab label «История» is explicitly required by the issue).
- **Author/source deduplication can misattribute events.** Spec: «автор и
  значок источника». `eventHasDifferentMeta()` compared only `actor.name` and
  `source`, ignoring `actor.id` and `actor.kind`; two actors sharing a display
  name (or user/system pair with the same name) in one revision would suppress
  per-event attribution.

## Resolution at `a01b1453`

- Removed the unrequested read-only badge and its locale key; history remains
  read-only by showing no edit/delete controls.
- Location details and history pages now share the same Details/History tab bar
  (reusing `items.details`), with the location name as a separate back link on
  the history page; removed the duplicate `history.tabs.details` key.
- `history.title` is «История сущности» / “Entity history” and
  `history.source.label` is «Источник истории»; `history.tab` stays «История»
  per the explicit issue wording.
- `eventHasDifferentMeta` now compares `actor.id` and `actor.kind` in addition
  to name/source.
- The helper refactor preserves payload parsing, grouping, pagination and
  formatting behaviour; tests were updated accordingly.

## Final re-review at `52332a6c`

**Final Spec verdict: pass — no remaining findings.**

- `frontend/locales/en.json` and `ru.json` are byte-identical to base
  `9c28e742` (no `history` block, no stale `read_only`, `tabs.details`, or old
  title/source values).
- `frontend/localization/en.json` and `ru.json` each carry the same 48 `history`
  keys; `history.back_to_location` is gone; `history.title` is “Entity history”
  / «История сущности» and ru `history.source.label` is «Источник истории».
- All prior findings remain fixed: read-only badge removed, shared location
  Details/History tabs reusing `items.details`, actor id/kind comparison in
  `eventHasDifferentMeta`.
- Issue #300 requirements (reader method, shared component, item/location
  routes, filters, revision grouping, moves, before/after changes, source/author,
  load-more, states, responsive layout, read-only, localization, Playwright
  coverage) are satisfied.

## Verification

- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts lib/entity-history.test.ts lib/api/classes/items.test.ts composables/use-collection-reader.test.ts localization/saas-locales.test.ts locales/locale-parity.test.ts`
  — 5 files, 31 tests pass (grouping across page boundaries, deduplication,
  payload parsing, API query serialization, reader online fallback, locale
  parity).
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts`
  — 9 tests pass across chromium, firefox and webkit: item tab route, grouped
  revision with move + changes, old/new values, DateTime/Currency formatting,
  author/source badges, filters (all/movement/change), cursor load-more without
  losing events, empty/filtered-empty/error/retry states, location route, mobile
  overflow checks at 320/390 px, and no edit/delete controls.
- CI follow-up: the first PR run failed only in webkit because the production
  PWA service worker bypassed `page.route` mocks for later history requests and
  sent them to the real API, which returned 401. The spec now sets
  `test.use({ serviceWorkers: "block" })` like the other mock-based specs. The
  spec was re-run against the production build (`pnpm run build`, served with
  SPA fallback): 9 tests pass across chromium, firefox and webkit.
- `cd frontend && pnpm run typecheck`, `pnpm run lint:ci`, `pnpm run build`,
  `./.github/scripts/verify-license-notices.sh`, `git diff --check` — all pass
  (lint retains one pre-existing warning in `locales/zh-TW.test.ts`).
- Offline snapshot/display are separate tasks #299/#301 and are intentionally
  not implemented here; the reader's local branch is documented for #301.
