# Code review — Standards axis (#249)

## Scope

- Fixed comparison base: `fa908dc9`.
- Reviewed commits: `2ccb1318`, `34ea4aab`, `77269d8c`, `859af63e`.
- Diff command: `git diff fa908dc9...HEAD`.
- Post-review branch update: merged `origin/main` `7ad81a52` (#247). The
  conflict resolution in `repo_offline_command.go` kept both handler sets and
  both the #247 file-task helpers and #249 receipt/staging helpers; shared
  constants were deduplicated. #249 behavior was unchanged by the merge, and
  combined offline tests/lint passed.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md`,
  `docs/contracts/offline-write-v1.examples.json`.

## Initial Standards review (`2ccb1318`)

Hard findings:

1. The HTTP handler itself orchestrated blob staging/cleanup and command
   execution via repository calls, violating the handler/service boundary in
   `backend-app-api-handlers.instructions.md`.
2. `DiscardOfflineUpload` trusted an exported caller-supplied staging key
   instead of a collection-scoped upload descriptor.
3. The 413 `invalid_request` upload-size outcome was not documented in
   `docs/offline-pwa-v1.md` (judgement call).

Judgement smells: duplicated 413 mapping in the handler, duplicated image
extension inference, duplicated upload cap calculation, attachment helpers
living in the staging file, middle-man helper wrappers in online handlers,
and a shared mutable upload descriptor.

## Resolution

- `34ea4aab`:
  - Added `GroupService.OfflineAttachmentUpload` owning pre-body gate checks,
    staging, post-staging recheck, receipt-first lookup, transaction commit,
    cleanup and accepted thumbnail notification; handler keeps only multipart
    parsing and response rendering.
  - Unexported staging descriptor fields; `DiscardOfflineUpload` takes the
    collection ID and verifies descriptor ownership and key prefix.
  - Extracted `offlineAttachmentTooLargeError` and shared
    `v1.OfflineAttachmentMaxBodyBytes`; documented HTTP `413` with code
    `invalid_request` for oversized uploads.
  - Moved attachment sanitization/type inference/external-link helpers to
    `repo_attachment_helpers.go`; reused them in online handlers and removed
    middle-man wrappers.
- `77269d8c`: added receipt-first lookup, per-attempt random staging IDs,
  promote-time hash verification, and concurrent replay test.
- `859af63e`: removed file-first OS temporary buffering; the handler requires
  the documented `command` part before the `file` part and rejects other order
  with `400 invalid_request` before accepting file bytes. Documented the rule
  in `docs/offline-pwa-v1.md`.

## Re-review results

- Re-review at `34ea4aab`: no remaining hard violations; minor smells only.
- Review at `859af63e`: **No hard Standards violations remain.** Only minor
  non-blocking judgement observations persist (`LookupOfflineCommandReceipt`
  shares the gate sequence with `executeOfflineCommandOnce`, and
  `storedMimeType` remains mutated on the internal staging descriptor).

Known unrelated baseline failure on `main`: `TestActivationListenerReturnsUnixSocket`
fails in this macOS environment and was not caused by this change.
