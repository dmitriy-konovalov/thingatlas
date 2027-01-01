# Code review — Standards axis (#314)

## Scope

- Fixed comparison base: `d26aab4c8c63ba3cb845e8068286c9889a1a0b45` (merge
  commit of PR #313, current `main`).
- Reviewed commits:
  - `4827a8dd` feat(history): fit entity tabs on mobile (#314)
  - `88e0836c` fix(history): address #314 review findings
- Diff command: `git diff d26aab4c8c63ba3cb845e8068286c9889a1a0b45...HEAD`.
- Standards sources: `AGENTS.md`, `.github/instructions/frontend.instructions.md`,
  `CONTRIBUTING.md`, `frontend/localization/README.md`, ADR 0014, ADR 0025,
  `docs/agents/domain.md`, `GLOSSARY.md`, plus the Fowler smell baseline.

## Initial review at `4827a8dd`

**No hard violations of documented standards found.**

Compliance notes:

- `Tabs.vue` uses `<script setup lang="ts">`, explicit application imports, and
  reuses `components/ui/button`. `useRoute()` is a configured Nuxt composable
  import, so its omission from imports is allowed.
- New strings in `frontend/localization/en.json` / `ru.json` follow ADR 0014
  and the localization README. The generic `frontend.instructions.md`
  reference to `locales/` is superseded for new SaaS copy by the specific
  overlay rule.
- Tests are focused Vitest and Playwright coverage; localization tests cover
  both overlay locales. No unrelated files or scope drift found.

Judgement calls — baseline smells:

1. **Duplicated Code / borderline `frontend.instructions.md` “Reuse
   `components/ui/`” — `frontend/components/Entity/Tabs.vue`.** The `sm:`
   grouped-button radius selectors repeat the grouped-button contract from
   `frontend/components/ui/button/ButtonGroup.vue`.
2. **Duplicated Code — `frontend/components/Entity/Tabs.test.ts`.**
   `mergeCatalogs` duplicated the helper in
   `frontend/localization/saas-locales.test.ts`.
3. **Speculative Generality — `frontend/lib/entity-tabs.ts`.**
   `normalizeEntityTabPath` stripped query/hash although the only production
   caller passes `route.path`.

## Fixes in `88e0836c`

- Extracted `mergeCatalogs` into `frontend/test/support/locale-catalogs.ts` and
  imported it in both `localization/saas-locales.test.ts` and
  `components/Entity/Tabs.test.ts`.
- Simplified `normalizeEntityTabPath` to trailing-slash normalization and
  removed the query/hash test case.
- Kept the hand-written `sm:` rounding selectors in `Entity/Tabs.vue` as an
  accepted judgement call: `ButtonGroup` applies grouped child selectors at all
  breakpoints, while the mobile grid needs individually rounded buttons with
  gaps; reusing it would require overriding its internal selectors or adding a
  new prop. `ButtonGroup` remains untouched.

## Re-review at `88e0836c`

**Final verdict: Standards pass.** No remaining hard violations or blocking
findings; the only remaining item is the accepted `ButtonGroup` rounding
judgement call above.

## Verification at `88e0836c`

- `cd frontend && pnpm exec vitest run --config ./test/vitest.config.ts lib/entity-history.test.ts lib/entity-tabs.test.ts components/Entity/Tabs.test.ts localization/saas-locales.test.ts locales/locale-parity.test.ts lib/offline/collection-reader-history.test.ts composables/use-collection-reader.test.ts`
  — 7 files, 44 tests pass.
- `cd frontend && pnpm run typecheck` — exit 0.
- `cd frontend && pnpm run lint:ci` — exit 0; only pre-existing
  `locales/zh-TW.test.ts` warning.
- `cd frontend && pnpm run build` — exit 0; PWA build check passed.
- `cd frontend && E2E_BASE_URL=http://127.0.0.1:3000 pnpm exec playwright test -c ./test/playwright.config.ts entity-history.browser.spec.ts offline-pwa-history.browser.spec.ts --reporter=line`
  — 21 tests pass across chromium, firefox, and webkit.
- `git diff --check d26aab4c8c63ba3cb845e8068286c9889a1a0b45...HEAD` — clean.
