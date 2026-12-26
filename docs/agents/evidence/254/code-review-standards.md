# Standards review — Issue #254 (offline local attachments)

Comparison base: `e6ac9f9a` (main)
Head reviewed: `59b0f443` (commits `5c8fb340`, `fec95ee1`, `59b0f443`; docs evidence added in `bdb9d590`)
Diff: `git diff e6ac9f9a...59b0f443`

Standards sources: `CONTRIBUTING.md`, `AGENTS.md`,
`.github/instructions/frontend.instructions.md`, `docs/offline-pwa-v1.md`,
`docs/adr/0022-offline-collection-copies.md`,
`docs/adr/0024-offline-write-queue.md`, `docs/offline-pwa-client.md`, plus the
Fowler smell baseline.

## Final verdict: PASS

No documented-standard violations remain. Earlier review rounds identified
three hard violations and one new hard finding, all fixed before this verdict:

1. Hardcoded fallback attachment titles (`"file"`, `"photo"`) were moved to
   `offline.attachments.default_file_title` / `default_photo_title` in both
   localization overlays.
2. Confirmed attachment deletion now collects dependencies through
   `collectAttachmentDependencyCommandIds` / `withPreparedDependencies`
   (`affectsPrimary` for photos), instead of bypassing dependencies.
3. Accepted outgoing uploads are promoted to the committed `files` store and
   removed from `outgoingFiles` whenever the copy record exists, including a
   temporarily hidden copy; no orphaned outgoing bytes remain.
4. `CreateAttachments.vue` now uses the shared `components/ui/select`
   (`Select`, `SelectTrigger`, `SelectValue`, `SelectContent`, `SelectItem`)
   instead of a raw styled `<select>`, with translated option/placeholder text.
5. `reportPreparedAttachmentFailure` now uses the `EntityWriteSaveResult`
   union, and the repeated local entity lookup in `CreateModal.vue` was
   extracted to `loadLocalEntity()`.

Residual non-blocking judgement notes (smells, not violations): the three
local attachment loops in `CreateModal.vue` still share a save/report shape;
the prepared external-link form is duplicated between `CreateAttachments.vue`
and `EditAttachments.vue`; the two detail pages repeat the small
`offlineLocalAttachments` computed; `EditAttachments.vue` remains a large
component and `attachment-writes.ts` repeats metadata in `intent`,
`localEffect` and `attachment`.
