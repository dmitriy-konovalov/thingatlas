# Code review — Spec axis (#252)

## Scope

- Fixed comparison base: `ab0ab48c` (`origin/main`, after #245).
- Initial implementation commit: `5ae74995`, reviewed via
  `git diff ab0ab48c...5ae74995`.
- Fix commit: `94454274`, re-reviewed via `git diff ab0ab48c...94454274`.
- Final fix commit: `17b2685a`, final check at HEAD `17b2685a`.

Spec sources: issue #252 acceptance criteria and scope, map #240 decisions,
ADR 0024, ADR 0022, `docs/offline-pwa-v1.md` (Offline writes, queue states,
command results, access/session/membership/sign-out, named outcomes and
observable checks), and `GLOSSARY.md`.

## Initial review result (5ae74995)

### Missing or partial

1. **Uncertain old creations were under-detected.** `isUncertainOldCreation()`
   only covered `requires_review` and explicit unknown-outcome codes. A creation
   paused after `network_error`/`timeout`/5xx or persisted `pending` with an
   in-flight lease could also have reached the server and still needs
   reconciliation before transfer.
2. **Excluded old-basis operations could not be resolved.** `review.vue` omitted
   old-basis operations from the problem/other lists while transfer cards only
   offered select/apply, leaving old deletes, moves, bulk actions, missing
   targets and already-present creations queued with no user action.
3. **Old tabs were not closed on sign-out/removal.** Only the acting tab
   cancelled its own in-flight work; another open tab kept its copy and work.

### Scope creep

- No material scope creep in touched surfaces. `acceptServerOperation` applied
  conflict records directly into the confirmed snapshot store beyond a pure UI
  action (addressed below).

### Implemented but wrong

4. **Accepting server state bypassed state-revision ordering.** Conflict
   `current`/`removed` records were applied to `copy.snapshot` without updating
   `write.stateRevision` or retaining an overlay, so a later snapshot with a
   lower revision could overwrite accepted values.
5. **Sign-out confirmation omitted hidden queue counts.** `getQueueSummary()`
   counts only visible copies, so a queue in a temporarily hidden copy was
   deleted by sign-out without being included in the confirmation count.

## Resolution (94454274)

1. `isUncertainOldCreation()` now treats old creations as uncertain for
   `requires_review`, `pending` with an in-flight lease, paused after
   network/timeout/offline/malformed/retryable/5xx-like errors, and explicit
   unknown outcomes; unit tests cover these cases.
2. Old-basis transfer cards expose explicit discard actions; the Playwright
   transfer test discards an excluded old delete and verifies queue and overlay
   removal.
3. `OfflineSyncClient` broadcasts collection/principal purges via
   `BroadcastChannel` with a `storage` event fallback; receiving tabs abort
   in-flight snapshot/file/write work, clear runtime state and refresh. The
   Playwright two-tab test verifies the other tab updates to the removed copy.
4. `acceptServerOperation()` raises copy `write.stateRevision` to the accepted
   conflict revision and stores a revisioned confirmed overlay; a lower-revision
   snapshot cannot roll back accepted values. Unit test covers the stale
   snapshot.
5. Added `countUnsubmittedOperations()` / `getUnsubmittedCount()` counting all
   unsubmitted operations including hidden copies; sign-out and copy removal
   confirmations use it. Unit test covers a hidden copy.

## Final review and check (17b2685a)

The re-review at `94454274` found one remaining issue: old-membership transfer
cards offered «Принять серверное», and `acceptServerOperation()` could apply
old-membership conflict `current` records into a fresh new-membership snapshot.

Resolution at `17b2685a`:

- Old-membership cards now offer only discard (and transfer selection for
  eligible operations); a Playwright assertion verifies no accept-server action
  exists on old/excluded cards.
- `OfflineStore.acceptServerOperation()` validates the copy's current write
  basis with `operationMatchesWriteBasis()` before deleting or applying
  anything, returning `write_basis_mismatch` for old-membership/epoch operations
  or basis-less copies. Unit test confirms the old queue and fresh snapshot are
  unchanged.
- Final spec re-check: **PASS** — no remaining #252 acceptance gap or contract
  violation. Minor note only: the generic `transfer_failed` toast is used for
  the `write_basis_mismatch` refusal in `acceptServer()`; this does not affect
  observable correctness required by #252.
