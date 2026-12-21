import type { OfflineSnapshotSource, SnapshotFetchOptions } from "../../lib/offline/source";

export type TestSnapshotResponder = (
  collectionId: string,
  options?: SnapshotFetchOptions
) => Response | Promise<Response>;

/**
 * Scripted source for deterministic tests and parallel task integration.
 * Each queued responder answers one snapshot fetch; an unscripted fetch fails
 * like a lost network connection instead of pretending to be online.
 */
export class TestOfflineSnapshotSource implements OfflineSnapshotSource {
  readonly calls: Array<{ collectionId: string; signal?: AbortSignal }> = [];
  private readonly responders: TestSnapshotResponder[] = [];

  enqueue(responder: Response | TestSnapshotResponder | Error): this {
    if (responder instanceof Error) {
      this.responders.push(() => Promise.reject(responder));
    } else if (typeof responder === "function") {
      this.responders.push(responder);
    } else {
      this.responders.push(() => responder);
    }
    return this;
  }

  enqueueNetworkError(error: Error = new TypeError("Failed to fetch")): this {
    return this.enqueue(error);
  }

  fetchSnapshot(collectionId: string, options?: SnapshotFetchOptions): Promise<Response> {
    this.calls.push({ collectionId, signal: options?.signal });
    if (options?.signal?.aborted) {
      return Promise.reject(new DOMException("Aborted", "AbortError"));
    }
    const responder = this.responders.shift();
    if (!responder) {
      return Promise.reject(new TypeError("Failed to fetch"));
    }
    try {
      return Promise.resolve(responder(collectionId, options));
    } catch (error) {
      return Promise.reject(error);
    }
  }
}
