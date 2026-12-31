# Code review — Standards axis (#295)

## Scope

- Fixed comparison base: `9c28e742` (merge commit of PR #305, `origin/main`).
- Reviewed commits: `e04712f4` (implementation), `b2695cc7` (review fixes).
- Diff command: `git diff 9c28e742...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`, plus the code-review smell
  baseline.
- Reviewed files: `backend/internal/data/repo/repo_entity_history_actor.go`,
  `backend/internal/data/repo/repo_entity_patch_history.go`,
  `backend/internal/data/repo/repo_entity_patch_history_test.go`,
  `backend/internal/data/repo/repo_entity_card_patch.go`,
  `backend/internal/data/repo/repo_offline_command_entity_update.go`,
  `backend/internal/core/services/contexts.go`,
  `backend/internal/core/services/contexts_test.go`,
  `backend/internal/core/services/service_entities.go`,
  `backend/internal/core/services/service_entities_history_test.go`,
  `backend/internal/core/services/service_exports.go`,
  `backend/internal/core/services/service_offline_write.go`,
  `backend/app/api/entity_history_patch_test.go`.

## Initial review at `e04712f4`

**Hard standard violations: none.** The diff follows the repository rules:
English identifiers and comments, focused change with focused tests, collection
scoping and transaction rules in the repository, service context actor
propagation, and the history contract/ADR naming. No schema or API-contract
change requires regeneration.

Judgement-call smells:

1. **Duplicated Code — tests:** `historyChange` in the API test and
   `historyChangeByKey` in the repository test have the same shape, and
   custom-field key prefix checks are repeated. Separate Go test packages keep
   the helper duplication unless a shared test package is introduced.
2. **Mysterious Name — `contexts.go`:** `withHistoryActorSource` replaces the
   whole actor and contains existing-actor fallback logic, not only a source
   change.
3. **Data Clumps — history meta:** `revisionID` and `occurredAt` travel
   together in `entityPatchHistoryMeta` but were unpacked at both call sites.
4. **Speculative Generality:** `historyFieldValue.Type` was populated but never
   read.
5. **Duplicated payload shape:** named-ref maps were built in both
   `historyNamedRefValue` and `historyTagsValue`.

Evidence note: archive-import source handling in `service_exports.go` had no
direct history test at this commit; CSV import was covered.

## Resolution and re-review at `b2695cc7`

- **Addressed:** renamed `withHistoryActorSource` to `withHistoryActor`;
  `recordEntityPatchHistory` now receives `*entityPatchHistoryMeta` with a nil
  guard; removed unused `historyFieldValue.Type`; added shared
  `historyNamedRefPayload` for named-ref and tag payloads.
- **Addressed evidence gaps:** added
  `TestDiffEntityHistoryExcludesAutomaticAssetIDAssignment` and
  `TestCollectionImportHistoryContextUsesImportSource`.
- **Accepted judgement calls:** test-helper duplication across separate `repo`
  and `main` packages and simple custom-field prefix checks remain.
- **New changes:** no hard violations introduced. Non-blocking observation:
  `normalizeHistoryActor` now defaults a user-kind actor with empty source to
  `web` instead of `system`; this matches the default channel and does not
  conflict with ADR 0025 or the contract, though that fallback is not directly
  tested.

Final Standards verdict: **Approved — no blocking Standards issues.**

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass (short `TMPDIR` avoids the pre-existing macOS Unix-socket path-length
  failure in `TestActivationListenerReturnsUnixSocket`).
- `cd backend && go test ./internal/data/repo ./internal/core/services ./app/api -run 'TestEntityRepository_PatchHistory|TestDiffEntityHistory|TestCSVImportHistory|TestCollectionImportHistory|Test_NewContextHistoryActor|TestEntityHistoryRESTPatchCapture|TestEntityHistoryMCPBatchCapture|TestEntityHistoryOfflineUpdateCaptureAndReplay' -count=1` — pass.
- `cd backend && golangci-lint run ./internal/data/repo ./internal/core/services ./app/api/...` — 0 issues.
- `cd backend && go vet ./internal/data/repo ./internal/core/services ./app/api/...` — pass.
- `git diff --check` — pass.
- Skipped: `task generate` (no Ent schema or API-contract change); PostgreSQL
  tests (`TEST_POSTGRES_URL` not configured; no schema migration or
  dialect-specific SQL change).
