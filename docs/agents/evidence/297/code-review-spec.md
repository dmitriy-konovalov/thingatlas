# Code review — Spec axis (#297)

## Scope

- Fixed comparison base: `94ad0573` (merge commit of PR #306, `origin/main`).
- Reviewed commits: `cdfd9d5a` (implementation), `62fec908` (review fixes).
- Diff command: `git diff 94ad0573...HEAD`.
- Spec sources: GitHub issue #297, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`.

## Initial review at `cdfd9d5a`

Core behavior was present: attachment and maintenance online/offline events,
thumbnail exclusion, tag/type/template non-events, revision grouping, rollback
tests, and collection isolation for existing reads.

Findings:

1. **HTTP attachment DELETE recorded the wrong actor/source.**
   `handleEntityAttachmentsHandler` passed the pre-`services.NewContext`
   `spanCtx` to `AttachmentDelete`, so history fell back to the system actor
   instead of the authenticated user and `web`/`api`/`mcp` source.
2. **Description-only maintenance updates created an empty delta event.**
   `maintenanceHistorySnapshotsEqual` compared `Description` while the payload
   omits it, producing `updated` with identical `old` and `new`, contrary to
   the contract field list and no-op rule.
3. **Tests were slightly partial:** no offline attachment type-change case, no
   offline-command rollback case, and no handler-level actor/source assertion
   for HTTP delete.

No material scope creep was found. `UpdateWithTitle`, title-aware `Update`,
`Rename` history and entity/group validation in `CreateExternalLink` support
the requested single-revision update/rename behavior.

## Resolution and re-review at `62fec908`

- **Resolved:** the HTTP handler now passes the actor-bearing
  `services.NewContext` context to `AttachmentDelete`; added
  `TestEntityHistoryHTTPAttachmentDeleteAndMaintenanceActor` verifying user
  `web` actor/source for attachment DELETE and maintenance PUT/DELETE.
- **Resolved:** `Description` is excluded from maintenance history snapshot
  equality; online and offline description-only updates write no event, with
  tests, while the payload remains `{name, completedDate, scheduledDate, cost}`.
- **Resolved:** added offline attachment type-change coverage and
  `TestOfflineCommandHistoryRollsBack` verifying history failure rolls back
  maintenance/attachment rows, history and receipt.
- **Resolved:** added `TestRelatedRecordHistoryCollectionIsolation` for denied
  cross-collection attachment/maintenance writes and foreign history reads.

Acceptance rechecked: attachment add/delete/rename/type/primary changes
including external links; offline attachment create file/link, update
(title/type/primary) and delete with `source = offline`; maintenance
create/update/delete online and offline with snapshot payloads; tag rename and
delete, entity type and template operations write no item history and old tag
names remain snapshots; thumbnail creation writes no event; unchanged
operations write nothing; events share one revision per action; rolled-back
transactions leave no event.

Final Spec verdict: **PASS — issue #297 acceptance criteria are met; no
remaining Spec findings.**

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass.
- `cd backend && TMPDIR=/private/tmp go test -race ./internal/data/repo ./internal/core/services ./app/api -run 'TestAttachmentHistoryLifecycle|TestMaintenanceHistoryLifecycle|TestOfflineAttachmentHistory|TestOfflineMaintenanceHistory|TestOfflineCommandHistoryRollsBack|TestRelatedRecordHistoryIgnoresTagTypeAndTemplateChanges|TestRelatedHistoryRollsBackWithTransaction|TestRelatedRecordHistoryCollectionIsolation|TestEntityService_AttachmentUpdateHistorySingleRevision|TestEntityHistoryHTTPAttachmentDeleteAndMaintenanceActor' -count=1` — pass.
- `cd backend && ~/go/bin/golangci-lint run ./internal/data/repo ./internal/core/services ./app/api/...` — 0 issues.
- `git diff --check` — pass.
- Skipped: `task generate` (no schema or API-contract change); PostgreSQL tests
  (`TEST_POSTGRES_URL` not configured; no schema migration or
  dialect-specific SQL change); frontend checks (no frontend changes).
