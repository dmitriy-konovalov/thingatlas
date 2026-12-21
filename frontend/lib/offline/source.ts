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

export interface HttpOfflineSnapshotSourceOptions {
  fetch?: typeof fetch;
  /** Origin/prefix prepended to the route; empty for the current origin. */
  baseUrl?: string;
}

export class HttpOfflineSnapshotSource implements OfflineSnapshotSource {
  private readonly fetchImpl: typeof fetch;
  private readonly baseUrl: string;

  constructor(options: HttpOfflineSnapshotSourceOptions = {}) {
    this.fetchImpl = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.baseUrl = (options.baseUrl ?? "").replace(/\/+$/, "");
  }

  fetchSnapshot(collectionId: string, options?: SnapshotFetchOptions): Promise<Response> {
    const path = `/api/v1/offline/collections/${encodeURIComponent(collectionId)}/snapshot`;
    return this.fetchImpl(`${this.baseUrl}${path}`, {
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
