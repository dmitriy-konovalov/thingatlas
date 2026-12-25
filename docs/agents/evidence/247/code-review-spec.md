# Code review — Spec axis (#247)

## Scope

- Fixed comparison base: `fa908dc9`.
- Reviewed commits: `f76f1110`, `23cfe518`.
- Diff command: `git diff fa908dc9...HEAD`.
- Spec sources: GitHub issue #247, map #240 decisions,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md` (Offline
  writes), `docs/contracts/offline-write-v1.examples.json`, issue #241.

## Initial Spec review (`f76f1110`)

1. **File-task cleanup could be dropped with no retry (partial/wrong — acceptance 2).**
   Duplicate copy failure returned `rejected` while cleanup failed against the
   same unavailable storage; cleanup tasks were only processed for that exact
   `commandId`, but the client uses a new command ID after a rejection. Delete
   cleanup similarly depended only on retrying the same command ID, with no
   startup/sweep reconciliation.
2. **`entity.move` did not apply existing sync-child rules when the flag was
   already true.** With `syncChildEntityLocations` already true and only
   `parentId` in `set`, listed children overrides were left intact while REST
   clears them.
3. **Scope creep: internal file-task schema leaked into public API artifacts.**
   Adding an Ent `OfflineFileTask` schema/Group edge exposed it and its paths
   through generated Swagger/OpenAPI and frontend API types.

## Resolution (`23cfe518`)

1. Durable task kinds now cover `verify_duplicate`, `cleanup_duplicate` and
   `cleanup_delete`. A rejected duplicate whose cleanup fails is converted to
   `cleanup_duplicate`; any later command in the collection sweeps
   `cleanup_delete`/`cleanup_duplicate` and receipt-backed tasks; repository
   `New` calls `ReconcileOfflineFileTasks` for leftover tasks from an earlier
   process. Tests cover same-command retry, different-command sweep, and
   startup reconciliation on SQLite and PostgreSQL.
2. Move now uses the effective sync flag (`effectiveSync` = supplied flag or
   current flag) and clears only explicitly listed, version/parent-checked
   children; if a direct child has a location override and the list is absent,
   the command is rejected with `invalid_request`/`children_required`.
3. The Ent schema/Group edge and generated files were removed. The internal
   `offline_file_tasks` table exists only in SQLite/PostgreSQL migrations and
   test schema assertions; regenerated Swagger/OpenAPI/frontend types contain
   no `OfflineFileTask` definitions or paths.

## Re-review result at `23cfe518`

**No Spec findings.** Re-review confirmed file cleanup durability, sync-child
rules, removal of public API leakage, and the closed operation matrix
requirements for `entity.move`, `entity.delete` and `entity.duplicate`
(preconditions under transaction lock, cycles/missing destinations/competing
placement conflicts, explicit frozen child lists, full aggregate
`expectedVersion`, delete cascade/shared-blob/quota handling, duplicate
options/copyPrefix/allowances/idempotent replay, and both-DB API/storage test
coverage).

## Verification

- SQLite and PostgreSQL (`TEST_POSTGRES_URL`) repository, migration and API
  tests for move/delete/duplicate and startup/sweep cleanup — pass.
- Generated Swagger/OpenAPI and frontend API types regenerated with
  `task --force generate`; `OfflineFileTask` absent from public artifacts.
