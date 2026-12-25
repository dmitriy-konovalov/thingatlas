# Standards review — issue #246 (offline item/location forms)

- Comparison base: `d4e3adb3` (main)
- Reviewed commit: `e06fcb8f feat(offline): enable offline first item and location forms (#246)`
- Diff: `git diff d4e3adb3...HEAD` (19 files, +3603 / -760)
- Standards applied: `AGENTS.md`, `CONTRIBUTING.md`, `.github/instructions/frontend.instructions.md`, `docs/agents/domain.md`, `docs/agents/issue-tracker.md`, `docs/adr/0022-offline-collection-copies.md`, `docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-v1.md`, `docs/offline-pwa-client.md`, plus the smell baseline.
- No source files were edited during this review.

## Verdict

**FINDINGS** — one documented-contract violation (non-UUID fallback identifiers used for offline command/record/field ids) and several judgement-call baseline smells (mostly duplicated logic between the shared module, the edit pages, and the modal).

No backend files, API contracts or Ent schemas are touched, so the backend instructions and `task generate` rule do not apply.

## Standards that pass

- **English identifiers/comments** (`AGENTS.md`, "Use English for code identifiers and comments in source files"): all new identifiers and comments are English; Russian text appears only in `frontend/localization/*.json` and as expected UI literals in the Playwright test.
- **Explicit component imports and `<script setup lang="ts">`** (`.github/instructions/frontend.instructions.md`): `WriteStatus.vue`, `CreateAttachments.vue`, `EditAttachments.vue`, `CreateModal.vue`, the detail pages and edit pages import components explicitly; no implicit component scan is relied on.
- **API transport** (same file): new reads go through `useCollectionReader()`/`useUserApi()`; offline writes go through `submitCollectionWrite`/`useEntityWrite`; no direct `fetch` was added outside the already-exempt offline transports.
- **User-facing strings** (same file): new strings live in `frontend/localization/en.json` and `ru.json` (the repository's existing localization directory, despite the instruction's stale `locales/` path).
- **Tests** (`AGENTS.md` rule 3, `CONTRIBUTING.md`): new unit tests in `entity-forms.test.ts` and Playwright coverage in `offline-pwa-forms.browser.spec.ts`; `docs/offline-pwa-client.md` is updated for the observable client behavior.
- **Focused change** (`CONTRIBUTING.md`): attachment extraction and the Taskfile offline-epoch setup are tied to the offline-form write path and its browser tests; no unrelated refactors observed.
- **Glossary/ADR terminology** (`docs/agents/domain.md`): uses `entity`, `location`, `offline collection copy`, `write-prepared`, `commandId`, pending local state consistently; no ADR conflict found.
- `git diff --check` is clean; no whitespace errors.

## Hard violations (documented standards/contracts)

### 1. Non-UUID fallback for client-generated IDs violates offline contract v1 / ADR 0024

**Files/lines**

- `frontend/lib/offline/entity-forms.ts:98-104` (`defaultCreateId`), used for `commandId`, newly assigned custom-field `id`s, and local record IDs.
- `frontend/components/Entity/CreateModal.vue:664-670` (`createEntityId`), used as the `entityId` for `entity.create`.
- `frontend/pages/item/[id]/index/edit.vue:127-133` (`newFieldId`), passed as `createId` to `buildEntityUpdateDraft`.
- `frontend/pages/location/[id]/index/edit.vue:115-121` (`newFieldId`), same.

All four functions fall back to a non-UUID value when `crypto.randomUUID` is unavailable:

```ts
function defaultCreateId(): string {
  const cryptoApi = globalThis.crypto;
  if (cryptoApi && typeof cryptoApi.randomUUID === "function") {
    return cryptoApi.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}
```

`crypto.randomUUID` is unavailable in non-secure contexts (e.g. plain HTTP self-hosted origins), so this is a real path, not just a test concern.

**Rule cited**

- `docs/offline-pwa-v1.md` (normative contract; "Where this document says 'must', an implementation that does not satisfy it is not conforming"):
  - "A new record uses the client-generated UUID from the moment it is saved" (§ Saving a local change is atomic, around line 809).
  - "`commandId` is a client-generated UUID chosen once when the user saves the change" (around line 894).
  - "New records and new custom fields use client-generated UUIDs in `payload`" (around line 907).
- `docs/adr/0024-offline-write-queue.md`, decision 1: "Local records use client-generated UUIDs; the server assigns auto-numbered asset IDs."

**Notes**

