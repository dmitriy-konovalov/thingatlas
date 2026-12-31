# Code review — Spec axis (#298)

## Scope

- Fixed comparison base: `2032b350` (merge commit of PR #309, `origin/main`).
- Reviewed commits: `33a8c4bb` (merge regression repair), `540f6db2` (implicit descendant moves).
- Diff command: `git diff 2032b350...HEAD`.
- Spec sources: GitHub issue #298, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`.

## Initial review at `540f6db2`

**Acceptance criteria verdict: mostly met; one over-recording defect.**
Moving a cabinet with shelves/items records implicit moves for descendants,
and renaming a location creates none.

### (a) Missing or partial requirements

No material implementation gap found. The specified triggers are hooked in
`UpdateByGroup`, `UpdateContainer`, patch/batch plans, and offline move;
capture and writes run in the same transaction under `lockEntityGraph`, within
`group_id`, via a recursive parent CTE with depth/cycle bounds. Direct entity
is excluded and `causeEventId` is omitted when the action wrote no event.

### (b) Scope creep

- Commit `33a8c4bb` is unrelated merge-regression repair:
  `newEntityPatchHistoryMeta` → `newEntityHistoryMeta`, attachment/maintenance
  test count changes, and test-constant renames in
  `repo_entity_location_test.go` / `repo_entity_patch_history_test.go` /
  `repo_entity_history_other_paths_test.go`. Needed for the base merge, but
  outside #298.
- `lockEntityGraph` is now taken unconditionally on every
  `UpdateByGroup`/`UpdateContainer`, including scalar-only edits; the spec asks
  for it for graph-changing actions: "В той же транзакции под существующей
  блокировкой графа (`lockEntityGraph`)".

### (c) Implemented but wrong

- `implicitPlacementChanged` compares `EffectiveLocationPath` in addition to
  the specified pair: "до изменения снять `(effectiveLocationID, parentPath)`
  каждого потомка, после изменения сравнить" and "Не писать события для
  потомков, у которых пара не изменилась". Concrete case: a descendant has an
  explicit location override to a location under an ancestor whose type changes
  location → item. Its `effectiveLocationID` (the override location) and
  `parentPath` IDs are unchanged, but the override location's location-ancestor
  path changes, producing a spurious implicit `moved` event. Compare only the
  specified `(effectiveLocationID, parentPath)`.

### Verification coverage

Covered: location/item tree (patch, MCP batch, `UpdateContainer`),
child-override sync (`UpdateByGroup`, offline), type change both directions,
SQLite/Patch rollback, untouched/overridden descendants, rename, replay
idempotency, medium-collection timing (260 entities, 5 s), and migration index
creation/rollback for SQLite and PostgreSQL.

Gaps: rollback is tested only for Patch on SQLite; no implicit tests for
`UpdateByGroup` parent/type change or offline type change; performance test is
wall-clock-only with 20 nested items; no PostgreSQL runtime implicit-move test.

## Resolution and re-review at `ca9ea79d`

- Removed `EffectiveLocationPath`; implicit placement now compares exactly
  `(effectiveLocationID, parentPath)`. Updated type-change tests and added a
  nested-location override case proving no spurious event for unchanged pairs.
- Amended ADR 0025 and `GLOSSARY.md` to define effective placement as
  effective storage location plus ancestor container path.
- Added collection-isolation test, `UpdateByGroup` type-change rollback,
  offline type-change implicit moves, PostgreSQL runtime test, and expanded
  medium fixture to 30 nested / 320 unrelated entities.
- Added comments explaining that `UpdateByGroup`/`UpdateContainer` are
  full-replacement writes that always rewrite placement, so the graph lock is
  required even for scalar payloads.

**Re-review verdict: Pass.** Prior finding resolved; remaining gaps were
verification-only. Noted the PostgreSQL test was not in the CI allowlist, no
successful `UpdateByGroup` parent-move test, and rollback coverage was limited
to SQLite Patch/`UpdateByGroup` type change.

## Final confirmation at `5d33486d`

- Registered `TestPostgresEntityRepository_ImplicitMoves` in the partial
  backend PostgreSQL CI allowlist.
- Added `TestEntityRepository_UpdateByGroupParentMoveImplicitMoves` for a
  successful `UpdateByGroup` parent move with descendants.
- ADR 0025 decision 4 wording now consistently includes ancestor container
  path.
- Final verdict: **Accepted — no blocking Spec findings remain; issue #298
  acceptance criteria and Spec requirements are met.** Residual non-blocking
  notes: rollback is exercised on SQLite for Patch and `UpdateByGroup`; the
  medium-collection check is wall-clock based.

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — pass.
- `cd backend && ~/go/bin/golangci-lint run --timeout=6m` — 0 issues.
- `cd backend && go test ./internal/data/migrations -run TestSQLiteEntityHistoryMigration -count=1` — pass.
- `PATH="$HOME/go/bin:$PATH" task generate` — run; generated Ent schema index
  only.
- `git diff --check` — pass.
- Skipped locally: PostgreSQL suite (`TEST_POSTGRES_URL` not set); the new
  PostgreSQL runtime test is registered in the CI allowlist. Frontend checks
  not run (no frontend changes).
