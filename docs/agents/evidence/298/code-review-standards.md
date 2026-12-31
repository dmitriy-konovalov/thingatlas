# Code review — Standards axis (#298)

## Scope

- Fixed comparison base: `2032b350` (merge commit of PR #309, `origin/main`).
- Reviewed commits: `33a8c4bb` (merge regression repair), `540f6db2` (implicit descendant moves).
- Diff command: `git diff 2032b350...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`,
  `.github/pull_request_template.md`, plus the Fowler smell baseline.

## Initial review at `540f6db2`

**Verdict: two hard findings, two judgement calls, three baseline smells.**

### Hard violations

1. **ADR 0025 decision 4 / `GLOSSARY.md` “Move” — path-only descendants
   are recorded as moves.** `repo_entity_history_implicit.go:348-354` treats
   a changed `ParentPath` or `EffectiveLocationPath` as a move even when the
   effective location and direct parent IDs are unchanged. ADR 0025:21-23,
   66-75 defines a move as a change of actual storage location or parent
   container; descendants whose effective placement does not change get no
   event. The test at `repo_entity_history_implicit_test.go:123-127` asserts
   an item keeps location/parent `Shelf` but still gets `moved`. Issue #298's
   `parentPath` wording conflicts with the ADR/glossary; per `AGENTS.md` steps
   2 and 5 and `docs/agents/domain.md`, this needed an ADR/glossary amendment
   (or narrower code). `EffectiveLocationPath` also exceeds #298's
   `(effectiveLocationID, parentPath)` check.

2. **Collection-isolation denial test missing.**
   `.github/instructions/backend-internal-data.instructions.md` requires
   collection-scoped reads/writes; `AGENTS.md` step 3 requires allowed and
   denial checks across collections. New CTE/loaders are group-scoped, but all
   new tests use one collection; add a test proving a foreign collection's
   descendants/entities receive no implicit events.

### Judgement calls

- `33a8c4bb` repairs unrelated #297/#309 merge regressions (helper rename,
  creation-event counts). Justified if the base is broken, but mixes scope
  into #298 (`CONTRIBUTING.md` “Keep it focused”).
- Ent schema, generated `migrate/schema.go`, SQLite/Postgres migrations and
  contract payloads are consistent; rollback and both engines are covered.

### Baseline smells (judgement)

- **Duplicated Code:** `loadImplicitPlacementNodes` and
  `loadImplicitOverrideNodes` repeat the same group-scoped query/mapping; the
  three ancestor-walk helpers repeat the same `seen` loop.
- **Data Clumps / Feature Envy:** `node` plus
  `nodes map[uuid.UUID]implicitPlacementNode` is passed through
  `implicitPlacementForNode` and helpers; bundle the graph into a type with
  methods.
- **Shotgun Surgery:** capture → direct event → implicit record is repeated
  in `repo_entities.go` (2095-2105, 3107-3118),
  `repo_entity_card_patch.go` (868-876), and
  `repo_offline_command_entity_move.go` (496-505).

## Resolution and re-review at `ca9ea79d`

- `implicitPlacementChanged` now compares exactly the effective location ID
  and ancestor container path; `EffectiveLocationPath` was removed. ADR 0025
  was amended and decision 4 updated, and `GLOSSARY.md` Move/Implicit move now
  include the ancestor container path.
- Added `TestEntityRepository_ImplicitMovesCollectionIsolation` covering
  allowed descendants, foreign-collection entities, a cross-collection child
  excluded from the walk, and a denied cross-collection `Patch`.
- Extracted `implicitPlacementGraph` methods, shared ancestor walking and
  loader paths, and `recordEntityHistoryWithImplicitMoves`; added comments
  explaining that `UpdateByGroup`/`UpdateContainer` are full-replacement writes
  that always rewrite placement and therefore require the graph lock.
- Added PostgreSQL runtime implicit-move test, `UpdateByGroup` type-change
  rollback, offline type-change implicit moves, and expanded the medium
  collection fixture.

**Re-review verdict: Approve — standards-clear.** Both hard findings resolved;
only a minor wording nit in ADR decision 4 and the accepted scope note about
the base merge repair commit remained.

## Final confirmation at `5d33486d`

- ADR 0025 decision 4 wording now includes ancestor container path.
- Added `TestEntityRepository_UpdateByGroupParentMoveImplicitMoves` and
  registered `TestPostgresEntityRepository_ImplicitMoves` in the partial
  backend PostgreSQL CI allowlist.
- Final verdict: **No Standards finding remains. Standards-clear.**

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
