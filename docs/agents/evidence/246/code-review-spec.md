# Spec review — Issue #246 (offline item and location forms)

Comparison base: `d4e3adb3` (main)
Head: `e06fcb8f feat(offline): enable offline first item and location forms (#246)`
Reviewed diff: `git diff d4e3adb3...HEAD`

Verdict: **FINDINGS** (not PASS)

The main flow is implemented and the added Playwright scenario covers the two
acceptance paths (offline create/edit, restart, lost response, old/hidden copy
read-only, ordinary online form). However, two direct REST paths remain
reachable from the covered forms in a write-prepared collection, and two
correctness issues affect the duplicate/conflict and asset-ID guarantees.

---

## (a) Missing or partial requirements

### A1. Inline tag creation in item/location forms still calls REST directly in a write-prepared collection

- Files: `frontend/components/Tag/Selector.vue:140-172` (existing component,
  used unchanged in `CreateModal.vue`, item edit and location edit), called
  from the three forms covered by #246.
- `TagSelector.createAndAdd()` calls `api.tags.create(...)` directly. In a
  visible write-prepared collection, `isReadOnly` is false, so the request
  guard in `useUserApi` does not block it. When online, one click sends a
  direct `POST /api/v1/tags` instead of a `tag.create` command in the queue;
  when offline, it makes a failing network request and creates no local tag.
