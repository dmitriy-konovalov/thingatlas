# Code review — Standards axis (#294)

## Scope

- Fixed comparison base: `611b903d` (merge commit of PR #304, `origin/main`).
- Reviewed commits: `47ab9f1d` (initial implementation), `ccbb9ccb` (review
  fixes), `e25aca6f` (hosted MCP matrix/docs), `e4d8075d` (documentation
  reconciliation). Final code state is `ccbb9ccb`; later commits are docs-only.
- Diff command: `git diff 611b903d...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/adr/0020-hosted-app-keys.md`,
  `docs/adr/0021-hosted-mcp-app-key-channel.md`, and
  `docs/src/content/docs/en/contribute/development/backend/database.mdx`.
- Reviewed files: `backend/internal/data/repo/repo_entity_history.go`,
  `backend/internal/data/repo/repo_entity_history_test.go`,
  `backend/app/api/handlers/v1/v1_ctrl_entity_history.go`,
  `backend/app/api/entity_history_test.go`, `backend/app/api/routes.go`,
  `backend/app/api/middleware_app_keys.go`,
  `backend/app/api/middleware_app_keys_test.go`, generated Swagger/OpenAPI and
  TypeScript contracts, `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`, hosted MCP matrix/docs,
  `.github/workflows/partial-backend.yaml`, and the shared PostgreSQL auth
  test helper rename.

## Initial review at `47ab9f1d`

Hard findings:

1. Hosted MCP matrix was not updated after adding `GET entities/*/history`
   (ADR 0021 §8 requires pinning the changed allowlist sources and route
   matrix in the same change).
2. The handler hand-parsed query parameters instead of using an HTTP adapter
   (`backend-app-api-handlers.instructions.md`).
3. `AppendHistoryEvents` did not verify that each event's entity belongs to
   the event's collection (`backend-internal-data.instructions.md`).
4. The shared PostgreSQL test helper rename included unrelated fixture
   identity string rewrites (`CONTRIBUTING.md` focused-change rule).

Judgement-call smells: duplicated kind/limit validation and diverging
messages; repeated filter switch; primitive string fields for response enums;
repeated revision metadata in `EntityHistoryEventCreate`; contract schema not
referenced from docs.

## Resolution and re-review at `e25aca6f` / `e4d8075d`

- **Hard finding 1 resolved:** the hosted MCP matrix/docs/verifier now contain
  59 pairs with `get_entity_history` for `GET /api/v1/entities/{id}/history`,
  pinned to `ccbb9ccb` with current source hashes; ADR 0021 has an amendment
  and updated counts; ADR 0025 records the route allowlist/matrix amendment
  while leaving the SaaS MCP tool in `thingatlas-saas` #360. The route remains
  `appKeyReadRoute` (not `mcpExcluded`) as required by #294.
- **Hard finding 2 resolved:** handler uses `adapters.QueryID` with a
  `schema`-tagged query struct; validation errors still map to 422 field
  errors, and the limit message has one helper.
- **Hard finding 3 resolved:** `AppendHistoryEvents` checks entity/group
  ownership inside the passed transaction (cached per group/entity pair);
  tests cover rejection of a cross-collection append and a stray-row read
  isolation check.
- **Hard finding 4 resolved:** fixture identity strings were reverted; only
  the helper rename needed for PostgreSQL test reuse remains.
- Typed response enums (`HistoryKind`, `HistorySource`, `HistoryActorKind`)
  were added and Swagger/TypeScript regenerated; the filter predicate switch
  was consolidated into one helper.
- **Accepted low non-blocking notes:** the handler rejects explicit `limit=0`
  while the repository treats zero as the default limit for direct callers, so
  range validation is intentionally checked at both seams; `Payload` stays
  `map[string]any` because its contract is the JSON Schema/examples now linked
  from ADR 0025 (no schema verifier is configured in the repo).

Final Standards verdict: **all hard violations resolved; no blocking
findings.** Remaining low notes are accepted judgement calls.

## Verification

- `task --force generate` — regenerated Ent check, Swagger/OpenAPI, public API
  copies and TypeScript contracts; no hand edits.
- `node docs/contracts/verify-hosted-mcp-v1.mjs` — `59 routes match
  ccbb9ccbed6277130840bf78153abe274d10b7a4`.
- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass (short `TMPDIR` avoids the pre-existing macOS Unix-socket path-length
  failure in `TestActivationListenerReturnsUnixSocket`).
- `cd backend && TEST_POSTGRES_URL=... go test ./internal/data/repo
  ./internal/data/migrations ./app/api -run 'TestPostgresEntityHistoryRepository|TestEntityHistory|TestSQLiteEntityHistoryMigration|TestPostgresEntityHistoryMigration' -count=1`
  — pass on SQLite and PostgreSQL.
- `cd backend && golangci-lint run ./...` — 0 issues.
- `cd backend && go vet ./internal/data/repo ./app/api/...` — pass.
- `cd frontend && pnpm run typecheck` — exit 0 (only pre-existing Nuxt
  component/plugin warnings).
- `./.github/scripts/verify-license-notices.sh` — pass.
- JSON Schema validation of the contract examples with Python `jsonschema`
  (Draft 2020-12) — pass, including a negative custom-field-without-label
  check.
- `git diff --check` — pass.
