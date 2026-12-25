# Spec review — Issue #254 (offline local attachments and uploads)

Comparison base: `e6ac9f9a` (main)
Head reviewed: `59b0f443` (commits `5c8fb340`, `fec95ee1`, `59b0f443`; docs evidence added in `bdb9d590`)
Diff: `git diff e6ac9f9a...59b0f443`

Spec sources: GitHub issue #254, map #240 and decisions, `docs/offline-pwa-v1.md`
(offline writes, files/uploads, access outcomes, attachment operation matrix),
`docs/adr/0024-offline-write-queue.md`, and the #253/#254 boundary.

## Final verdict: PASS

All first-round findings were resolved and the final `59b0f443` check found no
new spec issue:

1. **Prepared create form attachments** — `CreateAttachments.vue` now supports
   local files with an attachment type selector and local external links in
   prepared mode, while keeping the existing photo uploader/preview.
   `CreateModal.vue` queues `attachment.createFile` / `attachment.createLink`
   commands after the entity creation command with entity dependencies; local
   cold-start preview and post-confirmation server uploads are covered by E2E.
2. **Detail-page scoping** — `offlineLocalRead` is restored to its original
   offline-only meaning; the new `offlineLocalAttachments` flag is used only
   for attachment photos/lists/thumbnails/previews, keeping the change within
   #254's boundary.
3. **Confirmed attachment deletion** — `deletePreparedAttachment` reloads the
   fresh local view and builds dependencies via `withPreparedDependencies`
   (`affectsPrimary` for photos), so deletion waits for earlier related
   attachment/entity commands and avoids primary-photo races; covered by a unit
   dependency case.
4. **Accepted upload promotion when hidden** — `promoteAcceptedOutgoingFiles`
   promotes accepted bytes into the committed `files` store for any valid copy
   record regardless of visibility (still gated by visible-copy reads) and
   removes the outgoing entry, preserving the outgoing-file lifecycle and
   final-refusal cleanup semantics.

Verified behaviours against #254 acceptance criteria: local photos/documents
visible and open after cold start offline with external links metadata-only;
uploads wait for entity confirmation without blocking independent queue work;
lost multipart response replays the same command ID without a duplicate server
row; local quota, 413 rejection and retry states are explicit; snapshot update
preserves needed local files; confirmed access loss removes attachment, local
effect and copy together.
