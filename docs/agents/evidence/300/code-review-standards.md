# Code review — Standards axis (#300)

## Scope

- Fixed comparison base: `9c28e742047db3d5cc557447ba3457a3c1fb1321` (merge
  commit of PR #305, current base).
- Reviewed commits: `d0594822` (initial implementation), `a01b1453` (review
  fixes), `21b10cff` (locale duplicate cleanup), `52332a6c` (remove unused
  created-payload helper). Final code state is `52332a6c`.
- Diff command: `git diff 9c28e742...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/adr/0014-saas-localization-overlay.md`,
  `frontend/localization/README.md`, `frontend/plugins/i18n.ts`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`, and nearby frontend
  component/page/API patterns.

## Initial review at `d0594822`

Hard violations:

1. **Localization overlay — `frontend/locales/en.json`, `frontend/locales/ru.json`.**
   77 new `history.*` keys were added directly to the upstream/Weblate
   dictionaries. `docs/adr/0014-saas-localization-overlay.md` and
   `frontend/localization/README.md` say `frontend/locales/` is upstream-owned,
   new source keys belong in `frontend/localization/en.json`, and "The upstream
   locale files are not edited by this work." Move these keys and Russian copy
   to `frontend/localization/{en,ru}.json`.
2. **Russian glossary terms — `frontend/locales/ru.json` (and E2E expectations).**
   `history.tab` and `history.title` were «История», and `history.source.label`
   was «Источник». `GLOSSARY.md` (Entity history, History source) requires
   «История сущности» and «Источник истории» in the Russian interface.

Judgement calls (baseline smells):

- **Duplicated Code** — `History.vue` `loadFirstPage()`/`loadMore()` repeated
  request-sequence, cursor, error and loading state handling; extract a shared
  page loader.
- **Duplicated Code / Feature Envy** — `createdDetailRows()` re-read
  `event.payload` and checked `"location" in raw` / `"parent" in raw`; payload
  presence logic belongs in `entity-history.ts`.
- **Duplicated Code** — filter union defined twice (`items.ts` and
  `entity-history.ts`); `HistoryValue.vue` reimplemented `isRecord` and numeric
  price parsing.
- **Repeated Switches / Primitive Obsession** — field-key string prefixes were
  switched in both `entity-history.ts` and `HistoryValue.vue`; `History.vue`
  kept parallel `KIND_ICONS`, `KIND_TONES`, `SOURCE_ICONS` maps.
- **Divergent Change** — `HistoryValue.vue` renders many value families in one
  component (`ValueKind`).
- **Speculative Generality** — `historyNamedRef`, `historyPlacement`,
  `compareHistoryEvents` exported with no external callers; `causeEventId`
  parsed but not displayed.

## Resolution at `a01b1453`

- **Hard finding 1 partially resolved:** all `history.*` keys were added to
  `frontend/localization/{en,ru}.json` (48 leaf keys each), but the upstream
  dictionaries still contained the original block. The re-review caught the
  remaining duplicate.
- **Hard finding 2 resolved:** Russian overlay has `history.title` =
  «История сущности» and `history.source.label` = «Источник истории».
  `history.tab` remains «История» as the explicit label required by #300; the
  Standards re-review accepted this because the full glossary term is present in
  the section title.
- Duplication/switch findings resolved by extracting `historyCreatedDetails`,
  `historyIsRecord`, `historyNumericValue`, `historyAddressedField` and
  `requestHistory`, centralizing `HISTORY_FILTERS`/`HistoryFilter`/
  `EntityHistoryQuery` in `non-generated.ts`, and merging `KIND_META`.
- Internal helpers are no longer exported.

## Final re-review at `52332a6c`

**Verdict: PASS — no hard violations remain.**

- `frontend/locales/{en,ru}.json` now match base `9c28e742` exactly; all new
  `history.*` keys live in `frontend/localization/{en,ru}.json` (48 leaf keys
  each), with `history.back_to_location`, `history.read_only`, and
  `history.tabs.details` removed.
- Russian overlay uses `history.title = «История сущности»` and
  `history.source.label = «Источник истории»`; `history.tab = «История»`
  remains acceptable as the explicit label required by issue #300.
- `historyCreatedPayload` and its type are gone; tests use
  `historyCreatedDetails`; prior duplication and switch findings are resolved.

Remaining non-blocking judgement calls:

- `HistoryValue.vue` still renders many value families in one component
  (`ValueKind`) — Divergent Change if it grows.
- `History.vue` keeps `KIND_META`/`SOURCE_ICONS` beside
  `HISTORY_KIND_KEYS`/`HISTORY_SOURCE_KEYS` — minor parallel maps.

## Verification

- `cd frontend && pnpm run typecheck` — exit 0 (only pre-existing Nuxt
  component/plugin warnings).
- `cd frontend && pnpm run lint:ci` — 0 errors; one pre-existing warning in
  `locales/zh-TW.test.ts`.
- `cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts lib/entity-history.test.ts lib/api/classes/items.test.ts composables/use-collection-reader.test.ts localization/saas-locales.test.ts locales/locale-parity.test.ts`
  — 5 files, 31 tests pass.
- `cd frontend && E2E_BASE_URL=http://localhost:3000 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts`
  — 9 tests pass across chromium, firefox and webkit. The spec blocks service
  workers (`test.use({ serviceWorkers: "block" })`) so production PWA caching
  cannot bypass its `page.route` mocks; verified against the production build.
- `cd frontend && pnpm run build` — production build and PWA verification pass.
- `./.github/scripts/verify-license-notices.sh` — pass.
- `git diff --check` — pass.
- Backend/Go checks were not run: no backend files changed. Full E2E suite was
  not run locally; CI runs it on the PR.
