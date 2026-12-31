# Code review — Spec axis (#292)

## Scope

- Fixed comparison base: `df839b06`.
- Reviewed commits: `bc37d9fc`, re-review `8b2332d5`.
- Diff command: `git diff df839b06...HEAD`.
- Spec sources: GitHub issue #292 and map issue #291.
- Reviewed files: `GLOSSARY.md` (+23 lines),
  `docs/adr/0025-entity-history-journal.md` (new).

## Initial Spec review (`bc37d9fc`)

All acceptance criteria were met on first pass. Four minor scope-creep items
were flagged against map #291's "Fog: открытых продуктовых решений нет;
технические детали реализации остаются в рамках задач":

1. Decision 6 added a retention rule and truncation indicator ("keeping the
   newest events when a limit applies and indicating when the window truncated
   history").
2. Decision 3 added an implicit-move cause identifier ("identify the entity or
   event that caused them").
3. Decision 2 named imports and duplication as recorded events.
4. Decision 7 added old-archive compatibility ("older archives without history
   remain importable").

No missing acceptance criteria and no contradictions with ADR 0022/0024; the
12-month history window is distinct from ADR 0024's 30-day replay window.

## Resolution and re-review at `8b2332d5`

Commit `8b2332d5` resolves all four scope-creep items:

1. Truncation wording removed from Decision 6, Alternatives and Rationale.
2. Cause identifier replaced by "belong to the same revision and time as the
   causing action".
3. Narrowed to "Creation, changes and movements are recorded".
4. Old-archive clause removed; Decision 7 matches "история включается в экспорт
   и импорт коллекции; общей ленты коллекции в первой версии нет".

One non-blocking wording addition in the fix: the history source is now listed
among values stored as snapshots (Decision 2, Rationale, Consequences),
alongside names and author. This is consistent with the glossary term and
Decision 8 and introduces no new product decision.

Acceptance criteria still met:

- `GLOSSARY.md` has all seven terms with exact Russian interface names:
  «История сущности», «Событие истории», «Ревизия изменений», «Перемещение»,
  «Неявное перемещение», «Офлайн-окно истории», «Источник истории»; no
  implementation details (no storage, numbers or schema).
- ADR 0025 header: `Status: Accepted`, `Date: 2026-12-31`, `Map: [#291]`,
  `Issue: [#292]`.
- All agreed decisions recorded: all entities including storage locations;
  read-only for collection members; append-only delta journal in the same
  transaction as the change; revision grouping; name/author snapshots; move
  definition and implicit moves; no baseline/deletion event; cascade delete;
  12 months / 100 per entity / 20,000 per collection; unconfirmed changes
  hidden; server time; export/import; no collection feed; REST for members and
  read-only App key; MCP as a separate `thingatlas-saas` task.
- Alternatives: snapshots vs deltas, HTTP audit vs repository write, full vs
  limited offline history; consequences explained.

## Verification

- Read full diff and `docs/adr/0025-entity-history-journal.md`; grepped to
  confirm removed phrases are absent and glossary terms are present.
- Link check: `0022-offline-collection-copies.md`,
  `0024-offline-write-queue.md`, `0020-hosted-app-keys.md`,
  `0021-hosted-mcp-app-key-channel.md`, `../../GLOSSARY.md` all exist; link
  titles match target H1s (ADR 0022 and 0024 correct).
- `git diff --check` — pass.

**Final result at `8b2332d5`: no remaining Spec findings.**
