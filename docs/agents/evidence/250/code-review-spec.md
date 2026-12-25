# Code review — Spec axis (#250)

## Scope

- Fixed comparison base: `fa908dc9` (`origin/main`, after #252).
- Initial implementation commit: `5ff6cd0a`, reviewed via
  `git diff fa908dc9...5ff6cd0a`.
- Fix commit: `32410528`, re-reviewed via `git diff fa908dc9...32410528`.
- Final UI/test commit: `e5af047e`, final check at HEAD `e5af047e`.

Spec sources: issue #250 scope and acceptance criteria, map #240 decisions, ADR
0024, `docs/offline-pwa-v1.md` (Offline writes, operation matrix, command format
and results, observable checks), `docs/contracts/offline-write-v1.examples.json`
and `GLOSSARY.md`.

## Initial review result (5ff6cd0a)

### Missing or partial

1. **Conflict resolution for `entity.createFromTemplate` was only partial.**
   Contract: *"user compares template, chooses/overrides explicitly and resends
   new command, or discards"* (`offline-pwa-v1.md`,
   `entity.createFromTemplate`). The server correctly returned
   `precondition_conflict` / `template_changed`, and `template.update` could be
   resubmitted, but the review flow could not resubmit
   `entity.createFromTemplate`: `editableOperationFields` returned `[]` for
   creates and `buildResubmissionDraft` rejected everything outside
   `UPDATE_TYPES` / `entity.move`.
2. **"Удаление поля, типа или метки обрабатывается явно"** was covered for
   fields and missing/foreign tags/types, but type deletion itself depends on
   the unmerged #248 work; only the adapter seam staged in tests verified local
   tag/type dependencies.

### Scope creep

No material scope creep. Online fixes in `repo_entities.go`,
`repo_entity_templates.go` and `v1_ctrl_entity_templates.go` (persisting
number/boolean/time field values, clearing default-template references on
delete) directly support standard online creation from a template and template
delete semantics.

### Implemented but wrong

1. **Local `template.delete` left entity-type references dangling.** Contract:
   `template.delete` *"clears entity-type default references per REST; returns
   removed template and updated referencing entity types with versions"*. The
   server handler did this, but the client local effect only removed the
   template, so entity types pointed at a missing template until acceptance (or
   permanently if conflicted/discarded).
2. **Fallback type selection differed between client draft and server.**
   `buildCreateEntityFromTemplateDraft` picked the first non-location type from
   snapshot order when `entityTypeId` was absent, while the server resolved the
   collection default item type via `resolveDefaultEntityTypeWithClient`.

## Resolution (32410528)

1. `entity.createFromTemplate` is now resubmittable: `editableOperationFields`
   exposes `name`, `description`, `notes`, `quantity`, `parentId`,
   `entityTypeId`; `buildResubmissionDraft` rebuilds against the current
   authoritative template from conflict `result.current.templates` (falling
   back to snapshot), refreshes `templateVersion`/`templateBasis`/values/local
   entity and copies fields with fresh IDs. Unit tests and a client integration
   test cover compare/resubmit/send with the new basis.
2. Local `template.delete` overlay clears `entityType.defaultTemplateId`
   immediately; unit test covers it.
3. `buildCreateEntityFromTemplateDraft` requires an explicit `entityTypeId`
   instead of guessing from snapshot order (the modal always selects one),
   removing divergence from the server's creation-order default.
4. Foreign template/field ID collisions have explicit repository tests and
   report the conflicting field ID; missing type/tag/template and
   template-changed tests cover explicit refusals. #248 remains unmerged by
   plan; the test adapter verifies local type/tag dependencies, and backend
   missing-type/tag tests verify explicit refusal once a dependency disappears.

## Final re-reviews

- Spec re-review at `32410528`: **PASS** — no remaining missing/partial
  requirement, no acceptance-affecting scope creep or wrong behavior. Minor
  note: `use-template-writes.ts` now fails closed on availability-check errors
  and uses exported `supportsOnlineFallback`; matches the shared write
  interface and is safe.
- Final check at `e5af047e` (only open-dialog reference-store refreshes and
  Playwright tag-selection stabilization): **PASS** — no new #250 acceptance
  gap; conclusions unchanged.
