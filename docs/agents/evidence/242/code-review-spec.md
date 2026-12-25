# Code review — Spec axis (#242)

## Scope

- Initial review: `git diff 417fa6f1...HEAD` at commit `28afbc5a`,
  fixed base `417fa6f1`.
- Re-review after fixes and rebase onto PR #258/#243: `git diff d1e28943...HEAD`
  at commit `1a44ef5d`, fixed base `d1e28943`.
- Final cleanup commit `c676c060` does not change behavior reviewed below.

Spec sources: issue #242, map #240 decisions, `docs/adr/0024-offline-write-queue.md`,
`docs/offline-pwa-v1.md` (Offline writes), and
`docs/contracts/offline-write-v1.examples.json`.

## Review result (original)

### (a) Missing or partial

1. **Operator epoch-rotation action not implemented.** ADR 0024 says: *"Hosted operators also get an idempotent service action to rotate the epoch after any supported data rollback"* (line 81) and *"after restoring data the operator runs the documented rotate procedure before enabling offline writes"* (lines 84–85). Contract v1 specifies `POST /api/service/v1/offline/epoch/rotate` and the self-host marker/DB rotation procedure (lines 1272–1300). The diff adds `journal.RotateEpoch` and automatic hosted `Restore.Start` rotation, but no service route/CLI or marker-writing action exists (`grep RotateEpoch` finds only journal and restore). Self-host snapshots will generally omit `write` because nothing creates `HBOX_OFFLINE_EPOCH_FILE`.

2. **Attachment record version omits the required parent `entityId`.** Contract: *"attachment entry | Its parent `entityId`, `kind`, `type`, ..."* (line 668). `offlineAttachmentVersionFor` (`repo_offline_versions.go`) hashes ID, parent attachment, kind/type/title/etc. but not the owning entity ID, so a relation change alone would not change the attachment's version.

### (b) Not requested / scope creep

None material. State-revision triggers, epoch storage, journal schema migration, restore integration and validator work map to ADR 0024 / #240 contract requirements. The reusable `OfflineSnapshotTx` seam and its in-transaction version test are present as expected for downstream #244.

### (c) Implemented but looks wrong

1. **Attachment version hashes internal stored path.** `offlineAttachmentVersionFor` includes `StoredPath` in the version payload. Contract line 656: *"never changes it when only unrelated data changes"*, and line 274: *"Attachment `path` and internal blob keys are never returned"*; the coverage row includes only *"`url`/blob-backed state"*. Changing a storage path (path migration/repacking) would spuriously change attachment and parent-entity versions.
2. **`isWritePreparedSnapshot` does not enforce the full basis.** Contract line 648: *"A client must require all of them (plus `write`) for write preparation."* The exported guard in `frontend/lib/offline/types.ts` returns true whenever `snapshot.write.contractVersion === 1`; it does not check `templates`, `maintenanceEntries`, or required record versions. Validated snapshots are safe, but the exported predicate/type narrowing can enable writes for an unvalidated object lacking those fields.
3. **Entity version uses filtered IDs instead of raw `parentId`/`locationId`.** Contract line 663 specifies *"raw `parentId`, raw `locationId` override"*; `offlineEntityVersion` receives the snapshot-normalized IDs, which become null when the target is outside the filtered collection set.

## Resolution and re-check

1. Added hosted idempotent `POST /api/service/v1/offline/epoch/rotate`
   (service authentication, `operationId`, journal rotation + working-database
   epoch mirror) and self-host `homebox offline-epoch rotate` CLI that rotates
   the working database epoch and atomically rewrites `HBOX_OFFLINE_EPOCH_FILE`
   with `epoch=...` and `replay=open`. Marker write failure leaves a
   fail-closed mismatch. Tests cover both actions.
2. `offlineAttachmentVersion` now includes `ParentEntityID`.
3. Removed internal storage path from attachment version coverage and added a
   repack regression test confirming attachment and parent-entity versions stay
   unchanged.
4. `isWritePreparedSnapshot` now requires the complete write basis: contract
   version, non-negative integer `stateRevision`, non-empty
   `instanceEpoch`/`membershipId`, template/maintenance arrays, versions on all
   covered records, and `defaultTemplateId` presence. Validation tests cover
   incomplete and higher-version cases.
5. Entity version hashing now uses raw `parentId`, raw `locationId` override,
   raw `entityTypeId` and raw tag relation IDs from the row edges while snapshot
   output still filters foreign references. A raw foreign-parent test confirms
   the version changes without leaking the foreign ID.

Re-review at `d1e28943...HEAD` (`1a44ef5d`) confirmed all prior Spec findings
resolved and no remaining missing, scope-creep, or misimplemented requirements.
`OfflineSnapshotTx` remains the reusable transactional seam for #244; the
full #244 command route joint test is owned by that downstream task.
