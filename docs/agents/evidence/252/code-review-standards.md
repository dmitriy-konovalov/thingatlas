# Code review — Standards axis (#252)

## Scope

- Fixed comparison base: `ab0ab48c` (`origin/main`, after #245).
- Initial implementation commit: `5ae74995`, reviewed via
  `git diff ab0ab48c...5ae74995`.
- Fix commit: `94454274`, re-reviewed via `git diff ab0ab48c...94454274`.
- Final fix commit: `17b2685a`, final check at HEAD `17b2685a`.

Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
`.github/instructions/frontend.instructions.md`,
`frontend/localization/README.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
ADR 0024 and `docs/offline-pwa-v1.md`. The review also applied the Fowler
smell baseline from the code-review skill.

## Initial review result (5ae74995)

### Hard violations

1. **`generateCommandId()` fallback was not a UUID.** `frontend/lib/offline/queue-review.ts`
   returned `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
   when `crypto.randomUUID` was unavailable. This violates the offline contract
   requirement that `commandId` is a client-generated UUID and embeds a device
   timestamp in a command identifier.
2. **Boolean values were untranslated user-facing copy.**
   `frontend/pages/offline/review.vue` rendered literal `"true"` / `"false"` in
   comparison and local-record views, violating the frontend localization rule.
3. **Membership terminology drift.** Russian `offline.queue.membership_title`
   used «Новая версия доступа» for a membership incarnation; the glossary
   distinguishes membership from collection access.

### Baseline smells (judgement calls)

- Unused action wrappers in `use-offline-mode.ts` duplicated client calls made
  directly by `review.vue`.
- String-keyed conflict record-type mapping was duplicated in `store.ts` and
  `queue-review.ts`.
- Repeated set/expected handling inside `buildUpdateDraft`, repeated
  reason-to-failure mapping and failure pushes in `client.ts`, repeated
  translate-with-fallback helpers in `review.vue`, and repeated inline tone
  style objects in `offline/index.vue` / `review.vue`.

## Resolution (94454274)

1. `generateCommandId()` now builds a valid version-4 UUID from random bytes
   (using `crypto.getRandomValues` when present, otherwise `Math.random` bytes),
   with no timestamp; a unit test checks the UUID shape.
2. Boolean comparison values use the localized `offline.queue.review.yes` /
   `no` strings added to both localization overlays.
3. Russian membership copy changed to «Членство в коллекции изменилось».
4. Removed the unused `useOfflineMode` action wrappers.
5. Moved conflict record-type lookup to `conflictRecordBucket()` in
   `write-queue.ts` and reused it from `store.ts` and `queue-review.ts`;
   `classifyCreateDependencies` now returns the concrete exclusion reason;
   `buildUpdateDraft` shares `applySetPatch`; client transfer failure mapping
   uses `draftFailure` and `failAll`; `review.vue` shares `translate()`.
6. Lazy-loaded `queue-review` helpers from the client so the main PWA chunk
   stays under Workbox's precache limit without changing PWA configuration.

## Final re-reviews

- Re-review at `94454274`: previous hard violations resolved; no hard
  violations; remaining judgement-only smells (inline tone styles, synthetic
  confirmed-result shape, duplicated purge/scope cleanup helpers).
- Final check at `17b2685a` after restricting accept-server to current write
  basis and removing accept-server from old-membership cards: **PASS** — no
  hard documented-standard violations; no new issues. The three remaining
  baseline smells above are non-blocking judgement calls.
