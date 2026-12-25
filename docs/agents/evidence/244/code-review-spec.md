# Code review — Spec axis (#244)

## Scope

- Fixed comparison base: `8910b8e0`.
- Reviewed implementation commits: `42aa765b`, `ccbe70fa`, `d59de7e0`,
  `282d8dd2`, `ea060d42`, `6264ae46`, `ae601b83`, `120aa8dc`.
- Diff command: `git diff 8910b8e0...HEAD`.
- Spec sources: GitHub issue #244, map #240 decisions,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md` (Offline
  writes), `docs/contracts/offline-write-v1.examples.json`, issue #241.

## Initial Spec review (`42aa765b`)

Findings:

1. Replay window configuration was unwired (no config field/`main.go` wiring).
2. The stale-notes conflict regression test built a command and discarded it
   without executing it.
3. Custom-field expectations were optional, allowing overwrites/deletes
   without a base check; expected subfields were only partially compared.
4. Field values were not strictly one typed value like REST card patch.
5. `entity.create` had a check-then-write gap on destination/reference rows.
6. `entity.create` accepted `syncChildEntityLocations`, absent from the
   matrix row (minor scope creep).

## Subsequent Spec reviews and resolutions

- `d59de7e0`:
  - Wired `OfflineReplayWindow` config (`HBOX_OFFLINE_REPLAY_WINDOW`, default
    `720h`) through `main.go` and services.
  - Executed stale-notes conflict assertions.
  - Required complete typed expectations for existing custom fields.
  - Added Postgres pre-locks for create parent/location/entityType/tag.
  - Removed `syncChildEntityLocations` from `entity.create`.
  - Replaced strict field value validation and removed dead notes test.
- `282d8dd2`:
  - Stale custom-field name/type expectations now produce
    `precondition_conflict` instead of `invalid_request`.
  - Field values and expectations require exactly one typed value matching
    their declared type.
  - Duplicate custom-field names across new/rename/remove operations are
    rejected via name ownership tracking.
  - Added regression tests for stale expectations, extra values, duplicate
    names.
- `ea060d42`:
  - Removed unscoped entity/field probes; collisions are mapped through
    savepoints and unique constraints without reading foreign collections.
- `6264ae46`:
  - Update conflict savepoint rolls back scalar/tag/fields before conflict
    `current` is built.
  - Time field expectations validate RFC 3339, normalize UTC and reject empty
    values.
- `ae601b83`:
  - `fields.set` with `expected` for an online-deleted custom field returns
    conflict `record_missing` instead of recreating it.
  - Whitespace-only custom-field names rejected like REST card patch.
- `120aa8dc`:
  - `entity.create` omitted `quantity` defaults to `0` (REST `EntityCreate`
    behavior), with API assertion.

## Final result

- Release Spec review at `ae601b83`: previous fixes verified; one finding
  remained (omitted entity.create quantity defaulted to 1 instead of REST 0).
- Final Spec verification at `120aa8dc`: **No Spec findings.**

Known unrelated baseline failure on `main`: `TestActivationListenerReturnsUnixSocket`
fails in this macOS environment and was not caused by this change.
