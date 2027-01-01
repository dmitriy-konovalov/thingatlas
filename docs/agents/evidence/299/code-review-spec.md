# Code review — Spec axis (#299)

## Scope

- Fixed comparison base: `4196e0b98ea6b8dfc60526fc943fdef7735ccdeb` (main merge commit of PR #311).
- Re-reviewed HEAD: `8e549df832e2ab85d0dc04a4c92bacb97f3f16e4`.
- Branch commits:
  - `7206f154` feat(history): include bounded history window in offline snapshot (#299)
  - `23125189` fix(history): share offline event mapping and test helpers (#299)
  - `8e549df8` test(history): cover empty old-history snapshot and contract checks (#299)
- Diff command: `git diff 4196e0b98ea6b8dfc60526fc943fdef7735ccdeb...HEAD`.
- Spec source: GitHub issue #299 «История 08 — Включить окно истории в офлайн-снимок».
- Context: `docs/adr/0025-entity-history-journal.md`,
  `docs/offline-pwa-v1.md`, `docs/contracts/entity-history-v1.schema.json`.
- Re-review notes: the earlier report covered `7206f154`; this report
  rechecks the final branch at `8e549df8`, including the refactor in `23125189`
  and the follow-up in `8e549df8`.

## Findings

**Final verdict: no blocking spec findings.**

### (a) Requirements missing or partial

None. All requested items remain implemented and covered:

- Spec: «В `OfflineCollectionSnapshot` добавить опциональные поля
  `history: OfflineHistoryEvent[]` и `historyWindow: { months: 12,
  maxPerEntity: 100, maxTotal: 20000, truncated: boolean }`.» —
  `OfflineCollectionSnapshot.History` and `HistoryWindow` exist with the
  requested JSON names and values; `history` is an empty array when nothing
  fits.
- Spec: «Сохранить `contractVersion: 1` … `write.contractVersion` не менять.»
  — unchanged; API and repo write tests pass.
- Spec: «Читать историю в том же read-only снимке/транзакции: все сущности
  коллекции, включая места; `occurred_at >= now - 12 месяцев`; не более 100
  последних событий на сущность; не более 20 000 на коллекцию; сортировка
  `occurred_at DESC, id DESC`; `truncated: true`, если что-то отброшено окном
  или лимитами.» — read inside the snapshot transaction client; group-scoped
  query covers items and locations; inclusive 12-calendar-month cutoff;
  per-entity and total limits; ordering; all three truncation causes.
- Spec: «Формат `OfflineHistoryEvent` совпадает с REST DTO из T3; названия
  мест/родителей/автора — снимки, без запросов к удалённым записям.» — after
  `23125189`, `OfflineHistoryEvent` embeds `EntityHistoryEvent` plus `entityId`
  and shares `newEntityHistoryEvent` with REST; `8e549df8` adds a JSON contract
  check proving the fields are flattened at the top level, not nested. Only
  `entity_history_events` is queried; snapshots survive deletion.
- Spec: «Обновить `docs/offline-pwa-v1.md`: поля, пример, правило «отсутствие
  `history` = пустая история», смысл `truncated`, совместимость; не менять
  write contract.» — present in the snapshot example, the «Offline history
  window» section, and now also in «Observable checks» item 2 (added by
  `8e549df8`); the write contract is untouched.
- Spec: «Тесты сборки снимка на окно/лимиты/порядок/`truncated` на SQLite и
  PostgreSQL; тест снимка без истории; проверка отсутствия N+1 и лишних
  запросов к удалённым записям.» — shared contract test covers all of these on
  SQLite and PostgreSQL (PostgreSQL test registered in the partial-backend CI
  allowlist); `8e549df8` adds the all-old-history case (`history: []`,
  `truncated: true`) on both backends; query-count test covers no N+1 and
  deletion of referenced records.

Earlier non-blocking notes and their status at `8e549df8`:

1. **Generated TypeScript optionality / missing `historyWindow` defaulting** —
   partially addressed: the contract now explicitly states in «Observable
   checks» that a snapshot without `historyWindow` loads as the default window
   with `truncated: false`. Generated `data-contracts.ts` still marks both
   fields required because the server always emits them (same pattern as
   `collection.legacyLabelOrigins`), and Go decoding of a legacy snapshot
   yields a zero `HistoryWindow`; runtime defaulting remains the client task
   (#301), not a #299 gap.
2. **«Observable checks» item 2 not extended** — addressed by `8e549df8`.
3. **All-old-history case not separately asserted** — addressed by `8e549df8`
   (`all history outside window is empty and truncated`), run on SQLite and
   PostgreSQL.
4. **Cutoff precision vs serialized `capturedAt`** — addressed by `8e549df8`:
   `capturedAt` is now truncated to whole seconds before both the cutoff and
   response formatting, so `occurredAt >= capturedAt - 12 calendar months` is
   exact with the serialized value. No spec issue introduced.

### (b) Behaviour not asked for (scope creep)

None material. `8e549df8` only tightens tests and documentation and aligns
`capturedAt` precision; `23125189` is the standards-driven mapping/test-helper
refactor whose REST nil-actor-ID change is spec-neutral. Workflow allowlist and
generated API/type outputs are expected for the required contract and
PostgreSQL verification.

### (c) Implemented requirements that look wrong

None found at `8e549df8`.

- Truncation detection remains sound: `MAX(entity_rank) OVER ()` is computed
  over all in-window events before the outer `entity_rank <= 100` filter and
  `LIMIT 20001`; total truncation is detected with `maxTotal + 1`; age
  truncation uses a collection-scoped `EXISTS` query with the same cutoff.
- Embedded `EntityHistoryEvent` serializes flattened, verified by the new JSON
  test; REST and offline event shapes are identical apart from `entityId`.
- Snapshot read point, ordering, collection isolation and deleted-record
  snapshot behavior are unchanged and pass on the final HEAD.

## Verification

- `cd backend && go test ./internal/data/repo -run 'TestOfflineSnapshotHistorySQLite|TestOfflineSnapshotHistoryQueryCountAndDeletedRecords|TestOfflineSnapshotSingleReadPointSQLite|TestOfflineSnapshotBatchQueryCount|TestOfflineSnapshot' -count=1` — pass at `8e549df8`.
- `cd backend && go test ./app/api -run 'TestOfflineSnapshot' -count=1` — pass at `8e549df8`.
- PostgreSQL runtime test `TestPostgresOfflineSnapshotHistory` was not run locally (`TEST_POSTGRES_URL` unset); it is defined, shares the updated contract test including the all-old-history case, and is included in `.github/workflows/partial-backend.yaml`.
- `docs/offline-pwa-v1.md` snapshot example JSON parsed successfully.

## Verdict

Spec-complete for issue #299 at HEAD `8e549df8`. Earlier non-blocking notes were
addressed (or explicitly remain client-side #301 work); no blocking or
non-blocking spec findings remain for this issue.

## Rebase reconciliation

- New comparison base: `2ae074fb9b568ede506a2b9f9986168830ec379d` (updated
  `origin/main` with PR #310/#302 merged).
- Rebased branch commits:
  - `ccc0a789` feat(history): include bounded history window in offline snapshot (#299)
  - `79071425` fix(history): share offline event mapping and test helpers (#299)
  - `d560530f` test(history): cover empty old-history snapshot and contract checks (#299)
  - `1f0c717a` docs: record #299 code review evidence
- Diff command: `git diff 2ae074fb9b568ede506a2b9f9986168830ec379d...HEAD`.
- Conflict resolutions verified:
  - `.github/workflows/partial-backend.yaml`: the PostgreSQL test allowlist
    keeps #302's `TestPostgresCollectionImportRestoresEntityHistory` and
    `TestPostgresCollectionImportHistorySynthesis` alongside #299's
    `TestPostgresOfflineSnapshotHistory`.
  - `backend/internal/data/repo/repo_entity_history.go`: #302's
    `historyEventWriter`/`appendHistoryEvents` implementation is preserved
    unchanged; #299's `newEntityHistoryEvent` shared mapping is added below it
    and `mapEntityHistoryEvent` delegates to it.
- Diff against the new base contains the same #299 snapshot history
  implementation, contract document updates, generated API/types, tests, and
  workflow registration reviewed at `8e549df8`; no #302 code was dropped or
  altered beyond the shared mapping extraction. The embedded
  `OfflineHistoryEvent` flattening test and all-old-history test are present.
- Verification at rebased HEAD `1f0c717a`:
  - `cd backend && go test ./internal/data/repo -run 'TestOfflineSnapshot|TestEntityRepository_OfflineSnapshot|TestPostgresEntityHistoryRepository|TestEntityRepository_History' -count=1` — pass.
  - `cd backend && go test ./app/api -run 'TestOfflineSnapshot' -count=1` — pass.
  - PostgreSQL runtime test `TestPostgresOfflineSnapshotHistory` remains
    registered in CI (not run locally because `TEST_POSTGRES_URL` is unset).
- **Final verdict after rebase: spec-complete for #299 with #302 preserved; no
  blocking or non-blocking spec findings.**
