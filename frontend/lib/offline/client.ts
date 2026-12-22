import {
  classifyFileResponse,
  findSnapshotAttachment,
  isAbortError,
  isQuotaExceededError,
  requiredOfflineFileIds,
  requiredOfflineFiles,
} from "./files";
import { classifySnapshotResponse } from "./outcome";
import {
  HttpOfflineFileSource,
  HttpOfflineSnapshotSource,
  type OfflineFileSource,
  type OfflineSnapshotSource,
} from "./source";
import {
  OfflineStore,
  type OfflineUpdateBase,
  type OfflineUpdateToken,
  type StoredOfflineFile,
  type StoredOfflineFileSummary,
} from "./store";
import {
  DEFAULT_FILE_SELECTION,
  OFFLINE_SCHEMA_VERSION,
  type OfflineAccessStatus,
  type OfflineCollectionState,
  type OfflineDisplayStatus,
  type OfflineFileSelection,
  type OfflineFileSyncError,
  type OfflineFileSyncOutcome,
  type OfflineScope,
  type OfflineSnapshotAttachment,
  type OfflineSnapshotV1,
  type SnapshotCheckOutcome,
  type SnapshotOutcome,
} from "./types";

export interface OfflineSyncClientOptions {
  instanceId: string;
  principalId: string;
  source: OfflineSnapshotSource;
  /** File bytes transport. When provided, confirmed snapshots start file sync automatically. */
  fileSource?: OfflineFileSource;
  store?: OfflineStore;
  indexedDB?: IDBFactory;
  databaseName?: string;
  now?: () => Date;
  /** Upper bound for a foreground snapshot check before it is treated as offline. */
  snapshotTimeoutMs?: number;
}

export interface OfflineEventTarget {
  addEventListener(type: string, listener: EventListener): void;
  removeEventListener(type: string, listener: EventListener): void;
}

export interface OfflineDocumentTarget extends OfflineEventTarget {
  visibilityState: string;
}

export interface OfflineLifecycleEnvironment {
  window?: OfflineEventTarget;
  document?: OfflineDocumentTarget;
  /** Connectivity probe used before foreground checks; defaults to navigator.onLine in browsers. */
  isOnline?: () => boolean;
}

const DEFAULT_SNAPSHOT_TIMEOUT_MS = 15_000;

interface RuntimeState {
  token: number;
  syncing: boolean;
  controller: AbortController | null;
  lastOutcome: SnapshotCheckOutcome | null;
  forcedOffline: boolean;
  finalRefusal: boolean;
}

interface FileSyncRuntime {
  token: number;
  controller: AbortController | null;
  active: boolean;
  downloadingFileId: string | null;
  failedFileIds: string[];
  error: OfflineFileSyncError | null;
  progressBytes: number;
}

function newRuntimeState(): RuntimeState {
  return {
    token: 0,
    syncing: false,
    controller: null,
    lastOutcome: null,
    forcedOffline: false,
    finalRefusal: false,
  };
}

function newFileSyncRuntime(): FileSyncRuntime {
  return {
    token: 0,
    controller: null,
    active: false,
    downloadingFileId: null,
    failedFileIds: [],
    error: null,
    progressBytes: 0,
  };
}

