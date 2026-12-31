# Code review — Standards axis (#302)

## Scope

- Fixed comparison base: `2032b35036c4886f45984c961749c1a271e74237`
  (merge commit of PR #309, `origin/main`).
- Reviewed commits: `105b27a1` (base integration reconciliation),
  `adc441b0` (collection history export/import), `b06bdcec` (repository
  writer alignment after Standards review).
- Diff command: `git diff 2032b35036c4886f45984c961749c1a271e74237...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`, `.github/AGENTS.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`,
  `.github/pull_request_template.md`, `.github/workflows/partial-backend.yaml`,
  plus the Fowler smell baseline.

## Initial review at `adc441b0`

**Verdict: Findings — two hard documented-standard violations, plus baseline
judgement calls.**

1. **ADR 0025 decision 2 — history bypassed the repository writer.**
   `service_exports.go` inserted synthetic imported history rows directly with
   `insertRow(ctx, tx, s.dialect, "entity_history_events", row)`. The ADR says
   events are inserted through the repository in the same transaction, and
   every mutation path must use the shared repository history path including
   entity/group validation and actor handling.
2. **Service boundary — data access and placement logic in services.**
   `loadImportedEntityPlacements`, `importedLocationTypeIDs`,
   `entitiesWithRestoredHistory`, and `effectiveImportedLocation` put raw SQL
   reads and placement rules in `service_exports.go`, contrary to
   `.github/instructions/backend-internal-core-services.instructions.md`
   ("Keep HTTP and data access details in the handlers and repositories").

Judgement calls (baseline smells):

- **Duplicated Code / Shotgun Surgery:** `effectiveImportedLocation` and the
  local ancestor-depth constant reimplemented repository
  `resolveEntityLocation` / `nearestLocationAncestor` / `maxAncestorDepth`.
- **Feature Envy / Duplicated Code:** payload and named-ref maps rebuilt shapes
  already owned by `historyNamedRefPayload` / `historyPlacementPayload`.
- **Primitive Obsession:** placement struct carried string UUIDs and untyped
  map refs.
- **Divergent Change:** `service_exports.go` mixed archive replay with
  entity-placement and history synthesis.

Other files: no documented-standard breaches; tests cover collection
isolation and rollback; docs and CI updates match conventions. Commit
`105b27a1` is a compile/test reconciliation for broken base `2032b350` and
introduces no standards issue.

## Resolution and re-review at `b06bdcec`

- `runImport` now calls `s.repos.Entities.RecordImportedEntityHistory(ctx, tx,
  gid)` inside the import transaction before commit.
- `backend/internal/data/repo/repo_entity_history_import.go` owns the entity,
  placement, restored-history and SQL history work. Synthetic events are
  written through the shared `appendHistoryEvents` path via
  `sqlHistoryEventWriter`; Ent-backed paths use the same shared path via
  `entHistoryEventWriter`, preserving entity/group validation and event
  normalization.
- Placement payloads reuse repository `historyNamedRef`,
  `historyPlacementPayload`, and `maxAncestorDepth`; the service helper block
  was removed.

**Standards re-review verdict: Pass — both hard findings resolved; remaining
issues are judgement calls only.**

Remaining judgement calls accepted for this task:

- `entHistoryEventWriter.createHistoryEvent` and
  `sqlHistoryEventWriter.createHistoryEvent` both shape the row for their
  respective storage APIs; validation and normalization are shared.
- `effectiveImportedLocation` walks in-memory placement rows beside the Ent
  `nearestLocationAncestor` walker in the same repository package.
- `importedHistoryEntity.entityTypeID` is used while loading `isLocation` and
  retained on the struct.

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass at `b06bdcec`.
- `cd backend && TEST_POSTGRES_URL=... go test -p 1 -count=1 ./app/api
  ./internal/core/services ./internal/data/revocations ./internal/data/repo
  ./internal/data/migrations -run '<CI PostgreSQL test selection including
  TestPostgresCollectionImportRestoresEntityHistory and
  TestPostgresCollectionImportHistorySynthesis>'` — pass at `b06bdcec`.
- `cd backend && golangci-lint run --timeout=6m` — 0 issues.
- `cd backend && go vet ./internal/core/services ./internal/data/repo
  ./app/api/...` — pass.
- `git diff --check` — pass.
- Skipped: frontend checks (no frontend changes); docs site build (only
  `import.mdx` prose updated).
