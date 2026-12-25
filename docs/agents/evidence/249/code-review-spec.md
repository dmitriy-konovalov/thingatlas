# Code review — Spec axis (#249)

## Scope

- Fixed comparison base: `fa908dc9`.
- Reviewed commits: `2ccb1318`, `34ea4aab`, `77269d8c`, `859af63e`.
- Diff command: `git diff fa908dc9...HEAD`.
- Post-review branch update: merged `origin/main` `7ad81a52` (#247). The
  conflict resolution in `repo_offline_command.go` kept both handler sets and
  both the #247 file-task helpers and #249 receipt/staging helpers; shared
  constants were deduplicated. #249 behavior was unchanged by the merge, and
  combined offline tests/lint passed.
- Spec sources: GitHub issue #249, map issue #240,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md` (Offline
  writes, file upload protocol, files/attachments), `GLOSSARY.md`,
  `docs/contracts/offline-write-v1.examples.json`, ADR 0022 file rules.

## Initial Spec review (`2ccb1318`)

Findings:

1. Upload body was staged before epoch/membership and restore/file-gate checks.
2. Hosted personal-data consent was not rechecked before commit.
3. Commercial attachment allowance returned `attachmentLimitReached` instead of
   the matrix code `limit_exceeded`.
4. Access recheck was outside the command transaction.
5. Canonical blob promotion was not cleaned on failure after promotion.
6. Tests lacked hosted session revocation, consent withdrawal and restore
   file-gate closure during upload, and an uploaded external-link file-route
   refusal test.

## Resolution

- `34ea4aab`:
  - Service checks session, consent, collection access, restore write/file
    gates and replay epoch before reading the file part; rechecks after
    staging; repository rechecks collection existence, offline write state and
    membership incarnation inside the commit transaction.
  - Commercial attachment allowance now returns `limit_exceeded`; technical
    ceiling stays `attachment_storage_full`.
  - Canonical blob promotion is tracked and cleaned when no committed row
    references it; fails safely if commit actually succeeded.
  - Added tests for hosted session revocation during upload, consent
    withdrawal during upload, restore file-gate closure, external-link file
    route `file_unavailable`, staging cleanup and pre-commit access checks.
- `77269d8c`:
  - Receipt lookup moved before staging (`LookupOfflineCommandReceipt`), so
    exact replay/conflict/closed outcomes return without reading or staging the
    file; command-only replay returns recorded results; new command without a
    file is rejected after lookup.
  - Staging uses a fresh random upload ID per request; promotion re-hashes
    staged bytes against declared `sha256`; added concurrent replay test.
- `859af63e`: command part must precede file part so access/write gates run
  before any file bytes are accepted; documented ordering and 400
  `invalid_request` in `docs/offline-pwa-v1.md`; added ordering test.

## Re-review results

- Re-review at `34ea4aab`: earlier findings resolved; remaining gaps were
  receipt-before-staging, concurrent staging-key collision, pre-transaction
  hosted gates, and multipart part ordering.
- Re-review at `77269d8c`: **No remaining spec gaps found.**
- Verification at `859af63e`: **No remaining spec gaps found.** The diff
  satisfies the #249 acceptance criteria and contract, including receipt-first
  replay, per-attempt staging with promote-time hash verification,
  in-transaction membership/epoch checks, pre-transaction hosted gate rechecks,
  consistent limit outcomes, external-link metadata-only behavior, cleanup and
  access/consent/restore tests.

Known unrelated baseline failure on `main`: `TestActivationListenerReturnsUnixSocket`
fails in this macOS environment and was not caused by this change.
