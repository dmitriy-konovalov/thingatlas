# Code review — Standards axis (#297)

## Scope

- Fixed comparison base: `94ad0573` (merge commit of PR #306, `origin/main`).
- Reviewed commits: `cdfd9d5a` (implementation), `62fec908` (review fixes).
- Diff command: `git diff 94ad0573...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`, plus the code-review smell
  baseline.

## Initial review at `cdfd9d5a`

Hard violations:

1. `handleOfflineAttachmentUpdate` read the updated target attachment without
   the collection predicate (`backend-internal-data.instructions.md`).
2. `applyOfflineMaintenanceUpdate` read the updated maintenance row without
   the collection predicate (same rule).
3. Maintenance history equality included `Description` while the contract
   payload omits it, so a description-only edit emitted an `updated` event with
   identical `old` and `new` (ADR 0025 decision 2).
4. New collection-scoped history paths lacked a cross-collection denial test
   (`AGENTS.md` workflow 3).

Judgement-call smells:

- `recordRelatedEntityHistory` carried an always-`nil` meta parameter using the
  patch-specific type.
- `AppendHistoryEvents` delegates to a package-level writer (Middle Man).
- Attachment and maintenance snapshot/change helper families mirror each other
  (Duplicated Code); offline primary/sibling queries duplicated shared loaders.
- `sortRelatedHistoryChanges` parsed untyped maps with ignored assertions.
- `AttachmentRepo.Update` used a boolean title flag and changed behavior for
  non-empty titles; `deleteWithin` accepted a nil transaction for group delete.

## Resolution and re-review at `62fec908`

- **Addressed:** added collection predicates to both offline reads.
- **Addressed:** removed `Description` from `maintenanceHistorySnapshot`
  equality; description-only online and offline updates write no event, with
  tests. The history payload stays `{name, completedDate, scheduledDate, cost}`.
- **Addressed:** added `TestRelatedRecordHistoryCollectionIsolation` covering
  denied attachment update/rename/delete, maintenance update/delete and foreign
  history reads, plus allowed access and no stray events.
- **Addressed:** removed the unused `meta` parameter; removed `inTx` and the
  nil-transaction path (group deletion calls `deleteWithin(..., false)` directly
  and writes no history); extracted shared primary/sibling loaders; replaced
  the title bool with an explicit pointer and documented `Update` vs
  `UpdateWithTitle`; made key extraction type-safe.
- **Accepted judgement calls:** the public `AppendHistoryEvents` method remains
  a thin compatibility wrapper around the shared writer; attachment and
  maintenance snapshot families remain separate small helpers; `changes []any`
  remains the shared history payload shape.

Final Standards verdict: **PASS — no blocking Standards issues.**

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass.
- `cd backend && TMPDIR=/private/tmp go test -race ./internal/data/repo ./internal/core/services ./app/api -run 'TestAttachmentHistoryLifecycle|TestMaintenanceHistoryLifecycle|TestOfflineAttachmentHistory|TestOfflineMaintenanceHistory|TestOfflineCommandHistoryRollsBack|TestRelatedRecordHistoryIgnoresTagTypeAndTemplateChanges|TestRelatedHistoryRollsBackWithTransaction|TestRelatedRecordHistoryCollectionIsolation|TestEntityService_AttachmentUpdateHistorySingleRevision|TestEntityHistoryHTTPAttachmentDeleteAndMaintenanceActor' -count=1` — pass.
- `cd backend && ~/go/bin/golangci-lint run ./internal/data/repo ./internal/core/services ./app/api/...` — 0 issues.
- `cd backend && go vet ./internal/data/repo ./internal/core/services ./app/api/...` — pass.
- `git diff --check` — pass.
- Skipped: `task generate` (no Ent schema or API-contract change);
  PostgreSQL tests (`TEST_POSTGRES_URL` not configured; no schema migration or
  dialect-specific SQL change); frontend checks (no frontend changes).
