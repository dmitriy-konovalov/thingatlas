# Spec review — Issue #255 (offline write acceptance)

Comparison base: `1cbce021` (main)
Initial reviewed head: `2e6e273c`
Final reviewed head: `a763106e` (commits `2e6e273c`, `a763106e`)
Diff: `git diff 1cbce021...a763106e`

Spec sources: GitHub issue #255, map #240 decisions,
`docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md` (Offline
writes, operation matrix, observable checks), `docs/offline-pwa-acceptance.md`,
`docs/agents/evidence/255/README.md`, `GLOSSARY.md`,
`docs/contracts/offline-write-v1.examples.json`.

## Final verdict: PASS

No blocking findings remain. All earlier Spec findings are resolved; remaining
items are explicit, disclosed gaps or non-blocking documentation nits.

## Resolved findings

1. **Hosted wording/overstatement.** Status now claims only self-host
   acceptance on SQLite/PostgreSQL plus in-process hosted contracts. Hosted
   table and skips state that shared hosted Playwright specs mock `/api/v1/**`
   and that the real Docker/Keycloak/HTTPS stand and hosted browser
   offline-write run were not executed. This is disclosed honestly as a gap,
   not an overclaim.
2. **Verified revision and raw measurements.** README records base `1cbce021`,
   verified slice `2e6e273c`, final reviewed slice `a763106e`, and links
   committed `measurements-255.json`. All 12 measurement table rows match the
   JSON (medians, min-max, request counts, bytes, collection composition and
   attachment sizes).
3. **User switch, two tabs, no device space.** New browser test switches to
   user B and asserts A's copies/queue/overlays/results/outgoingFiles are
   purged, B is cached, and A's server item is untouched
   (Chromium/Firefox/WebKit). Two-tab browser+unit coverage is stated
   accurately. No-space is marked "Пройдено (симуляция квоты/лимитов)" with
   physical disk left to #256.
4. **Measurement conclusion.** Removed the unagreed threshold and unmeasured
   local-overhead claims. Conclusion says no agreed threshold exists, full
   snapshots suffice for v1 on measured scale (~0.6 s typical, ~3.0-3.6 s
   large), and delta becomes justified only under a product-chosen
   budget/scale.
5. **WebKit and follow-up issue.** WebKit skip in the write chain is disclosed
   with existing coverage noted; baseline PostgreSQL defect is filed as open
   issue #271.
6. **Scope/formatting.** Formatting churn was reverted; `a763106e` adds a
   small shared predicate within limited-fix scope.
7. **Playwright counts.** README counts match the latest runs: SQLite
   `538 passed / 1 flaky / 37 skipped / 0 failed`; PostgreSQL
   `537 passed / 2 flaky / 37 skipped / 0 failed`.

## Remaining non-blocking notes

- Raw `measurements-255.json` has `build: null` and no commit SHA; the
  measured revision is recorded in README (JSON captured on `2e6e273c`, before
  the behavior-equivalent helper refactor). Re-running measurements with
  `MEASURE_BUILD=a763106e` would make the artifact self-describing.
- Real hosted stand/browser run, WebKit write-chain E2E and physical-disk
  exhaustion remain disclosed gaps / #256, not defects in the tested slice.
