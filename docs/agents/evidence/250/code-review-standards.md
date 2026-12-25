# Code review — Standards axis (#250)

## Scope

- Fixed comparison base: `fa908dc9` (`origin/main`, after #252).
- Initial implementation commit: `5ff6cd0a`, reviewed via
  `git diff fa908dc9...5ff6cd0a -- .` / `git diff fa908dc9...5ff6cd0a`.
- Fix commit: `32410528`, re-reviewed via `git diff fa908dc9...32410528`.
- Final UI/test commit: `e5af047e`, final check at HEAD `e5af047e`.

Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
`.github/instructions/frontend.instructions.md`,
`.github/instructions/backend-internal-data.instructions.md`,
`.github/instructions/backend-app-api-handlers.instructions.md`,
`frontend/localization/README.md`, `docs/agents/domain.md`,
`GLOSSARY.md`, ADR 0024 and `docs/offline-pwa-v1.md`. The review also
applied the Fowler smell baseline from the code-review skill.

## Initial review result (5ff6cd0a)

### Hard violations

1. **Unscoped collection reads/writes for template fields and template
   existence.** `backend/internal/data/repo/repo_offline_command_template.go`
   violated `.github/instructions/backend-internal-data.instructions.md`
   ("Scope collection-owned reads and writes to the authorized collection,
   using its own predicate or a relationship to a collection-owned record"):
   - `validateOfflineTemplateFieldIDs` queried
     `TemplateField.Query().Where(templatefield.IDIn(ids...))` without a
     group/template-owner predicate, and `TemplateField.UpdateOneID(field.ID)`
     had no group predicate.
   - `handleOfflineTemplateCreate` checked `EntityTemplate` existence by ID
     only, without `HasGroupWith(group.ID(gid))`, so a foreign template/field
     ID produced a conflict through an unscoped read.

No other documented-standard violations were found: identifiers/comments are
English, strings are in the localization overlay with symmetric en/ru keys and
consistent glossary terms, components use explicit imports and `useUserApi`
paths, and tests cover repo/API/Vitest/E2E entry points.

### Judgement-only smells

- **Duplicated Code** — `template-writes.ts` `contentPayload` and
  `snapshotTemplateRecord` repeat the 18-field template shape; the input and
  normalized interfaces repeat it again.
- **Duplicated Code / bypassed shared abstraction** — `use-template-writes.ts`
  `runQueuedOrOnline` reimplemented `supportsOnlineFallback` and the
  availability/fallback sequence from `write-interface.ts`, and swallowed
  `checkWriteAvailability` errors.
- **Speculative Generality** — `TemplateLocalReferenceAdapter` and test adapter
  plumbing; `templateWriteFailed` / `onlineResultFailed` were exported but
  unused.
- **Duplicated Code / Data Clumps** — template-field mapping is repeated across
  `Card.vue`, `CreateModal.vue`, `pages/template/[id].vue` and
  `normalizeFieldForApi`.
- **Repeated Switches** — `local-references.ts` repeats cascades on
  `LocalReferenceKind`.
- **Divergent Change / duplication across boundary** — time-field
  normalization repeats in the REST handler/repository and offline command
  handler; `repo_entities.go` silently ignores unparseable times.

## Resolution (32410528)

1. Template field queries, updates, deletes and template existence checks are
   now scoped by `HasGroupWith(group.ID(gid))` / template ownership; foreign
   IDs collide at the database constraint only and are returned as
   `record_id_conflict` from savepoints without aborting PostgreSQL
   transactions. Create/update field inserts wrapped in savepoints; the
   failing field ID is reported in the conflict.
2. Exported and reused `supportsOnlineFallback` from `write-interface.ts`;
   `use-template-writes.ts` now fails closed on availability-check exceptions
   instead of falling back to REST, and removed unused exports.
3. Added known reason localization keys (symmetric en/ru) for
   `dependency_blocked`, `not_write_prepared`, `write_basis_mismatch` and
   `transaction_failed`, and mapped unknown reasons to the existing `unknown`
   fallback.
4. Added foreign template/field ID collision repository tests; PostgreSQL
   savepoint behavior covered by `TestOfflineCommandTemplateFlowPostgres`.

## Final re-reviews

- Standards re-review at `32410528`: **PASS** — no hard violations remain; no
  new hard violations. Remaining judgement-only smells: template-basis→local
  entity construction duplicated between `template-writes.ts` and
  `queue-review.ts`; availability check still sequenced before
  `submitCollectionWrite` (which rechecks); manual reason-code list; a few
  double casts.
- Final check at `e5af047e` (only dialog reference-store refreshes and Playwright
  tag-selection stabilization added): **PASS** — no hard violations introduced.
  Only trivial judgement nit: `CreateModal.vue` imports `~~/stores/locations`
  while nearby files use `~/stores/locations`; not a documented rule.
