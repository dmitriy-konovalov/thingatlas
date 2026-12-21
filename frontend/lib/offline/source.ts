/**
 * The snapshot transport seam. The HTTP adapter implements the route from
 * docs/offline-pwa-v1.md; tests and task 02 integration use a test adapter
 * without changing the storage/sync module.
 */
export interface SnapshotFetchOptions {
  signal?: AbortSignal;
}

export interface OfflineSnapshotSource {
  fetchSnapshot(collectionId: string, options?: SnapshotFetchOptions): Promise<Response>;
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

export function offlineRoute(
  options: OfflineTransportOptions,
  collectionId: string,
  suffix: "snapshot" | "backup-kit.csv" | "backup-kit.zip"
): string {
  const baseUrl = (options.baseUrl ?? "").replace(/\/+$/, "");
  return `${baseUrl}/api/v1/offline/collections/${encodeURIComponent(collectionId)}/${suffix}`;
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
