# Code review — Spec axis (#296)

## Scope

- Fixed comparison base: `94ad0573` (merge commit of PR #306, `origin/main`).
- Reviewed commits: `af08749b` (implementation), `a112f2af` (review
  fixes), `1f9e7735` (final review fixes), `fad02741` (lint fixes).
- Diff command: `git diff 94ad0573...HEAD`.
- Spec sources: GitHub issue #296, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`.

## Initial review at `af08749b`

**Verdict: all listed paths implemented; five findings on explicitness,
rollback/deletion test strength, a bootstrap side effect, and one
transaction-scope bug.**

1. **Auto-assigned `assetId` suppression was implicit.** Spec:
   "`EnsureImportRef`/`EnsureAssetID` и прочие служебные вызовы историю не
   пишут (... для авто-присвоения `assetId` явно подавить)." `EnsureAssetID`
   called `SetAssetID`, which had no history path, but no explicit suppression
   guard existed.
2. **Rollback tests did not exercise event rollback.** Spec: "Каждая точка
   пишет историю в своей транзакции; ошибка применения не оставляет событий."
   The first rollback tests failed before history insertion.
3. **Deletion test could not prove no deletion event.** Spec: "отсутствие
   события при удалении." Cascade deletion would also remove a hypothetical
   deletion event.
4. **Bootstrap seeding side effect.** Spec: "Каждая пользовательская точка
   создания ... пишет историю" and "прочие служебные вызовы историю не пишут."
   Registration-seeded locations emitted system `created` events.
5. **`UpdateByGroup` hosted check queried `r.db` inside an open transaction.**
   Spec: "Обернуть в транзакцию ... и писать событие в той же транзакции."

All primary requirements were otherwise present: repository create/template/
duplicate/containers/`UpdateByGroup`, offline create/duplicate/create-from-
template/move with server time and sync-user actor, CSV new `imported` and
existing `updated` rows, suppressed `patchCSVParentRefs`, and no deletion
events.

## Resolution and re-review at `a112f2af`

- `EnsureAssetID` and `EnsureImportRef` now explicitly wrap their context with
  `repo.WithEntityHistorySuppressed`; CSV new-row completion update is also
  explicitly suppressed so automatic `assetId` assignment and creation fields
  do not add a second revision.
- Rollback tests now install a SQLite trigger that aborts history inserts and
  prove `Create`, `CreateFromTemplate`, `Duplicate`, `CreateContainer`,
  `UpdateContainer`, `UpdateByGroup`, and offline `entity.create` roll back
  entities, updates, receipts, and history together.
- Deletion tests install the same insert-blocking trigger before `Delete`,
  `DeleteByGroup`, and `DeleteContainerByGroup`, proving deletion never
  attempts a history insert.
- `UpdateByGroup` now checks hosted status through `tx.Group`, not `r.db`.
- Bootstrap default-location history was initially suppressed, then reverted
  at `1f9e7735` after the Standards review correctly cited ADR 0025 decisions
  2 and 5: seeded locations are new entities created after deployment and must
  record `created` events with the system actor/source.

Spec re-review at `a112f2af` found **no missing, partial, or wrong
requirements**; it noted the CSV parent-ref placement suppression as the
explicitly permitted option ("подавить запись на время внутренних патчей или
включить финальное размещение в событие импорта") and flagged the bootstrap
suppression only as a minor unrequested extra, resolved in favor of ADR 0025.

## Final delta and re-review at `1f9e7735`

- Reverted default-location suppression in `service_user.go`; seeded locations
  again record `created` history with system actor/source, matching ADR 0025
  and the glossary.
- Recorder consolidation is behavior-preserving: created/imported kind
  selection by source, duplicated events with `sourceEntity` snapshots,
  update/move snapshots, and suppression checks remain intact.

## Lint delta and re-review at `fad02741`

- Extracted `syncEntityFieldsFromUpdate` from `UpdateByGroup` to satisfy
  `gocyclo`, preserving transaction scope, queries, field mutations, spans,
  error propagation, and ordering before history recording and commit; added
  shared test constants for repeated strings to satisfy `goconst`.
- Spec delta review: **no findings introduced or remaining; all issue #296
  requirements and ADR 0025 guarantees remain intact.**

Final Spec verdict: **PASS — issue #296 acceptance criteria are met; no
remaining Spec findings.**

Acceptance criteria check:

- Repository create/template/duplicate/container/update/group-update paths
  write events in their mutation transactions — covered by repository tests.
- Offline create/duplicate/create-from-template/move use `source = offline`,
  sync-user actor, server time, and replay adds no second event — covered.
- CSV import writes `imported` for new rows and `updated` with actual changes
  for existing rows; `patchCSVParentRefs` creates no separate moves or
  revisions — covered.
- `EnsureAssetID`/`EnsureImportRef` and deletion write no history — covered.
- Rollback leaves no entity, update, receipt, or history event — covered with
  history-insert-blocking triggers.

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
