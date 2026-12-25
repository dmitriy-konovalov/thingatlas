# Code review — Standards axis (#248)

## Scope

- Fixed comparison base: `fa908dc9` (`main`, after #252).
- Initial implementation commit: `92b71dc8`, reviewed via
  `git diff fa908dc9...92b71dc8`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `.github/instructions/frontend.instructions.md`,
  `.github/instructions/backend-internal-data.instructions.md`,
  `.github/instructions/backend-app-api-handlers.instructions.md`,
  `.github/instructions/backend-internal-core-services.instructions.md`,
  `frontend/localization/README.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  ADR 0024 and `docs/offline-pwa-v1.md`. The review also applied the Fowler
  smell baseline from the code-review skill.

## Initial review result (92b71dc8)

### Hard violations

- **`backend/internal/data/repo/repo_offline_command_tags.go` — `offlineTagParentConflictResult`**:
  runs unscoped `c.tx.Tag.Query().Where(tag.ID(parentID)).Exist(c.ctx)` to
  distinguish `foreign_parent` from `dependency_missing`, exposing whether a
  UUID exists in another collection. Violates
  `backend-internal-data.instructions.md`: "Scope collection-owned reads and
  writes to the authorized collection". Use a collection-scoped query and a
  single missing/foreign outcome.
- **`repo_offline_command.go` (tag handlers)**: tag create/update/delete only
  publish `r.publishMutationEvent` (`EventEntityMutation`). REST
  `TagRepository.Create/Update/DeleteByGroup` publish `EventTagMutation`, and
  the controller subscribes `EventTagMutation` for `tag.mutation`. Breaks "use
  the existing transaction and mapping patterns"
  (`backend-internal-data.instructions.md`).
- **`frontend/lib/offline/collection-reader.ts:148` and
  `frontend/composables/use-reference-write.ts:89`**:
  `(undefined as unknown as EntityTypeSummary["defaultTemplate"])` fabricates a
  value for a required generated field, contradicting
  `frontend.instructions.md` ("Check the client and the relevant endpoint
  wrapper for real … response shapes"). The contract's `defaultTemplate` is
  non-optional; fix the type/contract rather than casting.
- **`frontend/lib/offline/reference-forms.ts` (`buildTagUpdateDraft` /
  `buildEntityTypeUpdateDraft`)**: pending same-record commands are only
  ordered via `dependsOn`; expected values still come from the stale base
  snapshot, with no value binding to the earlier command's result. Two offline
  renames of one tag/type produce a second command expecting the base value and
  conflict on reconnect, contrary to the offline contract's sequential-edit /
  merge model (`docs/offline-pwa-v1.md`, offline write checks 21–22).

### Baseline smells (judgement calls)

- **Duplicated Code**: savepoint/rollback/conflict blocks are near-identical in
  `repo_offline_command_tags.go` and
  `repo_offline_command_entity_types.go`; extract a shared transaction-savepoint
  helper.
- **Duplicated Code / Data Clumps**: `pendingTagDependencies` vs
  `pendingEntityTypeDependencies`, `buildTagDeleteDraft` vs
  `buildEntityTypeDeleteDraft`, and the repeated snapshot/fallback `current`
  construction in `useReferenceWrite` (`updateTag/deleteTag/updateEntityType/deleteEntityType`)
  differ only by record kind.
- **Divergent Change / Duplicated Code**: `bindOfflineSync()` is copied
  verbatim into `stores/tags.ts` and `stores/entityTypes.ts`; move
  store-subscription lifecycle into one composable/helper.
- **Feature Envy**: tag parent classification lives in
  `repo_offline_command_tags.go` and reaches into `c.tx.Tag` instead of the
  repository.
- **Speculative Generality**: `operationTargetsTag` contains redundant clause
  `(operation.type === "tag.create" && effect.tagId === undefined && effect.tag?.id === tagId)`,
  already implied by `effect.tag?.id === tagId`.
- **Primitive Obsession**: `map[string]json.RawMessage` plus repeated string
  field names and two parallel patch structs (`entityTypeFieldPatch` /
  `offlineEntityTypePatchFields`) stand in for one typed patch model.

## Re-review at 06aa4fc1

All four initially reported hard violations were resolved. One hard fallback
issue remained in `useReferenceWrite.deleteTag` / `deleteEntityType`: a direct
`submitFallbackDelete` path could run REST deletes for hidden, paused,
unverified or membership-blocked write-prepared copies instead of respecting
the shared write gateway. Judgement-only notes remained: duplicated
savepoint/conflict blocks, parallel dependency/current-record builders,
parallel REST/offline hierarchy helpers in `repo_tags.go`, and a hard-coded
nil UUID in `overlay.ts`.

## Fix at dcc30b38

- Exported `supportsOnlineFallback` and used it in both nullable-draft delete
  paths so only read-only/unsupported/no-client states fall back to REST;
  paused, hidden, session, membership and dependency states fail locally.
- `buildTagDeleteDraft` now also orders after pending child creates, pending
  moves under the deleted tag and pending item tag additions.
- Extended browser coverage for the addressed item tag flow and independent
  tag preservation.
- Clarified the contract row for foreign/missing tag parent to the
  collection-scoped `dependency_missing` outcome.

## Final check at dcc30b38

**PASS — no remaining hard violations or regressions.** Remaining notes are
judgement-only: hard-coded nil UUID in `overlay.ts`, duplicated savepoint
blocks, and parallel dependency/current-record construction helpers.
