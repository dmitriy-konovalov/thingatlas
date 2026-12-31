# Code review — Spec axis (#293)

## Scope

- Fixed comparison base: `f553e258` (`main` merge commit of PR #303).
- Reviewed code commit: `0a597c58` (initial review at `bb75ed37`; final
  re-review at `0a597c58` after adding one rationale comment).
- Diff command: `git diff f553e258...0a597c58`.
- Spec sources: GitHub issue #293, map issue #291, and
  `docs/adr/0025-entity-history-journal.md`.
- Reviewed files: `backend/internal/data/ent/schema/entity_history_event.go`,
  `backend/internal/data/ent/schema/group.go`, generated Ent and Swagger/type
  output from `task generate`, SQLite/PostgreSQL migrations
  `20261229000000_entity_history.sql` / `20261229000001_entity_history.sql`,
  and `backend/internal/data/migrations/entity_history_migration_test.go`.

## Initial Spec review (`bb75ed37`)

**Verdict: no findings.**

- **Missing or partial requirements:** none.
  - `entity_history_events` has all specified columns with correct
    types/nullability and no `updated_at`; all Ent fields are `Immutable()`.
  - Both cascades exist in SQL and Ent: `group_id` and `entity_id` are
    `ON DELETE CASCADE`; actor snapshots (`actor_user_id`, `app_key_id`) have
    no foreign keys and are nullable.
  - Enums (`kind`, `source`, `actor_kind`) match the listed values and have DB
    check constraints; `payload` is `jsonb` in PostgreSQL and `json` in
    SQLite (existing project convention for JSON text); `occurred_at` is
    `timestamptz` in PostgreSQL and `datetime` in SQLite with the project's
    `_time_format=sqlite`.
  - Both required indexes match column order exactly:
    `(group_id, entity_id, occurred_at, id)` and
    `(group_id, occurred_at, id)`.
  - Ent schema, generated code, Swagger/OpenAPI and frontend types are present
    and consistent; no hand-edited generated files detected.
- **Scope creep:** none. Non-schema changes are generated outputs of
  `task generate` (`ent/`, `static/docs/`, `docs/public/api/`,
  `frontend/lib/api/types/data-contracts.ts`), explicitly required by the
  issue.
- **Incorrect implementation:** none found.
- **Migration version note (accepted):** the issue names
  `20261228000000_entity_history.sql`, but `20261228000000` and
  `20261228000001` are already occupied by `label_settings`, and the repo
  database guide requires globally unique migration versions across both
  engine directories. Using `20261229000000` (sqlite3) and `20261229000001`
  (postgres) preserves the paired `000000`/`000001` convention and
  uniqueness. Tests set `beforeEntityHistory` to
  `20261228000000`/`20261228000001`, so `label_settings` is applied before the
  new migration. This is a valid resolution, not a spec deviation.

## Re-review at `0a597c58`

The Spec reviewer confirmed `bb75ed37..0a597c58` contains only a rationale
comment in `entity_history_event.go` with no behavior, schema, migration or
generated-code changes. Spec verdict unchanged: no findings, no scope creep,
migration versions accepted.

**Final result at `0a597c58`: no Spec findings.**

## Verification

- SQLite migration test: applies `20261229000000_entity_history.sql` after
  `label_settings`, verifies columns, types, nullability, indexes, cascading
  foreign keys, nullable actor snapshots, enum check, entity/collection
  cascades and rollback.
- PostgreSQL migration test: applies `20261229000001_entity_history.sql` after
  `label_settings`, verifies columns, types, nullability, indexes, cascading
  foreign keys, nullable actor snapshots, enum check, entity/collection
  cascades and rollback.
- Both tests pass; `go test ./internal/data/... -count=1` passes.
