# Code review — Standards axis (#299)

## Scope

- Original fixed comparison base: `4196e0b98ea6b8dfc60526fc943fdef7735ccdeb` (main merge commit of PR #311); initial reviewed commit `7206f1546439499deaf820c2e4fda5bbf9ed5a4b`.
- Rebased comparison base: `2ae074fb9b568ede506a2b9f9986168830ec379d` (updated `origin/main`, PR #310/#302 merged); branch commits `ccc0a789` (feat), `79071425` (fix mapping/test helpers), `d560530f` (tests/docs), `1f0c717a` (evidence).
- Diff commands: `git diff 4196e0b9...HEAD` (original review) and `git diff 2ae074fb...HEAD` (rebase re-review).
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0025-entity-history-journal.md`,
  `docs/contracts/entity-history-v1.schema.json` and examples,
  `docs/offline-pwa-v1.md`, `.github/pull_request_template.md`, plus the
  Fowler smell baseline.

## Findings

**Verdict: one documented-standard violation; several non-blocking judgement calls.**

### Hard violation

1. **Existing history mapping pattern not reused — `backend/internal/data/repo/repo_offline_snapshot_history.go:33-45,109-153`.**
   `.github/instructions/backend-internal-data.instructions.md` (Data layer,
   last bullet) requires following "the existing transaction and mapping
   patterns in the affected repository." The new `OfflineHistoryEvent` repeats
   all seven fields of `EntityHistoryEvent` (`repo_entity_history.go:109-117`),
   whose existing comment declares it "the public history event shape shared by
   REST and the offline snapshot." `readOfflineSnapshotHistory` also re-implements
   `mapEntityHistoryEvent` (UTC conversion, enum casts, actor-ID pointer copy,
   nil-payload default, JSON payload decode), and already differs on nil actor
   ID handling. Embed `EntityHistoryEvent` plus `EntityID` and share a row
   mapping helper. Transaction/read-point and collection-scoping patterns are
   followed.

### Judgement calls / baseline smells

- **Duplicated Code / Data Clumps** — `repo_offline_snapshot_history.go:36-45`:
  `OfflineHistoryEvent` repeats `EntityHistoryEvent`'s field group instead of
  embedding it; `111-153` repeats the mapping logic of
  `mapEntityHistoryEvent`.
- **Duplicated Code (tests)** — `repo_offline_snapshot_history_test.go:424-470`
  duplicates the SQLite counting-driver setup from
  `repo_offline_snapshot_test.go:650-668`; the ordering assertion loop repeats
  at lines `332-338` and `384-390`; API test `offline_snapshot_test.go:255-270`
  repeats the REST-vs-snapshot field comparison already in the repo test
  (`253-269`). Extract shared helpers.
- **Mysterious Name** — `repo_offline_snapshot_history.go:119,139,155-158`:
  `rank` scans the global `max_entity_rank` column and is maxed into
  `maxEntityRank`; scan directly into `maxEntityRank` or rename.
- **Feature Envy (minor)** — `readOfflineSnapshotHistory` is a free function
  that knows `entity_history_events` column layout and `EntityHistoryActor`
  mapping rather than living with the entity-history mapper.

### Standards checks that pass

- ADR 0025 decision 6 and `docs/offline-pwa-v1.md` "Offline history window":
  12-calendar-month cutoff, 100 per entity, 20,000 per collection after
  per-entity limit, `occurredAt DESC, id DESC`, `truncated` semantics, server
  snapshots, collection isolation, and empty `history: []` all match the code.
- `AGENTS.md` step 3: generated OpenAPI/Swagger, public API docs, and
  `frontend/lib/api/types/data-contracts.ts` are included; SQLite and PostgreSQL
  runtime tests exist and the PostgreSQL test is registered in
  `.github/workflows/partial-backend.yaml` (satisfying `.github/AGENTS.md`).
- `docs/offline-pwa-v1.md` and ADR/glossary terminology updated consistently;
  no schema/migration change; no new locale strings.

## Initial verdict at `7206f154`

One hard documented-standard finding (reuse the existing shared
`EntityHistoryEvent` shape and mapping pattern) and non-blocking smell
judgement calls.

## Re-review at `8e549df8`

Reviewed commits `7206f154`, `23125189`, `8e549df8` against the same fixed base
`4196e0b9`. `git diff 4196e0b9...HEAD` includes all three.

### Resolution

- **Hard finding resolved.** `OfflineHistoryEvent` now embeds
  `EntityHistoryEvent` (`repo_offline_snapshot_history.go:36-39`), and both REST
  mapping (`mapEntityHistoryEvent`) and snapshot scanning call the shared
  `newEntityHistoryEvent` constructor (`repo_entity_history.go:339-383`). The
  mapping duplication is gone; JSON flattening is asserted by the new contract
  test.
- **Duplicated Code resolved.** `assertOfflineHistoryOrdered` replaces both
  ordering loops; `newOfflineSnapshotCountingRepos` shares the SQLite
  counting-driver setup; the API test no longer repeats REST-vs-snapshot field
  comparisons.
- **Mysterious Name resolved.** `rank` is now `rowMaxEntityRank`.
- **Feature Envy resolved** by the shared history-event constructor.
- **No new Standards issues in `23125189` / `8e549df8`.** `capturedAt` is
  truncated to seconds so the serialized `capturedAt` matches the cutoff
  calculation (still RFC 3339 UTC). New tests cover all-old-history empty
  `history: []` with `truncated: true` and flattened JSON fields.
  `docs/offline-pwa-v1.md` compatibility checklist matches the contract.
  Generated OpenAPI/Swagger and frontend types remain consistent with the
  flattened `OfflineHistoryEvent` shape.
- Minor non-blocking note: `newEntityHistoryEvent` has nine positional
  parameters, but it is a private mapper called from two places and removes the
  prior duplication; acceptable.

### Final verdict

**PASS — Standards-clear.** The single hard finding and all actionable
judgement calls are resolved; remaining note is non-blocking.

## Rebase reconciliation at `1f0c717a`

Reviewed `git diff 2ae074fb9b568ede506a2b9f9986168830ec379d...HEAD` for
`ccc0a789`, `79071425`, `d560530f`, `1f0c717a`. The code changes are identical
to the previously approved `7206f154`/`23125189`/`8e549df8` state; only the
base and commit SHAs changed, plus evidence files.

- **`.github/workflows/partial-backend.yaml` conflict resolution correct.**
  The regex keeps #302's `TestPostgresCollectionImportRestoresEntityHistory`
  and `TestPostgresCollectionImportHistorySynthesis` and adds
  `TestPostgresOfflineSnapshotHistory`; both #302 test functions exist in
  `backend/internal/core/services/service_exports_history_test.go`.
- **`repo_entity_history.go` auto-merge correct.** Base #302's
  `historyEventWriter` interface and `appendHistoryEvents` are preserved
  unchanged, and #299's `newEntityHistoryEvent`/`mapEntityHistoryEvent` share
  the public event shape. No duplicate or lost writer code.
- No Standards issues introduced by the rebase; the hard finding and
  judgement-call resolutions from `8e549df8` remain intact.
- **Final verdict: PASS — Standards-clear at `1f0c717a`.**

## Verification notes

- `cd backend && go test ./internal/data/repo -run 'TestOfflineSnapshotHistorySQLite|TestOfflineSnapshotHistoryQueryCountAndDeletedRecords|TestOfflineSnapshotSingleReadPoint' -count=1` — pass at rebased HEAD.
- `cd backend && go test ./app/api -run TestOfflineSnapshotIncludesHistoryWindow -count=1` — pass at rebased HEAD.
- PostgreSQL test `TestPostgresOfflineSnapshotHistory` not run locally
  (`TEST_POSTGRES_URL` unset); registered in the partial-backend CI allowlist.
- `git diff --check 4196e0b...HEAD` and `git diff --check 2ae074fb...HEAD` — clean.
- Inspected generated API/type diffs manually; `.gitattributes` marks
  `frontend/lib/api/types/data-contracts.ts` `-diff`, so checked it directly.
- Did not re-run `task generate` because it rewrites generated files; generated
  output matches the new struct fields.
- No code or other files modified except this report.
