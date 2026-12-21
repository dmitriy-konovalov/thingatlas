import type { OfflineFileSelection, OfflineSnapshotV1 } from "./types";

/**
 * Files that must be committed for the copy to be file-ready: every available
 * thumbnail plus selected originals (by attachment type or by attachment ID).
 * External links stay metadata only. This helper is shared with task #175.
 */
export function requiredOfflineFileIds(snapshot: OfflineSnapshotV1, selection: OfflineFileSelection): string[] {
  const selectedTypes = new Set(selection.originalTypes);
  const selectedIds = new Set(selection.originalIds);
  const result = new Set<string>();

  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (attachment.externalLink) {
        continue;
      }
      if (attachment.kind === "thumbnail") {
        result.add(attachment.id);
        continue;
      }
      if (selectedIds.has(attachment.id) || selectedTypes.has(attachment.type)) {
        result.add(attachment.id);
      }
    }
  }

  return [...result];
}

export function findSnapshotAttachment(snapshot: OfflineSnapshotV1, fileId: string) {
  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (attachment.id === fileId) {
        return attachment;
      }
    }
  }
  return null;
}
