# Standards review — Issue #253

Comparison base: `e6ac9f9a` (main before #253).
Reviewed commits: `f39b1a8e` (implementation), `638c506a` (review fixes).
Diff command: `git diff e6ac9f9a...HEAD`.

Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
`.github/instructions/frontend.instructions.md`, `docs/offline-pwa-client.md`,
and the Fowler smell baseline (judgement calls; documented repo standards
override).

## Initial Standards review (`f39b1a8e`)

Verdict: **no hard violations**, six judgement-call smells.

Documented standards observed:

- TypeScript in `<script setup>`, explicit component imports and typed offline
  transports remain in their dedicated modules.
- New user-facing messages use `t(...)` keys added to both `en` and `ru`
  localization files; no new raw fetch or `useUserApi` bypass.
- New modules are documented in `docs/offline-pwa-client.md`; source
  identifiers/comments are English.

Baseline smells reported (all judgement calls):

1. Duplicated outcome handling in `ItemChangeDetails.vue` and
   `data-table-dropdown.vue` between single and batch paths.
2. Repeated error-status literal assignment in `use-entity-actions.ts`.
3. Repeated action-kind to command-type switch in `use-entity-actions.ts` and
   `entity-actions.ts`.
4. Unused `buildContext` export on the actions composable.
5. Repeated failure-literal objects in `runBatch`.
6. Combined editor save returned `true` after a partial save while showing an
   error toast.

## Resolution (`638c506a`)

1. Extracted `applySingleOutcome` / `applyBatchOutcome` helpers in
   `ItemChangeDetails.vue`.
2. Extracted `setErrorStatus` in `use-entity-actions.ts`.
3. Added shared `entityBatchCommandType(action)` in `entity-actions.ts`.
4. Removed the unused `buildContext` return value.
5. Added a `fail(...)` helper for batch early returns.
6. `useEntityEditWrite` now discards queued drafts when a later draft fails,
   clears status when nothing is retained, and returns `false`.

## Re-review at `638c506a`

Verdict: **PASS**. All six prior findings verified resolved; no new documented
standard breaches. Two non-blocking residual judgement smells remain:

- `data-table-dropdown.vue` still repeats single/batch outcome blocks; could
  mirror the `ItemChangeDetails.vue` helpers or lift them to a shared helper.
- `PageQRCode.vue` and `label-generator.vue` each express "use local QR
  renderer" with slightly different conditions; a shared helper could unify
  this decision.

Neither is a hard standard violation or blocks the task.
