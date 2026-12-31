# Code review — Spec axis (#302)

## Scope

- Fixed comparison base: `2032b35036c4886f45984c961749c1a271e74237`
  (merge commit of PR #309, `origin/main`).
- Reviewed commits: `105b27a1` (base integration reconciliation),
  `adc441b0` (collection history export/import), `b06bdcec` (repository
  writer alignment).
- Diff command: `git diff 2032b35036c4886f45984c961749c1a271e74237...HEAD`.
- Spec sources: GitHub issue #302, map issue #291,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`, `GLOSSARY.md`.

## Initial review at `adc441b0`

**Verdict: Pass — no missing, partial, or wrong requirements.**

- `entity_history_events` is in `exportTables` immediately after `entities`
  with `scope: "group_id = ?"`, `pkCol: "id"`, `groupCols: ["group_id"]`, and
  `fkCols: {"entity_id": "entities"}`.
- `actor_user_id` and `app_key_id` remain unremapped author snapshots;
  `actor_name`, payload, time, revision and source are preserved through
  round-trip assertions.
- Old archives without `entity_history_events.json` import via the existing
  missing-table tolerance; each entity without restored history receives
  exactly one `imported` event (`source = import`, importing user, shared
  revision/time) inside the import transaction before commit. Entities with
  restored history receive no synthetic event.
- Synthetic placement snapshots (`location`, `parent`) match repository
  effective-location semantics and the contract's `createdPayload`; destination
  IDs/names are used.
- `ExportSchemaVersion` remains `1` with a test asserting the manifest version;
  archive format documentation was updated in `import.mdx`.
- Tests cover regenerated and preserved IDs, old archive, mixed archive,
  repeated import after wipe, tampered entity FK rejection, transaction
  rollback, SQLite and PostgreSQL, with Postgres tests wired into
  `.github/workflows/partial-backend.yaml`.

Scope note: `105b27a1` is outside issue #302 but is a necessary base
integration fix: at `2032b350` the base did not compile
(`newEntityPatchHistoryMeta` was removed by #296) and related-history tests
still expected pre-#296 event counts without entity creation events. It
renames the call to `newEntityHistoryMeta` (same semantics) and updates stale
expectations; no unrelated behavior change.

Minor observation: the repeated-import test wipes the destination between
imports because the import precondition requires an empty collection; this is
consistent with the product rule.

## Re-review at `b06bdcec`

The Standards-requested refactor moved synthetic history insertion and
placement reads into the repository (`RecordImportedEntityHistory`, shared
`appendHistoryEvents` path). Behavior is unchanged: one `imported` event per
entity without restored history, source `import`, importing-user actor, shared
revision/time, placement payload, same transaction, and restored-history
entities skipped.

**Spec re-review verdict: Pass — all issue #302 acceptance criteria remain
satisfied; no scope creep.**

Minor non-blocking notes: the repository raw SQL uses `$1`/`$2` placeholders
(accepted by both SQLite and PostgreSQL, matching repository convention), and
the shared writer performs a per-entity existence check; correctness is
unaffected.

## Merge with updated main (`4196e0b9`) and re-review at `8c52d652`

PR #311 (issue #298) merged `main` at `4196e0b9` with implicit descendant
moves, the `idx_entities_children` index migration, ADR/glossary updates and
the same base integration fix (`33a8c4bb`). The branch merged `origin/main` in
`8c52d652`:

- #302 export/import behavior is preserved: `entity_history_events` table
  spec, round-trip restore, in-transaction `RecordImportedEntityHistory` with
  synthetic imported events only for entities without restored history, old
  archive support, schema version 1 and docs.
- The shared history writer now also returns generated IDs for #298's implicit
  moves; `sqlHistoryEventWriter` returns its inserted ID and
  `RecordImportedEntityHistory` ignores it, so no #302 behavior changed.
- The PostgreSQL CI regex contains both #298 and #302 test names; all #298
  code/migrations/tests from main are retained.

**Spec merge re-review verdict: Pass — all issue #302 acceptance criteria
remain satisfied; no #302 behavior lost and no new scope creep.**

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass at `b06bdcec` and again at merge commit `8c52d652` (SQLite).
- `cd backend && TEST_POSTGRES_URL=... go test -p 1 -count=1 ./app/api
  ./internal/core/services ./internal/data/revocations ./internal/data/repo
  ./internal/data/migrations -run '<CI PostgreSQL test selection including
  TestPostgresCollectionImportRestoresEntityHistory,
  TestPostgresCollectionImportHistorySynthesis and
  TestPostgresEntityRepository_ImplicitMoves>'`
  — pass at `b06bdcec` and `8c52d652` on PostgreSQL 17.
- `cd backend && golangci-lint run --timeout=6m` — 0 issues at `b06bdcec` and
  `8c52d652`.
- `cd backend && go vet ./internal/core/services ./internal/data/repo
  ./app/api/...` — pass at `b06bdcec` and `8c52d652`.
- `git diff --check` — pass.
- Skipped: frontend checks (no frontend changes).
