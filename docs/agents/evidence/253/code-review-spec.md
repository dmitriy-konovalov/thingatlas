# Spec review — Issue #253

Comparison base: `e6ac9f9a` (main before #253).
Reviewed commits: `f39b1a8e` (implementation), `638c506a` (review fixes).
Diff command: `git diff e6ac9f9a...HEAD`.

Spec sources: issue #253 scope and acceptance criteria, map #240 decisions,
ADR 0024, `docs/offline-pwa-v1.md` (Offline writes: operation matrix, bulk
actions/batches, online-only operations, observable checks),
`docs/contracts/offline-write-v1.examples.json`, `GLOSSARY.md` and
`docs/offline-pwa-client.md`. #248/#251 are still in progress and were to be
extended additively without rewriting their screens/interfaces.

## Initial Spec review (`f39b1a8e`)

Verdict: **FINDINGS** (not PASS).

### Missing or partial

1. **Online-only admin guards were partial.** Only a subset of dialogs and
   tools handlers were guarded; collection admin pages (`/collection`,
   `settings`, `members`, `invites`, `notifiers`, `tools`) stayed reachable
   offline in a prepared copy. Spec: online-only administrative routes keep
   their online-only guards and never become editable offline.
2. **Selected-but-missing UUIDs disappeared from bulk results.** `runBatch`
   skipped IDs absent from the local snapshot and `BatchResultPanel` rendered
   only saved operations, so skipped selection entries were not counted as
   needing attention. Spec: a bulk action freezes selected UUIDs and shows a
   partial result.

### Scope creep

3. `PageQRCode.vue` replaced the server `/qrcode` route for all collections,
   including online pages. Spec keeps the online labelmaker and requires
   offline printing only from the prepared local copy.
4. `pages/reports/label-generator.vue` changed asset-ID formatting for all
   collections, altering online label output.

### Implemented but wrong

5. **Base records were not frozen at action time.** `runBatch` read the local
   view after async availability checks; only selected IDs were frozen.
   Spec: the client freezes selected record IDs and their current base records
   at action time.
6. **Empty chosen copy prefix was overridden.** `buildEntityDuplicateDraft`
   replaced `copyPrefix: ""` with `"Copy of "`, contradicting a custom empty
   prefix setting.
7. **Batch result Hide did not hide.** `dismiss()` cleared the active batch,
   then the watcher immediately re-selected the latest open batch.
8. **Empty tag-only bulk reported failure.** With empty add/remove lists,
   all records were skipped and callers showed `offline.batch.failed`.
9. **Combined editor save could split one save silently.** Saving an update
   and a move sequentially returned `true` after the first queued and the
   second failed, while the form reported failure.

## Resolution (`638c506a`)

1. Added `isPreparedOfflineOnlineOnlyRoute` / redirect handling for
   `/collection`, `/collection/settings`, `/collection/members`,
   `/collection/invites`, `/collection/notifiers` and `/collection/tools` in
   both auth middleware and layout watcher; `/collection/entity-types` is
   left available for #248.
2. `runBatch` passes skipped UUIDs to `setActiveEntityBatch`; the batch panel
   displays them as attention entries and includes them in total/attention.
3. `PageQRCode.vue` uses the server `/qrcode` route online and local SVG only
   when offline/unavailable; online behavior is preserved.
4. `label-generator.vue` keeps server QR and original `fmtAssetID` formatting
   online; confirmed local copy uses raw asset IDs and local SVG only for
   offline/prepared copies.
5. `saveSingle` and `runBatch` capture the local action context before async
   availability checks; drafts are built from that frozen base.
6. `buildEntityDuplicateDraft` now defaults only when `copyPrefix` is
   `undefined` and preserves an explicitly empty prefix; unit test covers it.
7. `dismissedBatchKey` prevents re-selecting a dismissed batch; E2E asserts
   the panel disappears.
8. Empty add/remove tag bulk returns `no_changes` and closes silently.
9. Combined editor save discards earlier queued drafts when a later draft
   fails, retains status only for accepted operations, and returns `false`.

## Re-review at `638c506a`

Verdict: **PASS**. All nine findings verified fixed; no remaining
spec-blocking findings. Non-blocking note: skipped bulk UUIDs are kept in
module memory only and are not restored after a full page reload; actual batch
commands and their partial results persist in IndexedDB.