- The repository already has a portable RFC 4122 v4 generator (`generateUuid()` in `frontend/lib/api/idempotency.ts`, used by exported `createIdempotencyKey()`), so the fix does not need a new algorithm. Fix: export/reuse one shared UUID helper and use it in all four places. (`frontend/lib/offline/client.ts:208` has the same fallback, but only for `ownerId`/`stagingId`; that file predates this diff, though aligning it would remove the remaining copy.)

## Judgement-call baseline smells

### 2. Duplicated Code — UUID generation copied four times in this diff

**Files**: `entity-forms.ts:98`, `CreateModal.vue:664`, `item/[id]/index/edit.vue:127`, `location/[id]/index/edit.vue:115`.

The exact ten-line generator (`crypto.randomUUID` check + `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`) appears four times in newly added code (and once pre-existing in `client.ts:208`). Extract one exported `randomUuid()` helper in `frontend/lib/offline` (or reuse the portable generator in `idempotency.ts`) and call it from all four sites. This also resolves finding 1.

### 3. Duplicated Code — baseline loading and local-save controller copied between item and location edit pages

**Files**:
- `frontend/pages/item/[id]/index/edit.vue:64-220` (`captureWriteBaseline`, `placementChangedFromBaseline`, `saveItemLocally`)
- `frontend/pages/location/[id]/index/edit.vue:60-199` (`captureWriteBaseline`, `placementChangedFromBaseline`, `saveLocationLocally`)

The two pages carry near-identical copies of the whole baseline/save flow, differing only in the route id variable, the error toast key, and the location-conversion guard. Quoted shape from item edit:

```ts
async function captureWriteBaseline(): Promise<void> {
  if (!localWriteMode.value) { writeBaseline.value = null; return; }
  const client = entityWrite.offline.getClient();
  const collectionId = entityWrite.collectionId.value;
  if (!client || !collectionId) { writeBaseline.value = null; return; }
  const view = await client.getLocalView(collectionId).catch(() => null);
  const entity = view?.snapshot?.entities.find(entry => entry.id === itemId.value);
  writeBaseline.value = entity ? (structuredClone(entity) as unknown as OfflineWriteEntity) : null;
}
```

and both then repeat the same sequence: normalize fields → get local view → collect dependency IDs with baseline tags → `buildEntityUpdateDraft` → `markNoChanges` on null → `saveDraft` → require `queued` → toast → recapture baseline → optional `navigateTo`.

Extract this shared write flow into `useEntityWrite` or a small `entity-forms` helper (e.g. `saveEntityEditLocally(base, values, options)`), leaving each page with only its page-specific guards and redirect. This is the largest duplication in the diff (~150 lines of parallel logic).

### 4. Duplicated Code — record lookup from local effect implemented twice, with divergent semantics

**Files**:
- `frontend/lib/offline/entity-forms.ts:574-588` (`operationEntityId`, checks `effect.kind === "entity.duplicate"` before reading `newEntityId`)
- `frontend/composables/use-entity-write.ts:94-106` (`entityIdOfOperation`, reads `effect.newEntityId` without the kind check)

```ts
// entity-forms.ts
if (effect.kind === "entity.duplicate") {
  if (typeof effect.newEntityId === "string" && effect.newEntityId.length > 0) {
    return effect.newEntityId;
  }
}

// use-entity-write.ts
if (typeof effect.newEntityId === "string" && effect.newEntityId.length > 0) {
  return effect.newEntityId;
}
```

The same local-effect shape walk is implemented twice with different guards, so a duplicated operation with/without `kind` can be classified differently by dependency collection and by detail-page write status. Export one helper from `entity-forms.ts`/`write-queue.ts` and call it from both. (Judgement call: duplicated shape; the divergence is worth fixing either way.)

### 5. Repeated Switches — `EntityWritePhase` mappings spread across three files

**Files**:
- `frontend/composables/use-entity-write.ts:36-60` (`statusLabelKey` switch over `phase`)
- `frontend/components/Entity/WriteStatus.vue:60-74` (`toneClass` switch over `phase`)
- `frontend/components/Entity/WriteStatus.vue:76-94` (`icon` switch over `phase`)
- `frontend/pages/item/[id]/index.vue:268` (`["local", "paused", "conflict", "requires_review"].includes(writeStatus.value.phase)`)

The closed `EntityWritePhase` union is re-enumerated in four places, and adding a phase forces edits to the composable, the component twice, and the detail page. A single `Record<EntityWritePhase, { labelKey: string; toneClass: string; icon: ...; active?: boolean }>` map (or a shared phase metadata table) would keep the phase contract in one module. Judgement call; tooling will not catch additions missed in one switch because each switch has a `default`.

