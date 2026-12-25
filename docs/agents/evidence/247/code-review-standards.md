# Code review — Standards axis (#247)

## Scope

- Fixed comparison base: `fa908dc9` (current `main` at start).
- Reviewed commits: `f76f1110`, `23cfe518`.
- Diff command: `git diff fa908dc9...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md`, plus the
  Fowler smell baseline.

## Initial Standards review (`f76f1110`)

Hard documented-standard finding:

1. `planOfflineEntityDeleteFiles` queried shared attachment rows by path
   variants without a collection predicate; `attachment.IDIn` deletion also
   relied on IDs derived from a scoped read.

Judgement-call baseline smells:

1. Duplicated conflict literal builders in delete and duplicate.
2. Duplicated dedupe helpers in move (`offlineMoveSelection`/`uniqueUUIDs`).
3. Savepoint and blob bucket open/close boilerplate.
4. Command identity `(gid, principalID, commandID)` data clump.
5. Redundant `RemovedAttachmentIDs`/`DeleteRowIDs` delete-plan fields.
6. Repeated placement parse/compare shape.
7. `compactStrings` name did not state sorted-input contract.
8. Duplicated test constants/helper.

## Resolution (`23cfe518`)

- Delete attachment planning now reads the collection's attachment rows through
  scoped entity predicates and deletes direct rows with an entity/group
  predicate and thumbnail rows through a parent-attachment → entity → group
  collection subquery.
- Shared conflict builders (`offlineRecordMissingConflict`,
  `offlineVersionMismatchConflict`) are reused by move/delete/duplicate.
- Move selection dedupe delegates to `uniqueUUIDs`; delete plan has one row
  slice; `compactStrings` renamed to `dedupeSortedStrings`.
- Internal file tasks no longer use an Ent schema or Group edge; the table is
  an internal raw table in SQLite/PostgreSQL migrations and
  `installOfflineStateSchema`, queried through driver-safe helpers in
  `ent/external.go`, removing public Swagger exposure.
- Collection sweep and startup reconciliation were added for durable file
  tasks.

## Re-review result at `23cfe518`

**No new hard documented-standard violation.** Prior hard finding and the
smaller judgement findings are resolved. Residual judgement notes: the task-ID
classification query still uses `IDIn` on IDs from the scoped plan under the
collection lock; savepoint/bucket boilerplate, command-identity passing,
placement parsing blocks, `offlineQueryInt`/exists duplication, shared helper
placement, and repeated `"entity.duplicate"` literal remain non-blocking style
follow-ups.

## Verification

- `golangci-lint run ./internal/data/repo/... ./internal/data/migrations/... ./app/api/... ./internal/data/ent/...` — 0 issues.
- Go tests SQLite + PostgreSQL (`TEST_POSTGRES_URL`) for affected packages and
  offline API/command/migration tests — pass.
- Known unrelated baseline failure on `main`: `TestActivationListenerReturnsUnixSocket`
  in this macOS environment.
