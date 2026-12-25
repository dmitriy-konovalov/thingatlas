# Code review — Spec axis (#248)

## Scope

- Fixed comparison base: `fa908dc9` (`main`, after #252).
- Initial implementation commit: `92b71dc8`, reviewed via
  `git diff fa908dc9...92b71dc8`.
- Spec sources: issue #248 acceptance criteria and scope, map #240 decisions,
  ADR 0024, `docs/offline-pwa-v1.md` (Offline writes, write-prepared snapshot,
  record versions, queue states, command results, closed operation matrix rows
  for `tag.create`/`tag.update`/`tag.delete`/`entityType.create`/`entityType.update`/`entityType.delete`
  and `entity.update` tag add/remove, atomic preconditions, named outcomes and
  observable checks), `docs/contracts/offline-write-v1.examples.json`, and
  `GLOSSARY.md`.

## Initial review result (92b71dc8)

### Missing or partial

- **Item-form integration and addressed item tag edits are absent.** Spec:
  «использовать ещё не отправленную метку или тип в форме предмета» and «Для
  списка меток предмета отправлять адресованные добавления/снятия, чтобы
  независимая правка не перезаписывалась целым списком». No production caller
  emits `entity.update` `tags.add/remove`; `ItemChangeDetails.vue` still calls
  `api.items.patch` with a whole `tagIds` list. The only item-side coverage is a
  hand-built draft in `reference-write-sync.test.ts`. There is consequently no
  pending tag/type dependency wiring for item commands, so «зависимый предмет
  отправляется после справочника» / «Независимое добавление другой метки
  сохраняется» are not exercised through any UI path.
- **Tag hierarchy dependencies on unsent parents are missing.** Spec:
  «Сохранить иерархию меток» and matrix `tag.create`: «`parentId` if non-null
  exists in collection; … dependency already accepted». `buildTagCreateDraft`
  emits no `dependsOn`; `pendingTagDependencies` only matches operations on the
  same tag, not a pending create of the chosen `parentId`. Creating a child
  under an offline-created parent tag sends it immediately and yields
  `dependency_missing`; same for `tag.update` moving under an unsent parent.

### Scope creep

- `collection-reader.ts` now resolves `defaultTemplate` objects from templates
  and `tag/[id].vue` fixes `updateData.color` initialization; neither is
  required by #248's tag/type CRUD acceptance.
- `repo_tags.go` replaces REST recursive-CTE depth/cycle queries with per-row
  repository queries, changing REST query cost/behavior beyond the offline
  command path (though needed for transaction reuse).

### Implemented but looks wrong

- **Local `tag.delete` overlay breaks the hierarchy until sync.** Spec matrix
  `tag.delete`: «detaches child tags to root per REST»; issue: «Сохранить
  иерархию меток». `overlay.ts` removes the tag and strips it from entities but
  leaves children's `parentId` pointing at the removed tag. The server result
  re-roots them, but locally deleted-tag children remain attached to a missing
  parent; the e2e mock also omits detached child records.
- **Deletes can build invalid commands when no version exists.**
  `buildTagDeleteDraft`/`buildEntityTypeDeleteDraft` omit `expectedVersion` if
  `current.version` is undefined, while handlers return
  `invalid_request`/`expectedVersion_required` rather than a contract conflict.
