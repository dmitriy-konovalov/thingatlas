# Code review — Spec axis (#294)

## Scope

- Fixed comparison base: `611b903d` (merge commit of PR #304, `origin/main`).
- Reviewed commits: `47ab9f1d` (initial implementation), `ccbb9ccb` (review
  fixes), `e25aca6f` (hosted MCP matrix/docs), `e4d8075d` (documentation
  reconciliation). Final code state is `ccbb9ccb`; later commits are docs-only.
- Diff command: `git diff 611b903d...HEAD`.
- Spec sources: GitHub issue #294, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, and `GLOSSARY.md`.

## Initial review at `47ab9f1d`

**Verdict: no Spec findings.**

- Repository: `AppendHistoryEvents` writes in the passed `*ent.Tx`;
  `ListEntityHistory` supports `all|movement|change`, sorts
  `occurred_at DESC, id DESC`, uses `(occurred_at, id)` keyset pagination and
  default 50 / max 200 limits.
- Route and App-key policy: `GET /api/v1/entities/{id}/history` is next to
  `/entities/{id}/path` with `userMW`; `GET entities/*/history` is in
  `appKeyRouteTable` as `appKeyReadRoute` and remains available to the
  internal MCP policy.
- Query/response semantics: `kind` default `all` and invalid → 422; `limit`
  default 50 / max 200; `cursor` is opaque base64url of `occurredAt|id` and
  invalid → 422; missing or foreign entity → 404; response is
  `{items, nextCursor}`, newest first, RFC3339 UTC `occurredAt`, actor
  snapshot and payload.
- Contract: `docs/contracts/entity-history-v1.schema.json` and
  `docs/contracts/entity-history-v1.examples.json` cover moved, updated
  (all standard keys, custom fields with labels, tags, attachments,
  maintenance, typed/null old/new) and created/imported/duplicated payloads.
- Swagger annotations and generated outputs are present and consistent.
- Tests cover repository/API on SQLite and PostgreSQL, collection isolation,
  read-only App key access, invalid `kind`/`cursor`, equal-timestamp
  pagination, and snapshots after deletion.
- Scope: only the shared PostgreSQL auth test helper was renamed for reuse
  (fixture identity string changes were reverted after Standards review); no
  functional scope creep.

## Re-review at `e25aca6f` / `e4d8075d`

**Verdict: no Spec findings; prior verdict stands.**

- The delta preserves all required behavior: `AppendHistoryEvents` additionally
  rejects entities outside the event's collection inside the transaction;
  the handler moved to `adapters.QueryID` without changing 422/404 semantics;
  typed response enums keep the same JSON values; Swagger/TypeScript were
  regenerated.
- `node docs/contracts/verify-hosted-mcp-v1.mjs` passes with 59 routes pinned
  to `ccbb9ccb`. Updating the hosted MCP matrix/verifier/docs is required
  contract documentation for the route already required by #294; no SaaS MCP
  tool behavior is implemented here, consistent with #360 remaining separate.
- The docs-only delta `e25aca6f...e4d8075d` fixed the ADR 0021 count wording and
  added the ADR 0025 amendment and contract links; no code, contract, matrix or
  test changes, so acceptance behavior is unchanged.

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass (short `TMPDIR` avoids the pre-existing macOS Unix-socket path-length
  failure in `TestActivationListenerReturnsUnixSocket`).
- `cd backend && TEST_POSTGRES_URL=... go test ./internal/data/repo
  ./internal/data/migrations ./app/api -run 'TestPostgresEntityHistoryRepository|TestEntityHistory|TestSQLiteEntityHistoryMigration|TestPostgresEntityHistoryMigration' -count=1`
  — pass on SQLite and PostgreSQL.
- `node docs/contracts/verify-hosted-mcp-v1.mjs` — pass (59 routes match
  `ccbb9ccb`).
- `cd frontend && pnpm run typecheck` — exit 0.
- JSON Schema validation of contract examples with Python `jsonschema` — pass.
