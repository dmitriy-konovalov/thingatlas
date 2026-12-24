# Bound attachment storage per hosted collection

Status: Accepted for the paid pilot

The hosted pilot needs a technical ceiling on attachment storage per collection so one collection cannot fill the shared instance's storage. The ceiling is 2 GiB per collection and applies only in hosted mode. It is a safety protection, not a plan or payment quota: the ordinary upload body limit stays at about 10 MB, and reaching the ceiling stops only new uploads for that collection.

`attachments.size_bytes` records the stored size of each blob key, and `groups.attachment_bytes` holds the collection's accounted usage. An upload reads its content, derives the content-addressed key, and reserves the bytes in the upload transaction before writing the blob. The reservation is a conditional increment of the group's counter, so parallel uploads cannot both pass the ceiling. The increment rolls back when the blob write, row insert, or commit fails, and an upload of content already stored in the collection is counted once. Derived thumbnails use the same accounting; when the collection is at the ceiling a thumbnail is skipped, leaving the attachment usable without a preview. Deletes lock the collection row and release bytes only when the last attachment row for a blob goes, so concurrent deletes cannot double-release or leak.

Hosted mode supplies the limit from the deployment configuration; self-hosted mode keeps the same accounting with no limit, so an installation moved into hosted mode has the mechanism ready without changing upload behavior. [ADR 0023](0023-collection-import-and-legacy-label-origins.md) opens collection import in hosted mode: import is allowed to exceed the ceiling, but after restoring attachments it measures each blob into `attachments.size_bytes` and rebuilds `groups.attachment_bytes` with the same distinct-blob accounting, and an overflow blocks only later uploads and growth while reads, deletes and exports continue. Self-hosted collections remain unlimited; a collection imported or restored into hosted mode therefore has its usage recounted before the ceiling applies.

## Rationale and consequences

A counter in the database is atomic across processes and does not require listing object storage on every upload. Counting distinct blob keys matches what the storage backend actually holds: library duplicates and repeated uploads of the same file add rows but no bytes. Releasing on the last row means deleting a copy does not free space until no attachment references the blob.

Rows created before this change have no recorded size and are treated as zero. The pilot starts with fresh hosted collections, and those rows are not expected there; an older self-hosted installation keeps accurate accounting only for uploads made after the upgrade. A database error during deletion returns the error before the entity is removed, so a retry can finish the work instead of leaving cascaded rows unaccounted.

The ceiling blocks `POST /v1/entities/{id}/attachments` with `507` while reads, deletes, and exports remain available. A failure or a full collection does not affect another collection because the counter is per group. See [the pilot specification](https://github.com/dmitriy-konovalov/thingatlas/issues/9#issuecomment-7389377101) and [the shared-instance decision](0001-shared-hosted-instance-with-collection-isolation.md).
