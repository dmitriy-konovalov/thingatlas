# Code review — Standards axis (#251)

## Scope

- Fixed comparison base: `7ad81a52`.
- Reviewed commits: `9374d5a2`, re-review `047505b2`.
- Diff command: `git diff 7ad81a52...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`, `docs/agents/issue-tracker.md`,
  `docs/agents/domain.md`, `GLOSSARY.md`, `docs/adr/0024-offline-write-queue.md`,
  `docs/offline-pwa-v1.md`, `docs/contracts/offline-write-v1.examples.json`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/frontend.instructions.md`, `frontend/localization/README.md`,
  plus the Fowler smell baseline.

## Initial Standards review (`9374d5a2`)

Hard documented-standard violations:

1. **Collection scoping of writes** — `backend/internal/data/repo/repo_offline_command_maintenance.go:580-592`
   (`applyOfflineMaintenanceUpdate`): `c.tx.MaintenanceEntry.UpdateOneID(maintenanceID)...Save(c.ctx)`
   had no collection predicate. `backend-internal-data.instructions.md`: "Scope collection-owned
   reads and writes to the authorized collection, using its own predicate or a relationship to a
   collection-owned record." The snapshot lookup mitigates risk but does not follow the rule/pattern.
2. **Missing translation key from new reason map** — `frontend/composables/use-maintenance-writes.ts:51-74`
   listed `"dependency_blocked"` in `KNOWN_REASON_CODES`, producing
   `offline.queue.reasons.dependency_blocked`, absent from both `en.json` and `ru.json`.
   `frontend.instructions.md`: "Put user-facing strings in `locales/` and use the existing
   translation conventions."

Judgement-call smells:

- **Repeated Switches / Primitive Obsession** — repeated `switch field` over
  `completedDate|scheduledDate|name|description|cost`, and `maintenanceValidationReason`
  switching on error-message text while duplicating the description limit literal.
- **Duplicated Code** — `normalizeOfflineMaintenanceDate` re-implemented `parseOfflineDate`;
  create builder repeated validation from `normalizeMaintenanceWriteValues`;
  `use-maintenance-writes` duplicated `maintenanceRecordFromSnapshotEntry`;
  `ListView` duplicated `operationTargetsMaintenance`; `activeCollectionId` duplicated.
- **Duplicated outcome handling** — delete/complete toast ladders repeated in `ListView`
  and create/edit ladders in `EditModal`.
- **Speculative Generality** — optional `operations` in form builder input objects plus
  positional parameter; exported `maintenanceCommandPayload` had no production caller.
- **Duplicated filter logic** — global vs per-item maintenance filtering/sorting branches
  in `collection-reader.ts`.

## Resolution (`047505b2`)

- Maintenance update now uses a collection-scoped `Update().Where(ID, HasEntityWith(group))`
  and returns not-found when zero rows change; delete's update/delete lock order was also
  aligned with the PostgreSQL row-before-group discipline.
- `dependency_blocked` now maps to an explicit translation key added to both `en.json`
  and `ru.json`.
- Field parsing/getting/setting is a shared field codec map; validation uses typed sentinel
  errors with `errors.Is`; date normalization reuses `parseOfflineDate`.
- Create builder reuses `normalizeMaintenanceWriteValues`; `recordFromEntry` reuses
  `maintenanceRecordFromSnapshotEntry`; form builders accept operations only as a positional
  parameter; unused exported `maintenanceCommandPayload` removed; ListView uses the shared
  `operationTargetsMaintenance`; delete/complete toast handling is centralized.
- Maintenance reader filtering/sorting extracted into named helpers.
- Residual judgement notes: `activeCollectionId` helper duplication and the separate
  EditModal multi-item outcome loop remain non-blocking style follow-ups.

## Re-review result at `047505b2`

**No remaining hard documented-standard violations and no blocking smells.** The re-review
confirmed the scoped update query, localized `dependency_blocked` key, and that refactors
address the earlier judgement findings. Non-blocking leftovers: duplicated
`activeCollectionId` helper and anonymous snapshot-record shape.

## Final re-review at `26bbbb69`

**Standards axis clean at `26bbbb69`.** The final commit adds only the self-host notifier
delivery test and evidence docs. Non-blocking notes: prefer recording an HTTP handler read
error and asserting after `SendNotifiersToday` rather than calling `require` from the server
goroutine; computing the scheduled date right before the test command avoids a theoretical
local-midnight edge.

## Verification

- `go test ./internal/data/repo -run TestOfflineCommandMaintenance` — pass (SQLite; PostgreSQL
  tests skipped in this environment because `TEST_POSTGRES_URL` is not set).
- `go test ./app/api -run TestOfflineCommandMaintenance` — pass.
- `go test ./internal/core/services -run TestHostedMaintenanceRemindersSeeAcceptedOfflineCommands` — pass.
- `go vet ./internal/data/repo ./app/api ./internal/core/services` — pass.
- `pnpm run typecheck` — pass.
- `pnpm run lint:ci` — 0 errors, one pre-existing warning in `locales/zh-TW.test.ts`.
- Frontend offline/localization tests — pass.
- Playwright `offline-pwa-maintenance.browser.spec.ts` — 9/9 pass (chromium, firefox, webkit).
- Known unrelated baseline failure: `TestActivationListenerReturnsUnixSocket` (macOS environment).