### 6. Duplicated Code / inconsistent status selection — `refreshTrackedStatus` repeats the same precedence cascade

**File**: `frontend/composables/use-entity-write.ts:171-212`

```ts
if (operations.some(operation => operation.status === "requires_review")) {
  const operation = operations.find(entry => entry.status === "requires_review")!;
  status.value = statusFromOperation(operation);
  return;
}
if (operations.some(operation => operation.status === "conflict")) { ... }
if (operations.some(operation => operation.status === "pending")) { ... }
if (operations.some(operation => operation.status === "paused")) { ... }
const accepted = operations[operations.length - 1]!;
status.value = statusFromOperation(accepted);
```

The same four-priority cascade is written out by hand, and `useEntityWriteStatus` (`use-entity-write.ts:392-401`) selects status with a different rule (latest by `sequence`), so the form banner and the detail-page banner can disagree about which operation is "the" status. Replace the cascade with a prioritized status list / one shared `resolveWriteStatus(operations)` function. Judgement call (baseline: Duplicated Code / Repeated Switch-like cascade).

### 7. Speculative Generality — `buildEntityMoveDraft` and move/type hooks are unused in production

**Files**:
- `frontend/lib/offline/entity-forms.ts:520-572` (`buildEntityMoveDraft`)
- `frontend/composables/use-entity-write.ts:328-338` (returned `trackOperations`, `refreshTrackedStatus` exposed for future consumers)

`buildEntityMoveDraft` is exported and tested but has no production caller; the edit pages only emit a notice and comments pointing at #253:

```html
<!-- #253 placement/type hook: connect moves and type changes through buildEntityMoveDraft/useEntityWrite. -->
```

`docs/offline-pwa-client.md` documents this as an intentional hook for #253, so this is recorded rather than accidental. Still, under the baseline it is an abstraction added before the caller exists; if #253 is not landing in the same release window, consider deferring it with the caller. Judgement call, low priority (documented rationale).

### 8. Duplicated refresh wiring — same `watch(viewVersion, refresh)` shape repeated on three screens

**Files**:
- `frontend/pages/item/[id]/index.vue:126-130`
- `frontend/pages/location/[id]/index/index.vue:98-102`
- `frontend/pages/locations.vue:45-49`

All three add:

```ts
watch(viewVersion, () => {
  if (reader.getMode() !== "online") {
    void refresh…();
  }
});
```

The condition differs slightly (`!== "online"` vs `=== "local"`), and it is repeated per screen because each page holds its own refresh callback. This is small, but it is the same shape copied into every reader-backed screen; consider a `useOfflineRefresh(refresh, modePredicate)` helper in `use-offline-view-version.ts` when the next screen adopts it. Judgement call, low priority.

## Per-file checklist

| File | Hard violation | Baseline smell |
| --- | --- | --- |
| `frontend/lib/offline/entity-forms.ts` | #1 non-UUID fallback (`defaultCreateId`) | #2 duplicated UUID generator; #4 duplicated `operationEntityId`; #7 unused `buildEntityMoveDraft` |
| `frontend/components/Entity/CreateModal.vue` | #1 non-UUID fallback (`createEntityId`) | #2 duplicated UUID generator |
| `frontend/pages/item/[id]/index/edit.vue` | #1 non-UUID fallback (`newFieldId`) | #2 duplicated UUID generator; #3 duplicated baseline/save flow |
| `frontend/pages/location/[id]/index/edit.vue` | #1 non-UUID fallback (`newFieldId`) | #2 duplicated UUID generator; #3 duplicated baseline/save flow |
| `frontend/composables/use-entity-write.ts` | — | #4 duplicated entity-id walk; #5 phase mapping; #6 status cascade / divergent selection; #7 extra reusability exports |
| `frontend/components/Entity/WriteStatus.vue` | — | #5 two `phase` switches |
| `frontend/composables/use-offline-view-version.ts` | — | #8 refresh wiring pattern (with pages) |
| `frontend/pages/item/[id]/index.vue` | — | #5 magic phase list (`asset_pending` condition); #8 |
| `frontend/pages/location/[id]/index/index.vue` | — | #8 |
| `frontend/pages/locations.vue` | — | #8 |
| `frontend/components/Entity/CreateAttachments.vue` | — | none |
| `frontend/components/Entity/EditAttachments.vue` | — | note: inherited wrong toast key (`items.toast.failed_delete_attachment` in `updateAttachment`, line 388) moved verbatim from old pages; not introduced by this diff, but worth fixing while the component is extracted. Judgement call / cleanup. |
| `frontend/lib/offline/index.ts` | — | none |
| `frontend/test/e2e/offline-pwa-forms.browser.spec.ts` | — | none (Russian literals expected with `locale: "ru-RU"`) |
| `frontend/lib/offline/entity-forms.test.ts` | — | none |
| `frontend/localization/en.json`, `ru.json` | — | none |
| `Taskfile.yml` | — | none (epoch file setup needed for offline-write e2e) |
| `docs/offline-pwa-client.md` | — | none |

