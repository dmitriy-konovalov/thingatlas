import { classifySnapshotResponse } from "./outcome";
import { HttpOfflineSnapshotSource, type OfflineSnapshotSource } from "./source";
import type { SnapshotOutcome, TemporaryRefusalCode } from "./types";

export interface BackupKitOriginal {
  attachmentId: string;
  entityId: string;
  entityName: string;
  title: string;
  type: string;
  mimeType: string;
  sizeBytes: number;
}

export type BackupKitFailure =
  | { kind: "session_unverified" }
  | { kind: "temporary_refusal"; code: TemporaryRefusalCode }
  | { kind: "final_refusal"; code: "collection_access_lost" }
  | { kind: "invalid_request" }
  | { kind: "file_unavailable" }
  | {
      kind: "unknown";
      reason: string;
      status?: number;
      retryAfter?: string | null;
    };

export type BackupKitOutcome = { kind: "completed"; filename: string; byteSize: number } | BackupKitFailure;

export type BackupKitOriginalsOutcome = { kind: "ready"; originals: BackupKitOriginal[] } | BackupKitFailure;

export interface BackupKitOptions {
  fetch?: typeof fetch;
  baseUrl?: string;
  signal?: AbortSignal;
  /** Test seam for the browser save; the default creates a download anchor. */
  save?: (blob: Blob, filename: string) => void;
}

export interface BackupKitOriginalsOptions extends BackupKitOptions {
  source?: OfflineSnapshotSource;
}

const TEMPORARY_REFUSAL_CODES = new Set<TemporaryRefusalCode>([
  "personal_data_consent_required",
  "personal_data_consent_unavailable",
  "collection_suspended",
]);

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

async function readErrorCode(response: Response): Promise<string | null> {
  try {
    const text = await response.text();
    if (text.length === 0) {
      return null;
    }
    const body: unknown = JSON.parse(text);
    if (!isRecord(body) || typeof body.code !== "string") {
      return null;
    }
    return body.code;
  } catch {
    return null;
  }
}

export function filenameFromContentDisposition(header: string | null): string | null {
  if (!header) {
    return null;
  }
  const encoded = /filename\*\s*=\s*([^;]+)/i.exec(header);
  if (encoded?.[1]) {
    const value = encoded[1].trim().replace(/^"|"$/g, "");
    const payload = value.replace(/^UTF-8''/i, "");
    try {
      return decodeURIComponent(payload);
    } catch {
      return payload;
    }
  }
  const plain = /filename\s*=\s*"([^"]+)"/i.exec(header) ?? /filename\s*=\s*([^;]+)/i.exec(header);
  if (plain?.[1]) {
    return plain[1].trim().replace(/^"|"$/g, "");
  }
  return null;
}

function defaultSaveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}

function fetchImplOf(options: BackupKitOptions): typeof fetch {
  return options.fetch ?? globalThis.fetch.bind(globalThis);
}

function baseUrlOf(options: BackupKitOptions): string {
  return (options.baseUrl ?? "").replace(/\/+$/, "");
}

function backupKitPath(collectionId: string, suffix: "backup-kit.csv" | "backup-kit.zip" | "snapshot"): string {
  return `/api/v1/offline/collections/${encodeURIComponent(collectionId)}/${suffix}`;
}

async function classifyFailure(response: Response): Promise<BackupKitFailure> {
  if (response.status === 401) {
    return { kind: "session_unverified" };
  }
  if (response.status === 403) {
    const code = await readErrorCode(response);
    if (code !== null && TEMPORARY_REFUSAL_CODES.has(code as TemporaryRefusalCode)) {
      return { kind: "temporary_refusal", code: code as TemporaryRefusalCode };
    }
    if (code === "collection_access_lost") {
      return { kind: "final_refusal", code };
    }
    return {
      kind: "unknown",
      reason: "unlisted_forbidden_outcome",
      status: response.status,
    };
  }
  if (response.status === 400 || response.status === 422) {
    const code = await readErrorCode(response);
    if (code === "invalid_request") {
      return { kind: "invalid_request" };
    }
    return {
      kind: "unknown",
      reason: "unlisted_client_error",
      status: response.status,
    };
  }
  if (response.status === 404) {
    const code = await readErrorCode(response);
    if (code === "file_unavailable") {
      return { kind: "file_unavailable" };
    }
    return {
      kind: "unknown",
      reason: "unlisted_not_found",
      status: response.status,
    };
  }
  if (response.status === 429) {
    return {
      kind: "unknown",
      reason: "rate_limited",
      status: response.status,
      retryAfter: response.headers.get("Retry-After"),
    };
  }
  if (response.status >= 500 && response.status <= 599) {
    return {
      kind: "unknown",
      reason: "server_unavailable",
      status: response.status,
    };
  }
  return {
    kind: "unknown",
    reason: "unlisted_status",
    status: response.status,
  };
}

