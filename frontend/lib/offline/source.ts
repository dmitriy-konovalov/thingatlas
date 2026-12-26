/**
 * The snapshot transport seam. The HTTP adapter implements the route from
 * docs/offline-pwa-v1.md; tests and task 02 integration use a test adapter
 * without changing the storage/sync module.
 */
import { canonicalJsonString, type OfflineCommandEnvelope } from "./write-queue";

export interface SnapshotFetchOptions {
  signal?: AbortSignal;
}

export interface OfflineCommandSendOptions {
  signal?: AbortSignal;
}

/** Command submission transport for the offline write contract routes. */
export interface OfflineCommandSource {
  sendCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    options?: OfflineCommandSendOptions
  ): Promise<Response>;
  sendAttachmentCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    file: Blob,
    options?: OfflineCommandSendOptions
  ): Promise<Response>;
}

export interface OfflineSnapshotSource {
  fetchSnapshot(collectionId: string, options?: SnapshotFetchOptions): Promise<Response>;
}

/** Separate file-bytes transport for attachment downloads (task #175). */
export interface OfflineFileSource {
  fetchFile(collectionId: string, fileId: string, options?: SnapshotFetchOptions): Promise<Response>;
}

export interface OfflineTransportOptions {
  fetch?: typeof fetch;
  /** Origin/prefix prepended to the route; empty for the current origin. */
  baseUrl?: string;
}

export type HttpOfflineSnapshotSourceOptions = OfflineTransportOptions;

export function offlineFetch(options: OfflineTransportOptions = {}): typeof fetch {
  return options.fetch ?? globalThis.fetch.bind(globalThis);
}

function offlineCollectionRoute(options: OfflineTransportOptions, collectionId: string, suffix: string): string {
  const baseUrl = (options.baseUrl ?? "").replace(/\/+$/, "");
  return `${baseUrl}/api/v1/offline/collections/${encodeURIComponent(collectionId)}/${suffix}`;
}

export function offlineRoute(
  options: OfflineTransportOptions,
  collectionId: string,
  suffix: "snapshot" | "backup-kit.csv" | "backup-kit.zip"
): string {
  return offlineCollectionRoute(options, collectionId, suffix);
}

export function offlineFileRoute(options: OfflineTransportOptions, collectionId: string, fileId: string): string {
  return offlineCollectionRoute(options, collectionId, `files/${encodeURIComponent(fileId)}`);
}

export function offlineCommandRoute(options: OfflineTransportOptions, collectionId: string): string {
  return offlineCollectionRoute(options, collectionId, "commands");
}

export function offlineAttachmentCommandRoute(options: OfflineTransportOptions, collectionId: string): string {
  return offlineCollectionRoute(options, collectionId, "attachments");
}

/**
 * Same-origin session transport for offline commands. It deliberately avoids
 * useUserApi() so global 401/403 interceptors cannot redirect or invalidate the
 * session while the sync controller classifies the typed outcome itself.
 */
export class HttpOfflineCommandSource implements OfflineCommandSource {
  private readonly options: OfflineTransportOptions;

  constructor(options: OfflineTransportOptions = {}) {
    this.options = options;
  }

  sendCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    options?: OfflineCommandSendOptions
  ): Promise<Response> {
    return offlineFetch(this.options)(offlineCommandRoute(this.options, collectionId), {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/json",
      },
      body: canonicalJsonString(envelope),
      signal: options?.signal,
    });
  }

  async sendAttachmentCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    file: Blob,
    options?: OfflineCommandSendOptions
  ): Promise<Response> {
    const formData = new FormData();
    formData.append("command", new Blob([canonicalJsonString(envelope)], { type: "application/json" }), "command.json");
    const title =
      typeof envelope.payload.title === "string" && envelope.payload.title.length > 0 ? envelope.payload.title : "file";
    // Safari/iOS 26.5.x can send an empty multipart body when FormData holds
    // a disk-backed File restored from IndexedDB (WebKit bug 319985). Copy the
    // bytes into a fresh in-memory Blob so the upload never depends on that path.
    const upload = new Blob([await file.arrayBuffer()], {
      type: file.type || "application/octet-stream",
    });
    formData.append("file", upload, title);
    return offlineFetch(this.options)(offlineAttachmentCommandRoute(this.options, collectionId), {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        Accept: "application/json",
      },
      body: formData,
      signal: options?.signal,
    });
  }
}

export class HttpOfflineFileSource implements OfflineFileSource {
  private readonly options: OfflineTransportOptions;

  constructor(options: OfflineTransportOptions = {}) {
    this.options = options;
  }

  fetchFile(collectionId: string, fileId: string, options?: SnapshotFetchOptions): Promise<Response> {
    return offlineFetch(this.options)(offlineFileRoute(this.options, collectionId, fileId), {
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        Accept: "*/*",
      },
      signal: options?.signal,
    });
  }
}

export class HttpOfflineSnapshotSource implements OfflineSnapshotSource {
  private readonly options: OfflineTransportOptions;

  constructor(options: OfflineTransportOptions = {}) {
    this.options = options;
  }

  fetchSnapshot(collectionId: string, options?: SnapshotFetchOptions): Promise<Response> {
    return offlineFetch(this.options)(offlineRoute(this.options, collectionId, "snapshot"), {
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        Accept: "application/json",
      },
      signal: options?.signal,
    });
  }
}
