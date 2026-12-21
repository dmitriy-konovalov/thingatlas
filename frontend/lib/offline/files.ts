import { classifyOfflineFailure, readOfflineErrorCode } from "./outcome";
import type {
  OfflineFileDownloadOutcome,
  OfflineFileSelection,
  OfflineSnapshotAttachment,
  OfflineSnapshotV1,
} from "./types";

export interface OfflineAttachmentTypeSummary {
  type: string;
  count: number;
  sizeBytes: number;
  selected: boolean;
}

export function isBlobBackedAttachment(attachment: OfflineSnapshotAttachment): boolean {
  return !attachment.externalLink && attachment.mimeType !== "link/url";
}

/**
 * Files that must be committed for the copy to be file-ready: every available
 * thumbnail plus selected originals (by attachment type or by attachment ID).
 * External links stay metadata only.
 */
export function requiredOfflineFileIds(snapshot: OfflineSnapshotV1, selection: OfflineFileSelection): string[] {
  const selectedTypes = new Set(selection.originalTypes);
  const selectedIds = new Set(selection.originalIds);
  const result = new Set<string>();

  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (!isBlobBackedAttachment(attachment)) {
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

export function requiredOfflineFiles(
  snapshot: OfflineSnapshotV1,
  selection: OfflineFileSelection
): OfflineSnapshotAttachment[] {
  const ids = new Set(requiredOfflineFileIds(snapshot, selection));
  const files: OfflineSnapshotAttachment[] = [];
  const seen = new Set<string>();
  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (!ids.has(attachment.id) || seen.has(attachment.id)) {
        continue;
      }
      seen.add(attachment.id);
      files.push(attachment);
    }
  }
  return files;
}

export function findSnapshotAttachment(snapshot: OfflineSnapshotV1, fileId: string): OfflineSnapshotAttachment | null {
  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (attachment.id === fileId) {
        return attachment;
      }
    }
  }
  return null;
}

/**
 * List original attachment types present in the snapshot with counts and
 * sizes for the offline settings screen. Only blob-backed originals are
 * listed; external links stay metadata only.
 */
export function listOfflineAttachmentTypes(
  snapshot: OfflineSnapshotV1,
  selection: OfflineFileSelection
): OfflineAttachmentTypeSummary[] {
  const selectedTypes = new Set(selection.originalTypes);
  const byType = new Map<string, OfflineAttachmentTypeSummary>();
  const seen = new Set<string>();
  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (attachment.kind !== "original" || !isBlobBackedAttachment(attachment) || seen.has(attachment.id)) {
        continue;
      }
      seen.add(attachment.id);
      const current = byType.get(attachment.type) ?? {
        type: attachment.type,
        count: 0,
        sizeBytes: 0,
        selected: selectedTypes.has(attachment.type),
      };
      current.count += 1;
      current.sizeBytes += attachment.sizeBytes;
      byType.set(attachment.type, current);
    }
  }
  return [...byType.values()].sort((a, b) => a.type.localeCompare(b.type));
}

export function isAbortError(error: unknown): boolean {
  return error instanceof Error && error.name === "AbortError";
}

export function isQuotaExceededError(error: unknown): boolean {
  if (!error || typeof error !== "object") {
    return false;
  }
  const candidate = error as { name?: string; code?: number; message?: string };
  return (
    candidate.name === "QuotaExceededError" ||
    candidate.code === 22 ||
    (typeof candidate.message === "string" && /quota/i.test(candidate.message))
  );
}

function normalizedMimeType(value: string | null): string {
  return (value ?? "").split(";", 1)[0]!.trim().toLowerCase();
}

export interface FileResponseOptions {
  signal?: AbortSignal;
  onProgress?: (downloadBytes: number) => void;
}

async function readCompleteBlob(
  response: Response,
  attachment: OfflineSnapshotAttachment,
  options: FileResponseOptions
): Promise<OfflineFileDownloadOutcome> {
  if (!isBlobBackedAttachment(attachment)) {
    return { kind: "file_unavailable" };
  }
  const responseType = normalizedMimeType(response.headers.get("content-type"));
  if (!responseType || responseType !== normalizedMimeType(attachment.mimeType)) {
    return { kind: "unknown", reason: "unexpected_content_type", status: response.status };
  }

  const rawLength = response.headers.get("content-length");
  let expectedLength: number | null = null;
  if (rawLength !== null) {
    const parsed = Number(rawLength);
    if (Number.isFinite(parsed) && parsed >= 0) {
      expectedLength = parsed;
    }
  }

  const chunks: Uint8Array[] = [];
  let received = 0;
  try {
    if (response.body) {
      const reader = response.body.getReader();
      const onAbort = () => {
        void reader.cancel().catch(() => undefined);
      };
      options.signal?.addEventListener("abort", onAbort, { once: true });
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) {
            break;
          }
          if (!value || value.byteLength === 0) {
            continue;
          }
          chunks.push(value);
          received += value.byteLength;
          options.onProgress?.(received);
        }
      } finally {
        options.signal?.removeEventListener("abort", onAbort);
      }
    } else {
      const buffer = new Uint8Array(await response.arrayBuffer());
      if (buffer.byteLength > 0) {
        chunks.push(buffer);
        received = buffer.byteLength;
        options.onProgress?.(received);
      }
    }
  } catch (error) {
    if (isAbortError(error) || options.signal?.aborted) {
      return { kind: "unknown", reason: "aborted", status: response.status };
    }
    return { kind: "unknown", reason: "interrupted_download", status: response.status };
  }

  if (expectedLength !== null && received !== expectedLength) {
    return { kind: "unknown", reason: "truncated_download", status: response.status };
  }

  const blob = new Blob(chunks as BlobPart[], { type: attachment.mimeType });
  return {
    kind: "completed",
    blob,
    mimeType: attachment.mimeType,
    sizeBytes: blob.size,
  };
}

/**
 * Classify one file response into exactly one typed outcome of the offline
 * contract. Only a complete 200 body matching the metadata MIME type is a
 * confirmed success; a truncated or failed stream never commits a partial file.
 */
export async function classifyFileResponse(
  response: Response,
  attachment: OfflineSnapshotAttachment,
  options: FileResponseOptions = {}
): Promise<OfflineFileDownloadOutcome> {
  if (response.status === 200) {
    return readCompleteBlob(response, attachment, options);
  }

  if (response.status === 404) {
    const code = await readOfflineErrorCode(response);
    if (code === "file_unavailable") {
      return { kind: "file_unavailable" };
    }
    return { kind: "unknown", reason: "unlisted_not_found", status: response.status };
  }

  return classifyOfflineFailure(response);
}