## Verification notes

- This review is static; no source changes were made and test commands were not re-run.
- No tooling-enforced issues (formatting, lint, TypeScript) were investigated beyond `git diff --check` and source inspection, per scope.

---

## Re-review after fixes (22654b1b)

Follow-up commit reviewed: `22654b1b fix(offline): address #246 review findings`, on top of `e06fcb8f`, still compared against base `d4e3adb3`. No source files were edited during this re-review.

### Current verdict

**PASS** — all prior hard findings and blocking baseline smells are addressed. No documented-standard violations or tooling-independent regressions were found in the follow-up diff. Two minor, non-blocking judgement-call observations remain (below).

### Prior findings verification

| Prior finding | Status | Evidence in current tree |
| --- | --- | --- |
| **#1 Hard: non-UUID fallback for client IDs** | **Fixed** | `createUuid()` is exported from `frontend/lib/api/idempotency.ts:46` and uses `crypto.randomUUID()` with an RFC 4122 `getRandomValues()` fallback (throws if secure randomness is unavailable). Reused via `defaultCreateId`/`createEntityId`/`createUuid` in `entity-forms.ts:101`, `CreateModal.vue:842`, `item/[id]/index/edit.vue:390`, `location/[id]/index/edit.vue:234`, and `client.ts:269,617`. No `Math.random()` UUID fallback remains in new code. Contract cites (`docs/offline-pwa-v1.md` lines ~809/894/907; ADR 0024 decision 1) are now satisfied. |
| **#2 Smell: duplicated UUID generator** | **Fixed** | One shared `createUuid` implementation; `idempotency.ts`, `entity-forms.ts`, `CreateModal.vue`, both edit pages, and `client.ts` all route through it. |
| **#3 Smell: duplicated baseline/save flow** | **Fixed** | `useEntityEditWrite` in `use-entity-write.ts:415-530` owns baseline capture, rebasing, field normalization, draft/dependency building, save, status toast and redirect. Both edit pages call it (`item/edit.vue:71`, `location/edit.vue:61`) and no longer implement local draft/dependency/save logic. |
| **#4 Smell: duplicated effect-id lookup** | **Fixed** | Single `offlineOperationEntityId` in `entity-forms.ts:595`, exported through `index.ts:268`, used by dependency collection (`entity-forms.ts:716`) and `useEntityWriteStatus` (`use-entity-write.ts:565`). Divergent duplicate removed. |
| **#5 Smell: repeated phase switches** | **Fixed** | `ENTITY_WRITE_PHASE_META` in `use-entity-write.ts:48` drives labels, tone, icon and `unconfirmed`. `WriteStatus.vue` now looks up metadata and maps only `tone`/`icon` enums; `item/[id]/index.vue:266` uses `isUnconfirmedEntityWritePhase` instead of a magic phase array. |
| **#6 Smell: status cascade divergence** | **Fixed** | `resolveEntityWriteStatus` (`use-entity-write.ts:169`) applies one precedence (`requires_review > conflict > pending > paused > accepted`, latest sequence tie-break) and is used by both form tracking (`:261`) and detail status (`:584`). |
| **#7 Smell: move hook** | **Accepted / documented intentional hook** | `buildEntityMoveDraft` remains for #253, as before; `docs/offline-pwa-client.md` records the intentional hook. Not a blocking issue. |
| **#8 Smell: repeated refresh wiring** | **Fixed** | `useOfflineRefresh` in `use-offline-view-version.ts:23` now shared by item detail, location detail, locations tree, search (`search.vue:442`) and the shared edit controller. |
| **EditAttachments wrong toast key** | **Fixed** | `EditAttachments.vue:388` now uses `items.toast.failed_update_attachment`; key exists in `frontend/locales/en.json:738` and `frontend/locales/ru.json:667`. |

### Additional fixes in 22654b1b checked

