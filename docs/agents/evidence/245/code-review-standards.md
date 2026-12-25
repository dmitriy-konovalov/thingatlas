# Code review — Standards axis (#245)

## Scope

- Fixed comparison base: `8910b8e0` (`main` after #242/#243/#241 integration).
- Initial implementation commit: `37f096cd`, reviewed via
  `git diff 8910b8e0...37f096cd`.
- Fix commit: `df1f7f4f` (`fix(offline): address #245 review findings on barriers and retries`),
  re-reviewed via `git diff 8910b8e0...df1f7f4f`.
- Final cleanup commit: `75da0034` (`fix(offline): widen session barrier abort across collections (#245)`),
  final check at HEAD `75da0034`.

Standards sources: `AGENTS.md`, `.github/instructions/frontend.instructions.md`,
`CONTRIBUTING.md`, `docs/agents/domain.md`, ADR 0022/0024, offline contract v1
and `docs/offline-pwa-client.md`. Baseline Fowler smells were used as
judgement-call heuristics only; repo standards override them.

## Initial review result (37f096cd)

Hard violations of documented standards: none found.

Judgement calls / baseline smells:

- **Duplicated Code (`client.ts`)** — `writePausedReasonFor` and
  `checkWriteAvailability` repeated the hidden/compatibility/session/membership
  barrier chain.
- **Speculative Generality / doc mismatch** — `OfflineWritePauseReason`
  included `"final_refusal"`, which `writePausedReasonFor` never returned.
- **Mysterious argument** — `removeCollection` aborted writes with reason
  `"close"` instead of a removal-specific reason.
- **Duplicated Code (`client.ts` / `store.ts`)** — membership-change stop is
  handled in both the sender and `recordOutcome`; kept because the store
  persists `requires_review` while the client records the stopped basis and
  aborts siblings.
- **Duplicated Code (`command-outcome.ts`)** — unreadable-body catch duplicated
  401/403 classification and diverged from parsed 403 handling.
- **Misplaced comment (`store.ts`)** — the `claimOperation` JSDoc was left
  above the new `renewLease` method.
- **Primitive Obsession (`write-queue.ts`) / Repeated Switches (`write-interface.ts`)** —
  `OfflineOperationDraft.type` remains a string validated against the closed
  matrix; fallback and failure mapping are separate small switches.
- **Duplicated Code (`use-offline-mode.ts`)** — write wrapper functions repeated
  the refresh-state-and-summary tail.

## Resolution (df1f7f4f)

- Added `writeBarrierFor` shared by availability, state and sending.
- Removed `"final_refusal"` from `OfflineWritePauseReason` and the client doc.
- Added `"removed"` abort reason for `removeCollection`.
- Fixed store JSDoc placement for `claimOperation` and `renewLease`.
- Unified unreadable-body classification with the normal unparsed-response
  path, so an unreadable `403` can never become a final refusal.
- Extracted `runWriteAction` in `use-offline-mode.ts`.
- Updated `docs/offline-pwa-client.md` and the frontend transport exemption
  wording in `.github/instructions/frontend.instructions.md`.

## Re-review (df1f7f4f)

All earlier standards findings were confirmed addressed. Remaining
non-blocking judgement calls: duplicated membership barrier persistence in
client/store; `string` command type on drafts; small switches over blocked
reasons; and repeated inflight-abort loop.

## Final check (75da0034)

Final verdict: **no documented-standard violations**. `75da0034` extracted
`abortInflightEntry` (removing the repeated abort loop), added the missing
`OfflineOperationError` type import, and widened the session barrier abort
across collections. One minor non-blocking style note remains: the boolean
`allCollections` positional flag on `abortSiblingWrites` could be an options
object. No hard findings; merge-ready from Standards axis.