function failureFromSnapshotOutcome(outcome: Exclude<SnapshotOutcome, { kind: "confirmed" }>): BackupKitFailure {
  switch (outcome.kind) {
    case "temporary_refusal":
      return outcome;
    case "final_refusal":
      return outcome;
    case "session_unverified":
      return { kind: "session_unverified" };
    case "invalid_request":
      return { kind: "invalid_request" };
    case "unknown":
      return {
        kind: "unknown",
        reason: outcome.reason,
        status: outcome.status,
        retryAfter: outcome.retryAfter,
      };
  }
}

/**
 * Load the selectable original attachments of one collection for the backup
 * kit ZIP. Only blob-backed originals are returned; thumbnails and external
 * links stay out of the selection.
 */
export async function loadBackupKitOriginals(
  collectionId: string,
  options: BackupKitOriginalsOptions = {}
): Promise<BackupKitOriginalsOutcome> {
  const source =
    options.source ??
    new HttpOfflineSnapshotSource({
      fetch: options.fetch,
      baseUrl: options.baseUrl,
    });

  let response: Response;
  try {
    response = await source.fetchSnapshot(collectionId, {
      signal: options.signal,
    });
  } catch {
    return { kind: "unknown", reason: "network_error" };
  }

  const outcome = await classifySnapshotResponse(response, collectionId);
  if (outcome.kind !== "confirmed") {
    return failureFromSnapshotOutcome(outcome);
  }

  const originals: BackupKitOriginal[] = [];
  for (const entity of outcome.snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (attachment.kind !== "original" || attachment.externalLink) {
        continue;
      }
      originals.push({
        attachmentId: attachment.id,
        entityId: entity.id,
        entityName: entity.name,
        title: attachment.title,
        type: attachment.type,
        mimeType: attachment.mimeType,
        sizeBytes: attachment.sizeBytes,
      });
    }
  }
  return { kind: "ready", originals };
}

async function receiveBackupKit(
  response: Response,
  expectedContentType: "text/csv" | "application/zip",
  fallbackFilename: string,
  options: BackupKitOptions
): Promise<BackupKitOutcome> {
  if (!response.ok) {
    return classifyFailure(response);
  }

  const contentType = response.headers.get("Content-Type");
  if (contentType && !contentType.toLowerCase().includes(expectedContentType)) {
    return {
      kind: "unknown",
      reason: "unexpected_content_type",
      status: response.status,
    };
  }

  let blob: Blob;
  try {
    blob = await response.blob();
  } catch {
    return {
      kind: "unknown",
      reason: "interrupted_download",
      status: response.status,
    };
  }
  if (blob.size === 0) {
    return {
      kind: "unknown",
      reason: "empty_download",
      status: response.status,
    };
  }

  const filename = filenameFromContentDisposition(response.headers.get("Content-Disposition")) ?? fallbackFilename;
  const save = options.save ?? defaultSaveBlob;
  try {
    save(blob, filename);
  } catch {
    return { kind: "unknown", reason: "save_failed", status: response.status };
  }
  return { kind: "completed", filename, byteSize: blob.size };
}

/** Explicit online CSV backup kit download. */
export async function downloadBackupKitCsv(
  collectionId: string,
  options: BackupKitOptions = {}
): Promise<BackupKitOutcome> {
  const fetchImpl = fetchImplOf(options);
  let response: Response;
  try {
    response = await fetchImpl(`${baseUrlOf(options)}${backupKitPath(collectionId, "backup-kit.csv")}`, {
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      headers: { Accept: "text/csv" },
      signal: options.signal,
    });
  } catch {
    return { kind: "unknown", reason: "network_error" };
  }
  return receiveBackupKit(response, "text/csv", "backup-kit.csv", options);
}

/** Explicit online ZIP backup kit download for selected original IDs. */
export async function downloadBackupKitZip(
  collectionId: string,
  attachmentIds: string[],
  options: BackupKitOptions = {}
): Promise<BackupKitOutcome> {
  if (attachmentIds.length === 0) {
    return { kind: "invalid_request" };
  }
  const fetchImpl = fetchImplOf(options);
  let response: Response;
  try {
    response = await fetchImpl(`${baseUrlOf(options)}${backupKitPath(collectionId, "backup-kit.zip")}`, {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        Accept: "application/zip",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ attachmentIds }),
      signal: options.signal,
    });
  } catch {
    return { kind: "unknown", reason: "network_error" };
  }
  return receiveBackupKit(response, "application/zip", "backup-kit.zip", options);
}