- **Prepared copy template/inline-create scope**: `CreateModal.vue` hides the template selector in `localWriteMode` (`:18`), clears/ignores templates in `onEntityTypeChanged` (`:358-365`), guards `handleTemplateSelected`/`restoreLastTemplate` (`:423`, `:471`), and passes `:allow-create="!localWriteMode"` to `TagSelector` (`:189`). `TagSelector` adds `allowCreate` (default true) and guards both the create option and `createAndAdd` (`Tag/Selector.vue:158,174`). No unguarded REST-only template/tag-create path remains in the prepared flow.
- **Disabled selectors**: `Entity/Selector.vue`, `Item/Selector.vue` and `Location/Selector.vue` gain `disabled` props and guard selection/clear/initial-search; the edit pages pass them and remove the `pointer-events-none` workaround. Accessibility pattern improved; no new standards concern.
- **Search local refresh without router push**: `search.vue` splits `performSearch(syncRoute)` (`:340`); user-driven `search()` calls `performSearch(true)` and the shared local refresh calls `performSearch(false)` guarded by `queryParamsInitialized`/`!searchLocked`. No router mutation during background local refresh; behavior matches docs.
- **Docs updated**: `docs/offline-pwa-client.md:665-705` describes rebasing, shared `useEntityEditWrite`, shared phase/status tables, disabled placement controls, hidden template/tag-create scope and `useOfflineRefresh`. Matches code.
- **Tests extended**: unit tests cover overlap-only dependencies and scalar rebasing (`entity-forms.test.ts`); Playwright asserts disabled placement/type/sync controls in prepared copies.
- **Additional standards check**: no new non-English identifiers/comments, no unimported application components, no new unauthenticated/direct fetch, no backend/Ent/API-contract changes, and `git diff d4e3adb3...HEAD --check` remains clean.

### Residual non-blocking observations (judgement calls, do not block PASS)

1. **Small Duplicated Code — location placement check**: `location/[id]/index/edit.vue:54-59` still hand-writes the `parentId`/`entityTypeId` comparison instead of calling `entityPlacementChanged` from `entity-forms.ts:610` (used by the item edit page, `item/[id]/index/edit.vue:63-69`). Low priority cleanup; behavior is equivalent.
2. **Small duplicated option closures**: both edit pages still repeat the same `values`/`onScalarsRebased`/`onFieldsNormalized` option shape (~15 lines each) when invoking `useEntityEditWrite`. This is configuration, not duplicated save logic, and is acceptable; it could be folded into one helper if a third editor adopts the controller.

### Correction to initial review note

The initial review's note about `locales/` being a stale path was inaccurate: both directories are used. `frontend/locales/` is the primary locale bundle; `frontend/localization/` contains the override files imported by `frontend/plugins/i18n.ts` (`englishOverrides`/`russianOverrides`). The new `offline.entity_form` strings correctly live in the override files, and the existing `items.toast.failed_update_attachment` key lives in the primary locale files.

---

## Final check (1c25b651)

Incremental diff reviewed: `git diff 22654b1b..1c25b651` (`fix(offline): rebase tags and custom fields in open forms (#246)`). No source files edited.

### Current verdict

**PASS**

### Review notes

- No documented-standard violations found. The incremental diff touches only frontend modules and tests, uses English identifiers/comments, imports application modules explicitly, reuses existing `localEffectField`/`fieldRecordsEqual`/`uniqueStrings` helpers, and `git diff --check` is clean.
- New pure helpers `rebaseOfflineEntityTags` and `rebaseOfflineEntityFields` (`entity-forms.ts:595-699`) are cohesive, reused through `index.ts` exports and `useEntityEditWrite` (`use-entity-write.ts:456-467`), and covered by focused unit tests in `entity-forms.test.ts:387-438`. This addresses the prior residual observation about repeated page option closures without introducing new baseline smells; both edit pages only add the small `onTagsRebased` callback alongside `onFieldsRebased`/`onScalarsRebased`.
- Baseline smells: none material. `rebaseOfflineEntityTags` calls the existing `uniqueStrings` and a small private `stringSetsEqual` helper; `rebaseOfflineEntityFields` reuses existing field comparison/normalization helpers. The `onFieldsNormalized` callback now also receives rebased fields, which matches its updated doc comment; optionally renaming it to `onFieldsRebased` would read more precisely, but this is a minor naming preference, not a violation.
- Non-blocking documentation nit: `docs/offline-pwa-client.md` mentions rebasing "server-confirmed scalar values onto untouched form fields"; now tags and custom fields are also rebased. Updating that sentence in a follow-up is optional.
