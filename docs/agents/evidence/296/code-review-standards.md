# Code review — Standards axis (#296)

## Scope

- Fixed comparison base: `94ad0573` (merge commit of PR #306, `origin/main`).
- Reviewed commits: `af08749b` (implementation), `a112f2af` (review
  fixes), `1f9e7735` (final review fixes), `fad02741` (lint fixes).
- Diff command: `git diff 94ad0573...HEAD`.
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

## Initial review at `af08749b`

**Verdict: no blocking Standards issue within the issue #296 scope.**

Documented-standard notes:

- **ADR 0025 decision 4 (implicit descendant moves)** was not implemented,
  but issue #296 explicitly defers implicit moves of descendants to #298; the
  changed paths record the directly affected entity only. Not a finding for
  this task.
- **ADR 0025 decision 2 in tests:** the first API test draft used a helper that
  deleted history rows directly to isolate synthetic events. Test-only, low
  severity, but removed in the follow-up.

Judgement-call smells:

1. **Duplicated Code — creation history calls:** repeated
   `HistoryActorFromContext` + `entityCreationHistoryKind` setup at three
   repository creation points.
2. **Duplicated Code — transaction boilerplate:** the manual
   `r.db.Tx`/`committed` rollback guard repeats across `Create`,
   `UpdateByGroup`, `CreateContainer`, `UpdateContainer`.
3. **Duplicated Code — `sourceEntity` payload:** repeated payload map in
   online and offline duplicate paths.
4. **Duplicated Code / Feature Envy — actor construction:**
   `offlineHistoryContext` repeated the name→email→ID fallback from
   `services.userHistoryActor` and swallowed the user lookup error.
5. **Partial suppression contract:** `WithEntityHistorySuppressed` was only
   checked by patch plans and `UpdateByGroup`, not by every recorder.
6. **Duplicated Code — snapshot/record shape:** before/after snapshot loading
   plus recording was repeated across update paths.
7. **Test seam bypass:** raw Ent fixture creation and filtering of `created`
   events in patch-history tests hid creation events.

## Resolution and re-review at `a112f2af`

- Added explicit suppression checks to every history recorder
  (`recordEntityHistoryChange`, creation recorders) so the suppression contract
  holds for all paths.
- Added `NewUserHistoryActor` in the repository and reused it from services
  and offline command handling; offline lookup errors are no longer swallowed.
- Added `historySourceEntityPayload` and `recordEntityHistoryChange` to remove
  duplicated creation/snapshot/record shapes.
- Removed `deleteHistoryForEntity`; API history tests now assert creation
  events directly instead of deleting rows.
- Patch-history tests now assert the creation event instead of filtering
  `HistoryKindCreated` out.
- Rollback tests use a SQLite trigger blocking history inserts to prove
  mutations and events roll back together; deletion tests use the same trigger
  to prove deletion never attempts a history insert.

Standards re-review at `a112f2af` found one hard documented conflict and two
smells:

- **Hard ADR 0025 conflict:** suppressing creation history for registration-
  seeded default locations conflicted with ADR 0025 decisions 2 and 5 and the
  glossary's "including its creation" rule.
- **Mysterious Name:** `recordEntityPatchHistory` and
  `recordEntityHistoryChange` were nearly identical names serving the same
  paths.
- **Primitive Obsession:** empty `HistoryKind` and nil `extraPayload` acted as
  sentinels in `recordEntityCreationHistory`.

## Final delta and re-review at `1f9e7735`

- Reverted the default-location suppression in
  `backend/internal/core/services/service_user.go`; registration-seeded
  locations again record `created` events with the system actor/source per
  ADR 0025 and the glossary.
- Collapsed recorders into `recordEntityHistoryChange` (single before/after
  recorder) and explicit `recordEntityCreatedHistory` /
  `recordEntityDuplicatedHistory` over `appendCreationHistory`; removed the
  empty-kind and `extraPayload` sentinels and updated every caller.

## Lint delta and re-review at `fad02741`

- CI golangci-lint flagged `gocyclo` on `UpdateByGroup` and `goconst` on
  repeated test strings. Extracted the custom-field sync block into
  `syncEntityFieldsFromUpdate` with the same transaction, spans, error
  propagation, and ordering, and introduced shared test constants for the
  repeated strings.
- Standards delta review: **Pass — behavior-preserving, no new hard standard
  violation or regression.**

Final Standards verdict: **Pass — hard ADR conflict and both smells resolved;
no new hard standard violation or regression found.** Accepted judgement calls:
manual transaction guard duplication in four repository methods and the
`(ctx, tx, gid)` parameter data clump.

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass at `fad02741`.
- Focused history/CSV/offline tests in `internal/data/repo`,
  `internal/core/services`, `app/api` — pass.
- `cd backend && golangci-lint run --timeout=6m` (v2.16.0) — 0 issues.
- `cd backend && go vet ./internal/data/repo ./internal/core/services ./app/api/...`
  — pass.
- `git diff --check` — pass.
- Skipped: PostgreSQL suite (`TEST_POSTGRES_URL` not configured; no schema or
  dialect-specific SQL change); frontend checks (no frontend changes).