function generateId(): string {
  const cryptoApi = globalThis.crypto;
  if (cryptoApi && typeof cryptoApi.randomUUID === "function") {
    return cryptoApi.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

/**
 * Foreground storage/sync controller for one principal in one application
 * instance. The UI must await open() before showing any collection and call
 * setActiveCollection() so launch/visibility/online checks know which saved
 * collection to refresh.
 */
export class OfflineSyncClient {
  private readonly instanceId: string;
  private readonly principalId: string;
  private readonly source: OfflineSnapshotSource;
  private readonly fileSource?: OfflineFileSource;
  private readonly providedStore?: OfflineStore;
  private readonly indexedDBFactory?: IDBFactory;
  private readonly databaseName?: string;
  private readonly now: () => Date;
  private readonly snapshotTimeoutMs: number;

  private store: OfflineStore | null = null;
  private ownsStore = false;
  private opened = false;
  private closed = false;
  private generation: number | null = null;
  private activeCollectionId: string | null = null;
  private nextToken = 0;
  private nextStagingId = 0;

  private readonly runtime = new Map<string, RuntimeState>();
  private readonly fileRuntime = new Map<string, FileSyncRuntime>();
  private readonly listeners = new Set<(collectionId: string) => void>();
  private readonly pending = new Set<Promise<unknown>>();
  private stopLifecycle: (() => void) | null = null;

  constructor(options: OfflineSyncClientOptions) {
    if (!options.instanceId.trim()) {
      throw new Error("instanceId is required");
    }
    if (!options.principalId.trim()) {
      throw new Error("principalId is required");
    }
    this.instanceId = options.instanceId;
    this.principalId = options.principalId;
    this.source = options.source;
    this.fileSource = options.fileSource;
    this.providedStore = options.store;
    this.indexedDBFactory = options.indexedDB;
    this.databaseName = options.databaseName;
    this.now = options.now ?? (() => new Date());
    this.snapshotTimeoutMs = Math.max(1, options.snapshotTimeoutMs ?? DEFAULT_SNAPSHOT_TIMEOUT_MS);
  }

  async open(): Promise<void> {
    if (this.opened) {
      return;
    }
    if (this.closed) {
      throw new Error("offline client is closed");
    }

    if (this.providedStore) {
      this.store = this.providedStore;
      this.ownsStore = false;
    } else {
      this.store = await OfflineStore.open({
        indexedDB: this.indexedDBFactory,
        databaseName: this.databaseName,
      });
      this.ownsStore = true;
    }

    try {
      this.generation = await this.store.activatePrincipal(this.instanceId, this.principalId);
    } catch (error) {
      if (this.ownsStore) {
        this.store.close();
      }
      this.store = null;
      throw error;
    }
    this.opened = true;
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.stopLifecycle?.();
    this.stopLifecycle = null;
    const collectionIds = new Set<string>([...this.runtime.keys(), ...this.fileRuntime.keys()]);
    for (const collectionId of collectionIds) {
      this.cancelInFlight(collectionId);
    }
    if (this.ownsStore) {
      this.store?.close();
    }
    this.store = null;
    this.listeners.clear();
    this.pending.clear();
  }

  subscribe(listener: (collectionId: string) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  setActiveCollection(collectionId: string | null): void {
    this.activeCollectionId = collectionId;
  }

  getActiveCollectionId(): string | null {
    return this.activeCollectionId;
  }

  private emit(collectionId: string): void {
    for (const listener of this.listeners) {
      try {
        listener(collectionId);
      } catch {
        // A broken UI listener must not break storage/sync.
      }
    }
  }

  private scope(collectionId: string): OfflineScope {
    return {
      instanceId: this.instanceId,
      principalId: this.principalId,
      collectionId,
    };
  }

  private requireStore(): OfflineStore {
    if (!this.opened || !this.store) {
      throw new Error("offline client is not open");
    }
    return this.store;
  }

  private runtimeFor(collectionId: string): RuntimeState {
    let runtime = this.runtime.get(collectionId);
    if (!runtime) {
      runtime = newRuntimeState();
      this.runtime.set(collectionId, runtime);
    }
    return runtime;
  }

  private fileRuntimeFor(collectionId: string): FileSyncRuntime {
    let runtime = this.fileRuntime.get(collectionId);
    if (!runtime) {
      runtime = newFileSyncRuntime();
      this.fileRuntime.set(collectionId, runtime);
    }
    return runtime;
  }

  private abortFileSync(collectionId: string): void {
    const runtime = this.fileRuntimeFor(collectionId);
    runtime.token += 1;
    if (runtime.controller) {
      runtime.controller.abort();
      runtime.controller = null;
    }
    runtime.active = false;
    runtime.downloadingFileId = null;
    runtime.progressBytes = 0;
  }

  private track<T>(promise: Promise<T>): Promise<T> {
    this.pending.add(promise);
    void promise.finally(() => {
      this.pending.delete(promise);
    });
    return promise;
  }

  async waitForIdle(): Promise<void> {
    while (this.pending.size > 0) {
      await Promise.allSettled([...this.pending]);
    }
  }

  private cancelInFlight(collectionId: string): void {
    const runtime = this.runtimeFor(collectionId);
    if (runtime.controller) {
      runtime.controller.abort();
      runtime.controller = null;
    }
    runtime.token = ++this.nextToken;
    runtime.syncing = false;
    this.abortFileSync(collectionId);
  }

  /** Explicit user action to save a collection for offline reading. */
  saveCollection(collectionId: string): Promise<SnapshotCheckOutcome> {
    return this.track(this.runSnapshotCheck(collectionId, "save"));
  }

  /** Foreground check/update for an already saved collection. */
  refreshCollection(collectionId: string): Promise<SnapshotCheckOutcome> {
    return this.track(this.runSnapshotCheck(collectionId, "refresh"));
  }

  private async runSnapshotCheck(collectionId: string, mode: "save" | "refresh"): Promise<SnapshotCheckOutcome> {
    const store = this.requireStore();
    const scope = this.scope(collectionId);

    const runtime = this.runtimeFor(collectionId);
    this.cancelInFlight(collectionId);
    const controller = new AbortController();
    const token = ++this.nextToken;
    runtime.controller = controller;
    runtime.token = token;
    runtime.syncing = true;
    runtime.forcedOffline = false;
    this.emit(collectionId);

    try {
      const base = await store.beginSnapshotCheck(scope);
      if (!base || base.generation !== this.generation) {
        return { kind: "skipped", reason: "principal_changed" };
      }
      if (mode === "refresh" && !base.copy) {
        return { kind: "skipped", reason: "not_saved" };
      }

      const outcome = await this.executeSnapshotCheck(collectionId, base, token, controller);
      if (runtime.token === token) {
        runtime.lastOutcome = outcome;
        if (outcome.kind === "confirmed" && outcome.applied) {
          runtime.forcedOffline = false;
          runtime.finalRefusal = false;
          if (this.fileSource) {
            void this.startFileSync(collectionId);
          }
        } else if (outcome.kind === "final_refusal" && outcome.applied) {
          runtime.finalRefusal = true;
        }
        this.emit(collectionId);
      }
      return outcome;
    } finally {
      if (runtime.token === token) {
        runtime.syncing = false;
        runtime.controller = null;
        this.emit(collectionId);
      }
    }
  }

  private async executeSnapshotCheck(
    collectionId: string,
    base: OfflineUpdateBase,
    token: number,
    controller: AbortController
  ): Promise<SnapshotCheckOutcome> {
    const store = this.requireStore();
    const scope = this.scope(collectionId);
    const runtime = this.runtimeFor(collectionId);

    let outcome: SnapshotOutcome;
    let timedOut = false;
    const timeout = setTimeout(() => {
      if (runtime.token === token) {
        timedOut = true;
        controller.abort();
      }
    }, this.snapshotTimeoutMs);
    try {
      const response = await this.source.fetchSnapshot(collectionId, { signal: controller.signal });
      if (runtime.token !== token) {
        return { kind: "skipped", reason: "superseded" };
      }
      outcome = await classifySnapshotResponse(response, collectionId);
    } catch (error) {
      if (runtime.token !== token) {
        return { kind: "skipped", reason: "superseded" };
      }
      const reason = timedOut ? "timeout" : isAbortError(error) ? "aborted" : "network_error";
      return { kind: "unknown", reason };
    } finally {
      clearTimeout(timeout);
    }

    if (runtime.token !== token) {
      return { kind: "skipped", reason: "superseded" };
    }

    if (outcome.kind === "confirmed") {
      const stagingId = `snapshot-${++this.nextStagingId}-${generateId()}`;
      const nowIso = this.now().toISOString();
      try {
        const staged = await store.stageSnapshot(scope, stagingId, outcome.snapshot, base, nowIso);
        if (!staged) {
          return { kind: "skipped", reason: "superseded" };
        }
      } catch {
        return { kind: "unknown", reason: "storage_error" };
      }

      if (runtime.token !== token) {
        await store.deleteStaging(scope, stagingId).catch(() => undefined);
        return { kind: "skipped", reason: "superseded" };
      }

      try {
        const published = await store.publishStagedSnapshot(scope, stagingId, base, this.now().toISOString());
        if (!published.applied) {
          return {
            kind: "skipped",
            reason: published.reason === "principal_changed" ? "principal_changed" : "superseded",
          };
        }
      } catch {
        await store.deleteStaging(scope, stagingId).catch(() => undefined);
        return { kind: "unknown", reason: "storage_error" };
      }

      return { kind: "confirmed", snapshot: outcome.snapshot, applied: true };
    }

    if (outcome.kind === "temporary_refusal") {
      try {
        const applied = await store.applyTemporaryRefusal(scope, outcome.code, base, this.now().toISOString());
        if (!applied.applied) {
          return {
            kind: "skipped",
            reason: applied.reason === "principal_changed" ? "principal_changed" : "superseded",
          };
        }
      } catch {
        return { kind: "unknown", reason: "storage_error" };
      }
      return { kind: "temporary_refusal", code: outcome.code, applied: true };
    }

    if (outcome.kind === "final_refusal") {
      try {
        const applied = await store.applyFinalRefusal(scope, base);
        if (!applied.applied) {
          return {
            kind: "skipped",
            reason: applied.reason === "principal_changed" ? "principal_changed" : "superseded",
          };
        }
      } catch {
        return { kind: "unknown", reason: "storage_error" };
      }
      return { kind: "final_refusal", code: outcome.code, applied: true };
    }

    if (outcome.kind === "session_unverified") {
      return { kind: "session_unverified" };
    }
    if (outcome.kind === "invalid_request") {
      return { kind: "invalid_request" };
    }
    return {
      kind: "unknown",
      reason: outcome.reason,
      ...(outcome.status !== undefined ? { status: outcome.status } : {}),
      ...(outcome.retryAfter !== undefined ? { retryAfter: outcome.retryAfter } : {}),
    };
  }

  async setFileSelection(collectionId: string, selection: OfflineFileSelection): Promise<string[]> {
    const store = this.requireStore();
    this.abortFileSync(collectionId);
    const result = await store.updateFileSelection(this.scope(collectionId), selection);
    if (result.applied) {
      this.emit(collectionId);
      if (this.fileSource) {
        void this.startFileSync(collectionId);
      }
    }
    return result.removedFileIds;
  }

  /** Start or resume downloading required files for a saved collection. */
  syncFiles(collectionId: string): Promise<OfflineFileSyncOutcome> {
    return this.startFileSync(collectionId);
  }

  /** Cancel the active file transfer; a late response cannot commit after this. */
  cancelFileSync(collectionId: string): void {
    this.abortFileSync(collectionId);
    const runtime = this.fileRuntimeFor(collectionId);
    runtime.failedFileIds = [];
    runtime.error = null;
    this.emit(collectionId);
  }

  private startFileSync(collectionId: string): Promise<OfflineFileSyncOutcome> {
    return this.track(this.runFileSync(collectionId));
  }

  private async runFileSync(collectionId: string): Promise<OfflineFileSyncOutcome> {
    const store = this.requireStore();
    const scope = this.scope(collectionId);
    const fileRuntime = this.fileRuntimeFor(collectionId);
    if (fileRuntime.controller) {
      fileRuntime.controller.abort();
      fileRuntime.controller = null;
    }
    fileRuntime.token += 1;
    const token = fileRuntime.token;
    const controller = new AbortController();
    fileRuntime.controller = controller;
    fileRuntime.active = true;
    fileRuntime.downloadingFileId = null;
    fileRuntime.failedFileIds = [];
    fileRuntime.error = null;
    fileRuntime.progressBytes = 0;
    const current = () => fileRuntime.token === token && !controller.signal.aborted;
    const emit = () => {
      if (current()) {
        this.emit(collectionId);
      }
    };
    emit();

    const source = this.fileSource ?? new HttpOfflineFileSource();
    let downloaded = 0;
    let skipped = 0;
    let result: OfflineFileSyncOutcome | null = null;

    try {
      const read = await store.readCollection(scope);
      if (!current()) {
        return { kind: "skipped", reason: "superseded" };
      }
      if (!read.active) {
        return { kind: "skipped", reason: "principal_changed" };
      }
      if (!read.copy) {
        return { kind: "skipped", reason: "not_saved" };
      }
      if (read.copy.visibility !== "visible") {
        return { kind: "skipped", reason: "hidden" };
      }

      const snapshot = read.copy.snapshot;
      const required = requiredOfflineFileIds(snapshot, read.copy.selection);
      const committed = new Set(read.committedFiles.map(file => file.fileId));
      const missing = required.filter(fileId => !committed.has(fileId));
      if (missing.length === 0) {
        return { kind: "completed", downloaded: 0, skipped: 0 };
      }

      const updateToken: OfflineUpdateToken = {
        generation: read.generation ?? 0,
        revision: read.revision,
        sequence: read.sequence,
      };

      for (const fileId of missing) {
        if (!current()) {
          return { kind: "skipped", reason: "superseded" };
        }
        const attachment = findSnapshotAttachment(snapshot, fileId);
        if (!attachment || attachment.externalLink) {
          skipped += 1;
          continue;
        }

        fileRuntime.downloadingFileId = fileId;
        fileRuntime.progressBytes = 0;
        emit();

        let response: Response;
        try {
          response = await source.fetchFile(collectionId, fileId, { signal: controller.signal });
        } catch (error) {
          if (!current()) {
            return { kind: "skipped", reason: "superseded" };
          }
          const reason = isAbortError(error) ? "aborted" : "network_error";
          const runtime = this.runtimeFor(collectionId);
          runtime.lastOutcome = { kind: "unknown", reason };
          this.markFileFailed(fileRuntime, fileId, "interrupted");
          result = { kind: "interrupted", reason };
          this.emit(collectionId);
          break;
        }

        if (!current()) {
          return { kind: "skipped", reason: "superseded" };
        }

        const outcome = await classifyFileResponse(response, attachment, {
          signal: controller.signal,
          onProgress: bytes => {
            if (fileRuntime.token !== token) {
              return;
            }
            fileRuntime.progressBytes = bytes;
            this.emit(collectionId);
          },
        });

        if (!current()) {
          return { kind: "skipped", reason: "superseded" };
        }

        if (outcome.kind === "completed") {
          try {
            const committedResult = await store.commitFileSuccess(
              scope,
              {
                fileId,
                blob: outcome.blob,
                mimeType: outcome.mimeType,
                sizeBytes: outcome.sizeBytes,
                kind: attachment.kind,
                ...(attachment.parentAttachmentId !== undefined
                  ? { parentAttachmentId: attachment.parentAttachmentId }
                  : {}),
                snapshotVersion: snapshot.snapshotVersion,
                committedAt: this.now().toISOString(),
              },
              { generation: updateToken.generation }
            );
            if (!committedResult.applied) {
              if (!current()) {
                return { kind: "skipped", reason: "superseded" };
              }
              result = { kind: "skipped", reason: "superseded" };
              break;
            }
          } catch (error) {
            if (!current()) {
              return { kind: "skipped", reason: "superseded" };
            }
            if (isQuotaExceededError(error)) {
              this.markFileFailed(fileRuntime, fileId, "quota_exceeded");
              result = { kind: "quota_exceeded" };
            } else {
              this.markFileFailed(fileRuntime, fileId, "interrupted");
              result = { kind: "interrupted", reason: "storage_error" };
            }
            break;
          }

          downloaded += 1;
          fileRuntime.downloadingFileId = null;
          fileRuntime.progressBytes = 0;
          const runtime = this.runtimeFor(collectionId);
          runtime.lastOutcome = { kind: "confirmed", snapshot, applied: true };
          runtime.forcedOffline = false;
          runtime.finalRefusal = false;
          emit();
          continue;
        }

        if (outcome.kind === "temporary_refusal") {
          let applied = false;
          try {
            const application = await store.applyTemporaryRefusal(
              scope,
              outcome.code,
              updateToken,
              this.now().toISOString()
            );
            applied = application.applied;
            if (applied) {
              const runtime = this.runtimeFor(collectionId);
              runtime.lastOutcome = { kind: "temporary_refusal", code: outcome.code, applied: true };
              fileRuntime.error = "temporary_refusal";
              this.emit(collectionId);
            }
          } catch {
            applied = false;
          }
          result = applied
            ? { kind: "temporary_refusal", code: outcome.code, applied }
            : { kind: "skipped", reason: "superseded" };
          break;
        }

        if (outcome.kind === "final_refusal") {
          let applied = false;
          try {
            const application = await store.applyFinalRefusal(scope, updateToken);
            applied = application.applied;
            if (applied) {
              const runtime = this.runtimeFor(collectionId);
              runtime.finalRefusal = true;
              runtime.lastOutcome = { kind: "final_refusal", code: outcome.code, applied: true };
              fileRuntime.error = "final_refusal";
              this.emit(collectionId);
            }
          } catch {
            applied = false;
          }
          result = applied
            ? { kind: "final_refusal", code: outcome.code, applied }
            : { kind: "skipped", reason: "superseded" };
          break;
        }

        if (outcome.kind === "session_unverified") {
          const runtime = this.runtimeFor(collectionId);
          runtime.lastOutcome = { kind: "session_unverified" };
          fileRuntime.error = "session_unverified";
          result = { kind: "session_unverified" };
          this.emit(collectionId);
          break;
        }

        if (outcome.kind === "file_unavailable") {
          this.markFileFailed(fileRuntime, fileId, "file_unavailable");
          result = { kind: "file_unavailable" };
          break;
        }

        if (outcome.kind === "invalid_request") {
          this.markFileFailed(fileRuntime, fileId, "invalid_request");
          result = { kind: "invalid_request" };
          break;
        }

        const runtime = this.runtimeFor(collectionId);
        runtime.lastOutcome = outcome;
        this.markFileFailed(fileRuntime, fileId, "interrupted");
        result = { kind: "interrupted", reason: outcome.reason };
        this.emit(collectionId);
        break;
      }

      return result ?? { kind: "completed", downloaded, skipped };
    } finally {
      if (fileRuntime.token === token) {
        fileRuntime.active = false;
        fileRuntime.controller = null;
        fileRuntime.downloadingFileId = null;
        fileRuntime.progressBytes = 0;
        this.emit(collectionId);
      }
    }
  }

  private markFileFailed(runtime: FileSyncRuntime, fileId: string, error: OfflineFileSyncError): void {
    if (!runtime.failedFileIds.includes(fileId)) {
      runtime.failedFileIds = [...runtime.failedFileIds, fileId];
    }
    runtime.error = error;
  }

  async removeCollection(collectionId: string): Promise<void> {
    const store = this.requireStore();
    this.cancelInFlight(collectionId);
    const fileRuntime = this.fileRuntimeFor(collectionId);
    fileRuntime.failedFileIds = [];
    fileRuntime.error = null;
    await store.removeCollection(this.scope(collectionId));
    const runtime = this.runtimeFor(collectionId);
    runtime.lastOutcome = null;
    runtime.forcedOffline = false;
    runtime.finalRefusal = false;
    this.emit(collectionId);
  }

  /** Explicit sign-out: clears every copy of this principal even without network. */
  async logout(): Promise<void> {
    const store = this.requireStore();
    const collectionIds = new Set<string>([...this.runtime.keys(), ...this.fileRuntime.keys()]);
    if (this.activeCollectionId) {
      collectionIds.add(this.activeCollectionId);
    }
    for (const collectionId of collectionIds) {
      this.cancelInFlight(collectionId);
    }
    this.runtime.clear();
    this.fileRuntime.clear();
    await store.clearPrincipal(this.instanceId, this.principalId);
    for (const collectionId of collectionIds) {
      this.emit(collectionId);
    }
  }

  async getState(collectionId: string): Promise<OfflineCollectionState> {
    const store = this.requireStore();
    const read = await store.readCollection(this.scope(collectionId));
    const runtime = this.runtime.get(collectionId) ?? newRuntimeState();
    const fileRuntime = this.fileRuntime.get(collectionId) ?? newFileSyncRuntime();
    const copy = read.active ? read.copy : null;
    const selection = copy?.selection ?? DEFAULT_FILE_SELECTION;
    const required = copy ? requiredOfflineFileIds(copy.snapshot, selection) : [];
    const committedSet = new Set(read.committedFileIds);
    const committedCount = required.filter(id => committedSet.has(id)).length;
    const dataReady = copy !== null && copy.schemaVersion === OFFLINE_SCHEMA_VERSION;
    const filesReady = dataReady && committedCount === required.length;
    const visible = copy?.visibility === "visible";
    const readAvailable = read.active && copy !== null && visible;

    const requiredAttachments: OfflineSnapshotAttachment[] = copy ? requiredOfflineFiles(copy.snapshot, selection) : [];
    const committedSizes = new Map(read.committedFiles.map(file => [file.fileId, file.sizeBytes]));
    let downloadedBytes = 0;
    let requiredBytes = 0;
    for (const attachment of requiredAttachments) {
      const committedSize = committedSizes.get(attachment.id);
      if (committedSize !== undefined) {
        downloadedBytes += committedSize;
        requiredBytes += committedSize;
      } else {
        requiredBytes += Math.max(0, attachment.sizeBytes);
      }
    }
    if (fileRuntime.active && fileRuntime.downloadingFileId && fileRuntime.progressBytes > 0) {
      downloadedBytes += fileRuntime.progressBytes;
      const currentAttachment = requiredAttachments.find(entry => entry.id === fileRuntime.downloadingFileId);
      if (currentAttachment && currentAttachment.sizeBytes < fileRuntime.progressBytes) {
        requiredBytes += fileRuntime.progressBytes - currentAttachment.sizeBytes;
      }
    }

    let status: OfflineDisplayStatus = "offline";
    if (read.active && (runtime.syncing || fileRuntime.active)) {
      status = "syncing";
    } else if (read.active && readAvailable && runtime.lastOutcome?.kind === "confirmed" && !runtime.forcedOffline) {
      status = "online";
    }

    let accessStatus: OfflineAccessStatus = "unverified";
    if (copy?.visibility === "hidden") {
      accessStatus = "temporary_refusal";
    } else if (runtime.finalRefusal && read.active && copy === null) {
      accessStatus = "final_refusal";
    } else if (
      runtime.lastOutcome &&
      (runtime.lastOutcome.kind === "session_unverified" ||
        runtime.lastOutcome.kind === "unknown" ||
        runtime.lastOutcome.kind === "invalid_request" ||
        runtime.lastOutcome.kind === "skipped")
    ) {
      accessStatus = "unverified";
    } else if (readAvailable) {
      accessStatus = "confirmed";
    }

    return {
      collectionId,
      status,
      saved: read.active && copy !== null,
      principalActive: read.active,
      visibility: read.active && copy ? copy.visibility : null,
      readAvailable,
      dataReady,
      filesReady,
      accessStatus,
      hiddenReason: read.active && copy ? copy.hiddenReason : null,
      syncing: read.active && runtime.syncing,
      snapshotVersion: copy?.snapshotVersion ?? null,
      capturedAt: copy?.capturedAt ?? null,
      confirmedAt: copy?.lastConfirmedAt ?? null,
      requiredFileCount: required.length,
      committedFileCount: committedCount,
      filesSyncing: read.active && fileRuntime.active,
      downloadedBytes,
      requiredBytes,
      downloadingFileId: read.active && fileRuntime.active ? fileRuntime.downloadingFileId : null,
      failedFileIds: read.active ? [...fileRuntime.failedFileIds] : [],
      fileSyncError: read.active ? fileRuntime.error : null,
      lastOutcome: runtime.lastOutcome?.kind ?? null,
    };
  }

  async listSavedCollectionIds(): Promise<string[]> {
    const store = this.requireStore();
    return store.listSavedCollectionIds(this.instanceId, this.principalId);
  }

  async getCommittedFiles(collectionId: string): Promise<StoredOfflineFileSummary[]> {
    const store = this.requireStore();
    const read = await store.readCollection(this.scope(collectionId));
    return read.active ? read.committedFiles : [];
  }

  async getFileSelection(collectionId: string): Promise<OfflineFileSelection | null> {
    const store = this.requireStore();
    const read = await store.readCollection(this.scope(collectionId));
    return read.active && read.copy ? read.copy.selection : null;
  }

  async getVisibleSnapshot(collectionId: string): Promise<OfflineSnapshotV1 | null> {
    const store = this.requireStore();
    const read = await store.readCollection(this.scope(collectionId));
    if (!read.active || !read.copy || read.copy.visibility !== "visible") {
      return null;
    }
    return read.copy.snapshot;
  }

  async getFile(collectionId: string, fileId: string): Promise<StoredOfflineFile | null> {
    const store = this.requireStore();
    return store.readFile(this.scope(collectionId), fileId);
  }

  private async refreshActiveSavedCollection(): Promise<SnapshotCheckOutcome | null> {
    if (!this.opened) {
      return null;
    }
    const collectionId = this.activeCollectionId;
    if (!collectionId) {
      return null;
    }
    return this.refreshCollection(collectionId);
  }

  /** Launch/open foreground check. */
  handleLaunch(): Promise<SnapshotCheckOutcome | null> {
    return this.refreshActiveSavedCollection();
  }

  /**
   * Reconnect handler. The browser event only triggers a real server check;
   * it never marks the app online by itself.
   */
  handleOnline(): Promise<SnapshotCheckOutcome | null> {
    return this.refreshActiveSavedCollection();
  }

  handlePageShow(): Promise<SnapshotCheckOutcome | null> {
    return this.refreshActiveSavedCollection();
  }

  handleVisibilityVisible(): Promise<SnapshotCheckOutcome | null> {
    return this.refreshActiveSavedCollection();
  }

  handleOffline(): void {
    const collectionId = this.activeCollectionId;
    const ids = new Set<string>(collectionId ? [collectionId] : []);
    for (const id of this.runtime.keys()) {
      ids.add(id);
    }
    for (const id of this.fileRuntime.keys()) {
      ids.add(id);
    }
    for (const id of ids) {
      const fileRuntime = this.fileRuntime.get(id);
      if (fileRuntime?.active) {
        this.abortFileSync(id);
        fileRuntime.error = "interrupted";
      }
      const runtime = this.runtimeFor(id);
      if (runtime.controller || runtime.syncing) {
        // Returning to the app without connectivity can leave a foreground
        // snapshot request hanging on mobile WebKit; cancel it so the status
        // falls back to "offline" instead of spinning forever.
        runtime.controller?.abort();
        runtime.controller = null;
        runtime.token = ++this.nextToken;
        runtime.syncing = false;
      }
      runtime.forcedOffline = true;
      this.emit(id);
    }
  }

  /**
   * Register foreground lifecycle listeners: launch, returning to the app,
   * and connectivity restoration. The returned function removes them.
   */
  startLifecycle(environment: OfflineLifecycleEnvironment = {}): () => void {
    this.stopLifecycle?.();

    const win =
      environment.window ?? (typeof window !== "undefined" ? (window as unknown as OfflineEventTarget) : undefined);
    const doc =
      environment.document ??
      (typeof document !== "undefined" ? (document as unknown as OfflineDocumentTarget) : undefined);
    const isOnline = environment.isOnline ?? (() => typeof navigator === "undefined" || navigator.onLine !== false);

    const runForegroundCheck = (check: () => Promise<SnapshotCheckOutcome | null>): void => {
      if (!isOnline()) {
        this.handleOffline();
        return;
      }
      void check();
    };
    const onOnline = () => {
      void this.handleOnline();
    };
    const onOffline = () => {
      this.handleOffline();
    };
    const onPageShow = () => {
      runForegroundCheck(() => this.handlePageShow());
    };
    const onVisibilityChange = () => {
      if (doc?.visibilityState === "visible") {
        runForegroundCheck(() => this.handleVisibilityVisible());
      }
    };

    win?.addEventListener("online", onOnline);
    win?.addEventListener("offline", onOffline);
    win?.addEventListener("pageshow", onPageShow);
    doc?.addEventListener("visibilitychange", onVisibilityChange);

    const stop = () => {
      win?.removeEventListener("online", onOnline);
      win?.removeEventListener("offline", onOffline);
      win?.removeEventListener("pageshow", onPageShow);
      doc?.removeEventListener("visibilitychange", onVisibilityChange);
    };
    this.stopLifecycle = stop;

    runForegroundCheck(() => this.handleLaunch());
    return stop;
  }
}

export function createOfflineSyncClient(options: OfflineSyncClientOptions): OfflineSyncClient {
  return new OfflineSyncClient(options);
}

export { HttpOfflineSnapshotSource };
