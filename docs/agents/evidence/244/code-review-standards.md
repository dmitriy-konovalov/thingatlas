# Code review — Standards axis (#244)

## Scope

- Fixed comparison base: `8910b8e0` (current `main` at start).
- Reviewed implementation commits: `42aa765b`, `ccbe70fa`, `d59de7e0`,
  `282d8dd2`, `ea060d42`, `6264ae46`, `ae601b83`, `120aa8dc`.
- Diff command: `git diff 8910b8e0...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/frontend.instructions.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`,
  `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md`.

## Initial Standards review (`42aa765b`)

Hard documented-standard findings:

1. HTTP response status and response construction lived in
   `repo.OfflineCommandResponse{HTTPStatus, Body}` and the service serialized
   epoch-closed responses, violating the handler/service layer rules.
2. Entity create/update validation reimplemented card limits instead of
   reusing the repository validation rules (`EntityPatch.ValidatePatch` /
   ADR 0024 "reuse the same repository/service validation rules").
3. The command handler read and parsed the request body again after the
   shape middleware had already parsed it, and did not use the shared context
   handoff, creating duplicate parsing.
4. Judgement-call smells: parallel scalar-field switch tables, repeated
   field input structs, duplicated epoch-closed/replay-window result builders,
   and an unwired replay-window option.

## Resolution

- `ccbe70fa`: moved HTTP status mapping and response writing to
  `HandleOfflineCollectionCommand`; repository returns a domain
  `OfflineCommandResponse{Status, Body}`; service returns domain errors/
  outcomes; envelope parsed once in `mwOfflineCommandShape` and passed via
  request context; entity validation reuses `EntityPatch.ValidatePatch`.
- `d59de7e0`: wired `HBOX_OFFLINE_REPLAY_WINDOW` through config and `main`;
  made field preconditions complete and strict; added create reference locks;
  removed `syncChildEntityLocations` from `entity.create`.
- `282d8dd2`: reused `OfflineWriteEpoch`, fixed middleware comment, removed a
  dead validation branch and duplicate state-revision query helper.
- `ea060d42`: removed unscoped `Entity`/`EntityField` existence probes;
  collection-scoped checks plus savepoint constraint mapping handle ID
  collisions without cross-collection reads; added cross-collection tests.
- `6264ae46`: rollback savepoint around update mutation so conflict `current`
  never includes uncommitted partial writes; strict RFC 3339 UTC normalization
  for time field expectations.
- `ae601b83` / `120aa8dc`: deleted custom-field resurrection conflict,
  whitespace-only field name rejection, REST-matching default quantity `0`.

## Re-review results

- Re-review at `282d8dd2`: no hard documented-standard violations; only
  judgement-call smells remained (scalar switch tables, duplicated field-type
  switches, command status string literals).
- Final release review at `6264ae46`/`ae601b83`: **No hard violations.**
- Final verification at `120aa8dc`: **No hard violations**; commit is limited
  to matching REST create default quantity `0` and its API assertion.

Known unrelated baseline failure on `main`: `TestActivationListenerReturnsUnixSocket`
fails in this macOS environment and was not caused by this change.