- Spec lines:
  - `docs/offline-pwa-v1.md`: «Supported edits in a write-prepared collection
    use a persisted command with a stable `commandId`, immutable content and
    atomic preconditions.» (`ADR 0024` decision 2 has the same rule.)
  - `docs/offline-pwa-v1.md`: «Direct API writes from a prepared collection
    are routed through the command path when the action is in the [operation
    matrix](#closed-operation-matrix), so one click cannot produce both a
    REST request and a command.»
  - Operation matrix: `tag.create | POST /api/v1/tags; tag create
    modal/selector inline create | ...`
  - Review brief: «Use write-interface #245 and local view; no direct REST
    bypassing queue in prepared collection.»
- Scope note: full tag offline editing belongs to #248, so for #246 the
  prepared-copy form should at least hide/disable the inline «Create tag»
  option (or route it through the write interface) instead of exposing a raw
  REST write.

### A2. Template selection/creation in `CreateModal` is only partially offline and uses the wrong command path

- Files: `frontend/components/Template/Selector.vue:105-113`,
  `frontend/components/Entity/CreateModal.vue:335-352, 482-520, 709-736`,
  `frontend/lib/offline/entity-forms.ts:671-694`.
- `TemplateSelector` still loads templates with `api.templates.getAll()`
  (REST). In an offline prepared copy the selector opens an empty list and
  triggers a request instead of reading `snapshot.templates`.
- `loadTemplate()` reads the local snapshot only after a template was chosen,
  but the only offline trigger is `restoreLastTemplate()` from
  `localStorage`. That path pre-fills defaults and then queues an ordinary
  `entity.create`; the closed matrix requires `entity.createFromTemplate`
  with `templateBasis`:
  - `docs/offline-pwa-v1.md`: «`entity.createFromTemplate` | ... | Creates
    entity with client `entityId` from template values and user overrides;
    payload includes `templateBasis` (exact template fields/defaults/location/
    tags/version the user took at creation time) and final overrides ...»
  - `docs/offline-pwa-v1.md`: «Every collection-content change in #240's
    scope has exactly one command type below.»
  - Map #240: «Предметы, места хранения, метки, вложения, типы, шаблоны
    (включая создание предмета из шаблона) ...» (task #250 owns this flow).
- The form still opens offline, so this does not break the main acceptance
  path, but template behavior in a prepared copy is inconsistent with the
  contract and incomplete until #250.

### A3. Search results do not react to local-view changes while the search screen is open

- Files: `frontend/composables/use-offline-view-version.ts`,
  `frontend/pages/search.vue`.
- Only item detail, location detail and the locations tree subscribe to
  `useOfflineViewVersion()`. `search.vue` runs `search()` on route query
  changes and initial load, but never watches the local-view version. After a
  local create/edit or a server confirmation changes a record while `/search`
  is already mounted (for example reconnect while search is open), results are
  stale until the query changes or the page is reloaded.
- Spec line (issue #246 acceptance): «Созданный предмет сразу доступен по
  ссылке UUID, в поиске и в дереве; подтверждённый инвентарный номер
  появляется после отправки.»
- Contract also says: «A new record uses the client-generated UUID from the
  moment it is saved and is immediately reachable by `/item/{id}` or
  `/location/{id}` and in local search/tree.»
- A freshly opened search page shows the record (the E2E navigates after
  creation), so this is a partial reactivity gap rather than a broken initial
  result.

---

## (b) Behavior not asked for (scope creep)

### B1. Offline template restore/apply was added inside #246

- Files: `frontend/lib/offline/entity-forms.ts` (`snapshotTemplateForCreateModal`),
  `frontend/components/Entity/CreateModal.vue` (`loadTemplate` local branch,
  offline template restoration).
- Map #240 assigns templates, including creating an item from a template, to
  #250. #246 scopes itself to `CreateModal.vue`, basic item/location editors
  and necessary direct routes, and to preparing hooks for #253/#254 («Не
  брать дополнительные действия карточки, списков и вложений» / «Подготовить
  точки подключения для вложений ... и дополнительных действий ..., чтобы
  задачи не переписывали одни и те же формы»).
- Supporting attachment components (`CreateAttachments.vue`,
  `EditAttachments.vue`) and the move draft/notice hooks are in scope and
  correctly marked for #254/#253. The template command/creation work is not;
  and it currently implements the wrong command type (see A2).

---

## (c) Requirements that look implemented but where the implementation is wrong

### C1. Every earlier operation on the same entity becomes a dependency, blocking independent edits after a conflict

- File: `frontend/lib/offline/entity-forms.ts:620-664`
  (`collectEntityDependencyCommandIds`).
- `matchesEntity = entityId !== null && operationEntity === entityId` matches
  any non-accepted operation on the same entity, regardless of operation type
  or fields touched. Both edit pages pass `entityId`, so a second edit of a
  different field on the same record is queued with `dependsOn` the first
  edit. If the first command is `conflict` or `requires_review`,
  `checkWriteAvailability` returns `dependency_blocked` for the second
  independent edit.
- Spec lines:
  - `docs/offline-pwa-v1.md`: «A conflict or requires-review operation blocks
    its dependants (paused with dependency reason or problem display) but does
    not block independent operations or other collections.»
  - `ADR 0024` decision 2: «Independent fields merge; a changed field, missing
    record/dependency, cycle or rule violation returns a conflict with current
    authoritative values and no partial write for that command.»
- The added `docs/offline-pwa-client.md` text says «earlier operations on the
  same record», but the normative contract only requires dependency when the
  later command needs a locally created record/field or a bound value. Edits
  to different fields of a known record should merge independently, not be
  serialized behind a conflicting sibling.

### C2. Edit baseline capture can send a stale/empty `assetId` after a local create is confirmed while the form stays open

- Files: `frontend/pages/item/[id]/index/edit.vue:59-78, 139-209`,
  `frontend/pages/location/[id]/index/edit.vue:58-77, 116-186`.
- `captureWriteBaseline()` reads `view.snapshot` (confirmed results plus local
  overlays) and `buildEntityUpdateDraft()` compares the form's `item.value`
  against that baseline, including `assetId`. The edit form is populated once
  from `reader.items.get()` and is not refreshed when a confirmed
  `entity.create` result supplies the server-assigned `assetId`.
- Concrete sequence: create an item offline (`assetId: ""`), open its edit
  form (baseline captured with `""`), reconnect so the `entity.create` is
  accepted and receives e.g. `000-001`, save one field (so
  `captureWriteBaseline()` now reads the confirmed result with `000-001`),
  then save again from the same still-open form whose `item.value.assetId` is
  still `""`. The second `entity.update` includes
  `set.assetId = ""` with `expected.assetId = "000-001"`, which the server
  rejects as an invalid asset ID (or would attempt to clear a server-assigned
  number).
- Spec lines:
  - `docs/offline-pwa-v1.md`: «The server assigns an automatic asset ID, so a
    local new record shows that inventory number is pending server assignment
    until a confirmed result contains the final `assetId`.»
  - `docs/offline-pwa-v1.md`: «The client stores the result, its accepted
    status and those records in one IndexedDB transaction, replacing the
    optimistic local values for that operation atomically with the
    authoritative values (including server-assigned `assetId`, IDs and derived
    values)». The edit form does not apply that authoritative value back to
    the mounted form.
  - Issue #246 acceptance: «подтверждённый инвентарный номер появляется после
    отправки».
- Suggested bound: compare/diff against the rendered form's own baseline (or
  refresh the form from the local view when accepted results arrive) and never
  send `assetId` as an edit when the form never changed it.

### C3. Placement/type controls are only visually disabled; `syncChildEntityLocations` can be toggled but is silently dropped

- Files: `frontend/pages/item/[id]/index/edit.vue:595-640, 154-170`,
  `frontend/pages/location/[id]/index/edit.vue:359-387`.
- The selectors/switches are wrapped in `pointer-events-none opacity-60` and
  `aria-disabled`, but the underlying controls remain focusable and operable
  by keyboard/screen reader. `placementChangedFromBaseline()` checks
  `parentId`, `locationId` and `entityTypeId` only, while
  `buildEntityUpdateDraft` excludes `syncChildEntityLocations`. Toggling the
  switch via keyboard calls `syncChildEntityLocations()`, which warns, but the
  switch model has already flipped; it is neither saved nor reset.
- Spec line: the issue asks to «Подготовить точки подключения ... чтобы задачи
  не переписывали одни и те же формы»; controls deferred to #253 should be
  actually disabled (`disabled`/readonly or bound to the blocked state), not
  left in an editable-but-unsaved state.

---

## Passing checks observed

- `CreateModal`, item edit and location edit save through
  `useEntityWrite`/`submitCollectionWrite`/`saveOperation`; no direct REST
  entity write in the prepared path.
- Local save, pause, accepted, conflict, review and error states are exposed
  through `WriteStatus.vue` with the contract labels; the storage-failure E2E
  covers the error distinction.
- Attachment blocks are extracted with the requested
  `entity-create-attachments-slot` / `entity-edit-attachments-slot` markers
  and online attachment actions are hidden/guarded in prepared copies, leaving
  the #254 hooks intact.
- `buildEntityMoveDraft` and the placement notice leave a clear #253 hook.
- Old read-only and hidden copies are blocked by the existing guard and
  redirect; the ordinary online form still uses REST.
- New entity create/update payloads match the closed-matrix examples and the
  server handlers (addressed scalar `set`/`expected`, addressed tags, typed
  custom-field `set`/`remove` with expectations).
- The Playwright scenario on the real API covers offline location/item create,
  offline edit, page restart, dropped create response with retry, single
  server item, server-assigned asset ID display, search/tree availability, old
  and hidden copy read-only behavior, and the normal online REST form.

---

## Re-review after fixes (22654b1b)

Base/head for this section: `git diff d4e3adb3...HEAD` at `22654b1b` on top
of `e06fcb8f`. All findings below are re-checked against the current tree.

Current verdict: **FINDINGS** (one remaining correctness/merge issue; all six
prior findings are otherwise addressed).

### Prior findings — status

- **A1 (inline tag creation bypass) — fixed.** `TagSelector` now has
  `allowCreate` (default `true`) and both hides the inline «Create» entry
  (`if (props.allowCreate && ...)`) and guards `createAndAdd`. All three
  covered forms pass `:allow-create="!localWriteMode"`
  (`CreateModal.vue:189`, `item/[id]/index/edit.vue:579`,
  `location/[id]/index/edit.vue:307`). No direct tag-create REST path remains
  reachable in a prepared copy, while ordinary online forms keep the old
  behavior.

- **A2/B1 (template scope and command type) — fixed for #246.**
  `snapshotTemplateForCreateModal` and offline template lookup were removed;
  `TemplateSelector` is hidden in prepared copies (`!localWriteMode`);
  `restoreLastTemplate`, `handleTemplateSelected` and prepared-mode entity-type
  changes are guarded/skipped; prepared creation always builds a plain
  `entity.create` with no template fields/defaults/basis. Minor residual note
  (non-blocking): the modal open callback does not clear a `templateData`
  banner left from an earlier non-prepared dialog session, so that banner can
  still render in a prepared copy until reset, although no template values are
  applied to the local command.

- **C1 (dependency overreach) — fixed.** `collectEntityDependencyCommandIds`
  now adds dependencies for local creates and, via `entityEditsOverlap`, only
  for earlier edits that overlap the same scalar keys, tag add/remove IDs,
  custom-field IDs or placement keys. `useEntityEditWrite` passes
  `draftBase.localEffect`, and unit tests cover independent vs overlapping
  edits plus create dependencies. Independent scalar edits now send without a
  dependency on an unrelated conflicting edit, matching ADR 0024
  «Independent fields merge…» and the contract rule that a conflict «does not
  block independent operations».

- **C2 (stale assetId baseline) — fixed for scalars.** The shared
  `useEntityEditWrite` always recaptures the baseline before saving,
  `rebaseOfflineEntityScalars` applies confirmed authoritative scalar values
  (including `assetId`) only to untouched form fields, and
  `captureBaseline` runs on local-view changes through `useOfflineRefresh`.
  Both editors use `useEntityEditWrite`; unit test covers `assetId`/`name`.
  A related remaining gap for non-scalar state is recorded below.

- **A3 (search reactivity) — fixed.** `search.vue` uses `useOfflineRefresh`
  with `performSearch(false)` (no router push) guarded by
  `queryParamsInitialized`, `searchLocked` and non-online reader. Locations
  tree and detail pages share the same helper, so local create/edit and server
  confirmations refresh open screens.

- **C3 (disabled placement controls) — fixed.** `LocationSelector`,
  `ItemSelector` and `EntitySelector` accept `disabled`, all placement/type
  controls pass `localWriteMode`, the sync switch is `:disabled`, and guards
  prevent programmatic selection; edit pages include test ids and the E2E
  asserts the comboboxes/switch are disabled in a prepared copy. The
  `localWriteMode` guards on `onLocationChanged`, `maybeSyncWithParentLocation`
  and `syncChildEntityLocations` also prevent accidental state changes.

### Remaining finding

#### R1. Baseline rebase covers scalars only; open editors can still delete server-confirmed tags/custom fields they never showed

- Files: `frontend/composables/use-entity-write.ts:399-455, 461-500`
  (`useEntityEditWrite.captureBaseline`, `saveLocalEdit`),
  `frontend/lib/offline/entity-forms.ts:574-591, 693-736`.
- `captureBaseline()` runs on every local-view version change
  (`useOfflineRefresh`) and replaces `baseline.value` with the latest visible
  snapshot (`next`), then rebases only **scalars** onto `item.value` via
  `onScalarsRebased`. It does not rebase `tagIds` or `fields` into the mounted
  form.
- If the visible local view gains a tag or custom field while the edit form is
  open (for example another tab/device changes the item, or a foreground
  snapshot update confirms an independent change), `baseline` now contains the
  new tag/field while `item.value.tagIds` / `item.value.fields` still contain
  the old form values. On the next save,
  `buildEntityUpdateDraft(id, currentBaseline, formValues)` computes
  `tags.remove` for the newly added tag and `fields.remove` for the newly
  added custom field, even though the user never edited/removed them. The
  command then removes another actor's independent change instead of merging
  or surfacing a conflict.
- Spec lines:
  - `ADR 0024` decision 2: «Independent fields merge; a changed field, missing
    record/dependency, cycle or rule violation returns a conflict with current
    authoritative values and no partial write for that command.»
  - `docs/offline-pwa-v1.md`: «A foreground snapshot update may publish a
    newer confirmed base while operations are queued…» and «any newer local
    operation still pending on the same record is re-applied on top, so
    confirming an older command never deletes a newer local edit.»
  - Issue #246: «редактировать базовые поля из локальных данных» in a
    prepared collection that must merge independent changes without losing
    them.
- Suggested fix: rebase `tagIds` and `fields` alongside scalars (add
  server-confirmed tags/fields that the form has not touched, or keep the
  form's diff base separate from the snapshot merge base), and extend the
  unit test beyond scalars to cover tags and custom fields.

### Other checks

- The follow-up's shared `createUuid` helper and `ownerId`/staging ID change
  are mechanically safe (RFC 4122 fallback using `crypto.getRandomValues`,
  with an error when secure randomness is unavailable).
- No other direct REST mutations are reachable in the #246 prepared forms:
  remaining `api.items.update`/attachments calls are behind the ordinary
  non-prepared REST branch or the prepared byte/upload guards.

---

## Re-review after R1 fix (1c25b651)

Base/head for this section: `git diff d4e3adb3...HEAD` at `1c25b651` on top
of `22654b1b`.

Current verdict: **PASS**

### R1 verification

- **`rebaseOfflineEntityTags`** in `frontend/lib/offline/entity-forms.ts`:
  starts from authoritative `next.tagIds`, appends user tag additions that
  were not in `previous`, and removes tags the user removed from `current`.
  Untouched tags adopt authoritative additions/removals; independent user
  additions and removals are preserved. Returns `null` when the merged result
  is set-equal to the mounted form so no needless update is applied.
- **`rebaseOfflineEntityFields`** in `entity-forms.ts`: preserves user-added
  fields (`!previousById`), adopts authoritative updates/removals for fields
  equal to `previous`, keeps user-edited fields, preserves user removals by
  never re-adding a `next` field that existed in `previous` and was removed
  from `current`, and appends genuinely new authoritative fields from `next`.
  Newly added authoritative fields are therefore present in the mounted form
  and are not turned into `fields.remove` on the next save.
- **`captureBaseline`** in `frontend/composables/use-entity-write.ts` now
  invokes all three rebases (`rebaseOfflineEntityScalars`,
  `rebaseOfflineEntityTags`, `rebaseOfflineEntityFields`) whenever a previous
  and next baseline exist, and dispatches `onScalarsRebased`,
  `onTagsRebased` and `onFieldsNormalized`.
- **Both edit pages** (`item/[id]/index/edit.vue`,
  `location/[id]/index/edit.vue`) wire `onTagsRebased` to update
  `item.value.tagIds` and keep the existing `onFieldsNormalized` update of
  `item.value.fields`, alongside scalar rebasing.
- **Unit tests** (`frontend/lib/offline/entity-forms.test.ts`) cover
  authoritative tag adoption with user addition preservation, untouched
  custom-field update/adoption with a newly appended authoritative field, and
  user-edited field preservation. Ran `pnpm vitest run
  lib/offline/entity-forms.test.ts`: 14 tests passed.
- Non-blocking test note: the unit tests do not explicitly assert a user tag
  removal or an untouched field removal, though both paths are implemented in
  the loops above and maintain the required merge semantics.

No remaining #246/ADR 0024/offline-pwa-v1 spec violations found in the review
scope.
