import type {
  OfflineCommandSendOptions,
  OfflineCommandSource,
  OfflineFileSource,
  OfflineSnapshotSource,
  SnapshotFetchOptions,
} from "../../lib/offline/source";
import type { OfflineCommandEnvelope } from "../../lib/offline/write-queue";

export type TestSnapshotResponder = (
  collectionId: string,
  options?: SnapshotFetchOptions
) => Response | Promise<Response>;

export type TestFileResponder = (
  collectionId: string,
  fileId: string,
  options?: SnapshotFetchOptions
) => Response | Promise<Response>;

/** Scripted file-bytes source for deterministic task #175 tests. */
export class TestOfflineFileSource implements OfflineFileSource {
  readonly calls: Array<{ collectionId: string; fileId: string; signal?: AbortSignal }> = [];
  private readonly responders = new Map<string, TestFileResponder[]>();
  private readonly globalResponders: TestFileResponder[] = [];

  enqueue(fileId: string, responder: Response | TestFileResponder | Error): this {
    const list = this.responders.get(fileId) ?? [];
    list.push(this.normalize(responder));
    this.responders.set(fileId, list);
    return this;
  }

  enqueueAny(responder: Response | TestFileResponder | Error): this {
    this.globalResponders.push(this.normalize(responder));
    return this;
  }

  private normalize(responder: Response | TestFileResponder | Error): TestFileResponder {
    if (responder instanceof Error) {
      return () => Promise.reject(responder);
    }
    if (typeof responder === "function") {
      return responder;
    }
    return () => responder;
  }

  fetchFile(collectionId: string, fileId: string, options?: SnapshotFetchOptions): Promise<Response> {
    this.calls.push({ collectionId, fileId, signal: options?.signal });
    if (options?.signal?.aborted) {
      return Promise.reject(new DOMException("Aborted", "AbortError"));
    }
    const responder = this.responders.get(fileId)?.shift() ?? this.globalResponders.shift();
    if (!responder) {
      return Promise.reject(new TypeError("Failed to fetch"));
    }
    try {
      return Promise.resolve(responder(collectionId, fileId, options));
    } catch (error) {
      return Promise.reject(error);
    }
  }
}

export type TestCommandResponder = (
  collectionId: string,
  envelope: OfflineCommandEnvelope,
  file: Blob | null,
  options?: OfflineCommandSendOptions
) => Response | Promise<Response>;

export interface TestCommandCall {
  collectionId: string;
  envelope: OfflineCommandEnvelope;
  file: Blob | null;
  signal?: AbortSignal;
}

/** Scripted command-route transport for offline write sync tests. */
export class TestOfflineCommandSource implements OfflineCommandSource {
  readonly calls: TestCommandCall[] = [];
  private readonly responders: TestCommandResponder[] = [];

  enqueue(responder: Response | TestCommandResponder | Error): this {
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

  private respond(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    file: Blob | null,
    options?: OfflineCommandSendOptions
  ): Promise<Response> {
    this.calls.push({ collectionId, envelope, file, signal: options?.signal });
    if (options?.signal?.aborted) {
      return Promise.reject(new DOMException("Aborted", "AbortError"));
    }
    const responder = this.responders.shift();
    if (!responder) {
      return Promise.reject(new TypeError("Failed to fetch"));
    }
    try {
      return Promise.resolve(responder(collectionId, envelope, file, options));
    } catch (error) {
      return Promise.reject(error);
    }
  }

  sendCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    options?: OfflineCommandSendOptions
  ): Promise<Response> {
    return this.respond(collectionId, envelope, null, options);
  }

  sendAttachmentCommand(
    collectionId: string,
    envelope: OfflineCommandEnvelope,
    file: Blob,
    options?: OfflineCommandSendOptions
  ): Promise<Response> {
    return this.respond(collectionId, envelope, file, options);
  }
}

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
