# Code review — Spec axis (#245)

## Scope

- Fixed comparison base: `8910b8e0` (`main` after #242/#243/#241 integration).
- Initial implementation commit: `37f096cd`, reviewed via
  `git diff 8910b8e0...37f096cd`.
- Fix commit: `df1f7f4f`, re-reviewed via `git diff 8910b8e0...df1f7f4f`.
- Final cleanup commit: `75da0034`, final check at HEAD `75da0034`.

Spec sources: issue #245, map #240 decisions, ADR 0024,
`docs/offline-pwa-v1.md` (Offline writes, access/session/membership table and
observable checks 17–33), and
`docs/contracts/offline-write-v1.examples.json`.

## Initial review result (37f096cd)

### Missing or partial

- **Barrier handling did not cancel sibling in-flight requests.** On a `401`
  or temporary refusal, the failing operation paused and the pass stopped, but
  other operations claimed concurrently in the same pass kept their requests
  running. Contract requires `401` to pause sending and temporary refusal to
  hide the copy and pause sending/staging.

### Scope creep

- `getQueueSummary()`, reactive `queueSummary`, and new state fields
  (`queueCounts`, `writesSyncing`) overlap #252 presentation. Accepted as
  defensible support for cross-collection progress and durable queue counts.

### Implemented but wrong

1. **Unreadable `403` body was treated as final refusal.**
   `classifyCommandResponse` returned `final_refusal` when reading the body
   threw, which would delete the copy, queue, local effects and files. Contract
   allows final refusal only for explicit `collection_access_lost`; unparsable
   responses are unknown/retryable and must not delete or hide data.
2. **`useOfflineMode.initializeForUser` cleared the session barrier on every
   authenticated navigation** by calling `client.notifyAuthenticated()` for the
   same principal. After `401`, navigating retried sending without a fresh
   sign-in.
3. **`retryOperation` cleared global session/offline barriers.** Retrying one
   recoverable command (for example `503`) could resume all collections after a
   `401` session barrier.

## Resolution (df1f7f4f)

1. `classifyCommandResponse` now treats an unreadable body as an unparsed
   response; `403` only becomes final refusal on explicit
   `collection_access_lost`. Added a stream-error `403` test.
2. `useOfflineMode` no longer calls `notifyAuthenticated` on navigation. When a
   session barrier is active it requests a fresh snapshot confirmation under
   the same principal; only a confirmed `200` clears the barrier (another
   `401` or network failure leaves it paused).
3. `retryOperation` and `retryWrites` clear only per-command backoff/retry
   timers; they no longer clear `sessionPaused` or `offlineEvent`. Added tests
   that manual retry is blocked during a `401` barrier while manual retry after
   `503` still sends immediately with the same ID.
4. Added sibling barrier abort/pause for `401`, temporary refusal, membership
   change and final refusal, with a `401` sibling test.

Re-review at `df1f7f4f` confirmed all prior findings resolved. Residual minor
note: the `401` sibling abort was collection-scoped while other collections
could still have in-flight requests; a cross-collection abort would be
cleaner.

## Final check (75da0034)

Final verdict: **PASS**. `75da0034` widened the `401` barrier abort to sibling
in-flight requests across every collection runtime while preserving per-scope
leases and pause errors; temporary/membership/final barriers stay
collection-scoped. Extracted `abortInflightEntry` helper preserves timer cleanup.
No new spec regression; all #245 acceptance criteria remain covered.
