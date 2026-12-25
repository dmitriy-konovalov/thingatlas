# Code review — Standards axis (#242)

## Scope

- Initial review: `git diff 417fa6f1...HEAD` at commit `28afbc5a`
  (`feat/242-offline-write-basis`), fixed base `417fa6f1` (before PR #258/#243
  was merged into `main`).
- Re-review after fixes and rebase: `git diff d1e28943...HEAD` at commit
  `1a44ef5d` (fixed base `d1e28943`, merge of PR #258 `feat/243-offline-queue-storage`).
- Final cleanup commit `c676c060` only applies two remaining Standards judgement
  calls (shared marker writer and populated rotation operation ID).

## Review result (original)

### Documented-standard breaches

- **`backend/internal/core/services/service_offline_write.go`** — `.github/instructions/backend-internal-core-services.instructions.md` says *"Keep HTTP and data access details in the handlers and repositories"*. This service reads the marker file directly (`os.ReadFile`) and reads an environment variable (`os.Getenv("HBOX_OFFLINE_EPOCH_FILE")`) even though the path is already wired through `config.Config.OfflineEpochFile` and `WithOfflineEpochFile`. File/env access belongs in config or a repository adapter.
- **`backend/internal/core/services/service_restore.go` (`Start`)** — same instruction: *"When an operation coordinates multiple writes or external side effects, account for partial failure and retries."* It rotates the external journal epoch with a fresh `uuid.New()` before `StartWithEpoch`; if the working-DB start fails, the rotation is not compensated and a retry rotates again instead of replaying one operation ID. (Judgement on severity; the failure is fail-closed but the retry contract is absent.)
- **`service_offline_write.go` (`OfflineWriteEpoch`)** — `docs/adr/0024-offline-write-queue.md` §4 makes the hosted independent journal authoritative, but the hosted branch returns writable when `svc.revocations == nil || svc.revocations.journal == nil` (`if hosted { if ...journal != nil { ... } return state.InstanceEpoch, true, nil }`). This fails open in hosted mode if the journal was not attached (and tests rely on it). Per `docs/agents/domain.md`, a conflict with an ADR should be raised rather than silently implemented.

### Baseline smells (judgement calls)

- **Duplicated Code — epoch generation**: `"epoch_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))` appears in `repo_offline_state.go:39` and twice in `journal.go:159,193` (plus SQL variants). Extract one generator.
- **Duplicated Code — state-revision triggers**: `sqliteOfflineStateStatements` / `postgresOfflineStateStatements` in `repo_offline_state.go` repeat the same ~140 lines of DDL as the two Goose migrations. Running DDL from `repo.New` (`installOfflineStateSchema`) also duplicates the migration source of truth in production.
- **Duplicated Code / Data Clumps — snapshot version payloads**: `OfflineSnapshotTemplate` vs `offlineTemplateVersionPayload`, `OfflineSnapshotMaintenanceEntry` vs `offlineMaintenanceVersionPayload`, and `OfflineSnapshotAttachment` vs `offlineAttachmentVersion` repeat every field by hand; drift will silently break version hashing.
- **Duplicated Code — singleton upsert**: `ensureOfflineWriteState`, `SetEpoch`, `SyncEpoch`, and `rotateOfflineWriteStateTx` all repeat the same query/create/update singleton shape.
- **Speculative Generality**: `OfflineStateRepository.SetEpoch`, `SetReplayOpen`, and `Ensure` have no production caller; `rotateOfflineWriteStateTx(..., operationID *uuid.UUID)` is only called with `nil` (`repo_restore.go:144`). Remove or wire them.
- **Primitive Obsession / flag**: `OfflineWriteEpoch(auth, hosted bool)` and `OfflineSnapshot(auth, hosted bool)` pass a bare mode flag from `ctrl.config.Cloud.Enabled`; a small deployment-mode type or capability check would read better.

### No findings

Frontend changes follow `.github/instructions/frontend.instructions.md` (no new UI strings, types/contracts regenerated). Handler Swagger annotations and generated docs/contracts are in sync. Schema changes include both SQLite and PostgreSQL migrations and tests. All identifiers/comments are English.

## Resolution and re-check

- Moved marker parsing and marker-path resolution into
  `backend/internal/sys/config/conf_offline.go`; the service no longer reads
  files or environment variables directly.
- `RestoreService.Start` now rotates the journal with deterministic
  `offlineRestoreEpochOperationID(backupID)`, so a retry of the same restore
  reuses its recorded epoch instead of rotating again.
- Wired `WithOfflineJournalRequired(cfg.Cloud.Enabled)` in `main.go`;
  production hosted snapshots now omit `write` (fail closed) if the
  independent journal is not attached. Reduced in-process test harnesses remain
  able to use the synchronized working-database mirror explicitly.
- Extracted shared `revocations.NewEpoch()`, removed unused repository methods
  `Ensure`/`SetEpoch`/`SetReplayOpen` and the unused `operationID` parameter,
  and added real callers for both rotation paths. Trigger DDL remains paired
  with migrations so `Schema.Create` test databases behave like migrated ones;
  snapshot version payload structs remain explicit to document opaque coverage.
- Added hosted `POST /api/service/v1/offline/epoch/rotate` and self-host
  `offline-epoch rotate` CLI, both fail-closed on journal/marker errors.

Re-review at `d1e28943...HEAD` (`1a44ef5d`) confirmed all hard findings
resolved. Remaining judgement calls: duplicated marker serialization/format,
unused `rotation_operation_id`, and the bare `hosted bool` flag. Final cleanup
commit `c676c060` extracted `config.WriteOfflineEpochMarker` and populated
`rotation_operation_id` from the hosted idempotent rotation; the mode flag
remains a small internal service parameter.
