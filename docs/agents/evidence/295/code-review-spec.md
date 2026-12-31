# Code review — Spec axis (#295)

## Scope

- Fixed comparison base: `9c28e742` (merge commit of PR #305, `origin/main`).
- Reviewed commits: `e04712f4` (implementation), `b2695cc7` (review fixes).
- Diff command: `git diff 9c28e742...HEAD`.
- Spec sources: GitHub issue #295, map issue #291,
  `docs/adr/0025-entity-history-journal.md`, `GLOSSARY.md`,
  `docs/contracts/entity-history-v1.schema.json`,
  `docs/contracts/entity-history-v1.examples.json`.

## Initial review at `e04712f4`

**Verdict: no missing or wrong behavioral requirement.**

- REST PATCH, MCP batch and offline `entity.update` record history in the same
  repository transaction before commit; offline receipt replay returns before
  applying the command.
- Per-plan before snapshots are taken in `buildSinglePatchPlan` and immediately
  before each changed plan in `applyBatchPlans`; the snapshot includes scalar
  fields, tags, custom fields, type, parent/override and effective location
  resolved through `resolveEntityLocation`.
- Diffs compare actual before/after values. `updated` includes the standard
  user fields from `EntityPatch`, tags, custom fields and `entityTypeId`
  (`{id,name}`), excludes `importRef`, `syncChildEntityLocations` and automatic
  `assetId` assignment, and includes manual `assetId` changes. Placement keys
  never enter `updated`.
- A move is a change of `(effectiveLocationID, parentID)`; override-only changes
  with the same effective location and parent emit nothing. Field changes emit
  one `updated` with all changes; a move emits a separate `moved` with the same
  revision ID and `occurredAt`.
- `plan.changed == false` writes nothing.
- Actor/source propagation covers `web`, `api` (static and hosted App keys),
  `mcp` (MCP channel precedence with `app_key_id`), `offline`, `import` and the
  system fallback.

Contract conformance: payloads conform to `entity-history-v1.schema.json` —
`updated` `changes` non-empty, standard scalar/date/boolean/number branches,
`entityTypeId` nullable named ref, complete sorted tag snapshots with `[]` for
an empty set, `customField:<uuid>` with label, `moved` `from`/`to` nullable
placement refs, system actors without `id`, valid enums, UTC timestamps and
allowed properties only.

Minor verification notes:

- `importRef` exclusion and manual `assetId` inclusion were tested; automatic
  `assetId` assignment (no patch-plan path auto-assigns it today) and
  `syncChildEntityLocations` (absent from `EntityPatch`) were not directly
  asserted.
- Collection-import source wiring in `runImport` was untested; CSV import was
  covered.
- `normalizeHistoryActor` mapped an empty source on a user actor to `system`
  rather than a user-channel default.

No material scope creep: eager-loading parent/location entity types is required
for `resolveEntityLocation`, and offline/import/static API-key source plumbing
is required by the issue.

## Resolution and re-review at `b2695cc7`

**Verdict: PASS — issue #295 acceptance criteria are met; no remaining Spec
findings.**

- `normalizeHistoryActor` now defaults a user actor with empty source to `web`;
  the no-actor path remains `source = system`, `actor_kind = system`.
- `TestDiffEntityHistoryExcludesAutomaticAssetIDAssignment` proves automatic
  `assetId` assignment is excluded while manual `assetId` is emitted;
  `syncChildEntityLocations` remains absent from `EntityPatch` and the diff.
- `TestCollectionImportHistoryContextUsesImportSource` verifies collection
  import `source = import` and user actor wiring.
- Refactors in the delta (`withHistoryActor` rename,
  `historyNamedRefPayload`, `recordEntityPatchHistory` taking meta, removing
  unused field-type snapshot state) do not change required behavior.
- Acceptance rechecked: REST PATCH multiple fields produce one revision;
  name + location change produce `updated` and `moved` sharing revision ID and
  time; offline replay does not duplicate history; no-op, tags-only, custom
  fields, move, technical-field exclusion and source/actor scenarios are
  covered by tests.

## Verification

- `cd backend && TMPDIR=/private/tmp go test ./... -count=1` — all packages
  pass.
- `cd backend && go test ./internal/data/repo ./internal/core/services ./app/api -run 'TestEntityRepository_PatchHistory|TestDiffEntityHistory|TestCSVImportHistory|TestCollectionImportHistory|Test_NewContextHistoryActor|TestEntityHistoryRESTPatchCapture|TestEntityHistoryMCPBatchCapture|TestEntityHistoryOfflineUpdateCaptureAndReplay' -count=1` — pass.
- `cd backend && golangci-lint run ./internal/data/repo ./internal/core/services ./app/api/...` — 0 issues.
- Skipped: PostgreSQL tests (`TEST_POSTGRES_URL` not configured; no schema
  migration or dialect-specific SQL change).
