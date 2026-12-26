# Standards review — Issue #255 (offline write acceptance)

Comparison base: `1cbce021` (main)
Initial reviewed head: `2e6e273c`
Final reviewed head: `a763106e` (commits `2e6e273c`, `a763106e`)
Diff: `git diff 1cbce021...a763106e`

Standards sources: `CONTRIBUTING.md`, `AGENTS.md`,
`.github/instructions/frontend.instructions.md`,
`.github/instructions/backend-internal-data.instructions.md`,
`.github/instructions/backend-internal-core-services.instructions.md`,
`docs/offline-pwa-v1.md`, `docs/adr/0022-offline-collection-copies.md`,
`docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-client.md`,
`docs/offline-pwa-acceptance.md`, `docs/agents/domain.md`,
`docs/agents/issue-tracker.md`, plus the Fowler smell baseline.

## Final verdict: PASS

No blocking documented-standard violations remain.

## Resolved from round 1 (`2e6e273c`)

1. Evidence report claim about `MEASURE_WRITE` measurements was corrected:
   save/originals preparation happens once and is excluded from the #255
   table; read-only `firstSave`/`originals`/`refresh` belong to #178, and raw
   output is linked as `measurements-255.json` and matches the tables.
2. The stale `measure-offline-pwa.mjs` header now documents both modes,
   `MEASURE_ONLY`, `MEASURE_BUILD`, and "seeds collections".
3. Unrelated formatting churn in `fetch`, login/register payloads and
   `setCPUThrottlingRate` was reverted.
4. README records fail-with-defect evidence for the maintenance fix:
   `entity.create`-only predicate gives `1 failed | 11 passed`; fixed gives
   `12 passed`.
5. The shared predicate `isOfflineEntityCreationOperation` now lives in
   `write-queue.ts` and is reused by `maintenance-forms.ts`,
   `entity-forms.ts`, and `attachment-writes.ts`; no circular runtime import.
6. Hosted evidence now distinguishes mocked hosted Playwright UI specs from
   the unrun real hosted/Keycloak stand, and quota evidence is labelled as
   simulated.

## New browser user-switch test (`a763106e`)

No hard issue found. It verifies observable behavior with the real backend,
asserts the queued edit is not sent under user B, checks server state for user
A is unchanged, and runs in Chromium/Firefox/WebKit. The single Node `fetch`
verification request is a style inconsistency, not a standard breach.

## Non-blocking notes (judgement calls only)

- `measure-offline-pwa.mjs` still repeats the checkbox-state check and four
  deadline/sleep polling helpers; `measureCollection` keeps both modes in one
  function.
- `offline-write-acceptance.browser.spec.ts` and other offline specs repeat
  raw IndexedDB helpers (`readQueue`, `waitForPreparedCopy`, store counts).
- The measurement table summary appears in both `evidence/255/README.md` and
  `docs/offline-pwa-acceptance.md` (full report vs short acceptance summary).
- README now names `a763106e` as the final reviewed/tested slice after fixes;
  the raw measurement JSON was captured on `2e6e273c` before the
  behavior-equivalent helper refactor (documented in README).
