import { createUuid } from "../api/idempotency";
import {
  classifyCommandResponse,
  computeRetryDelayMs,
  DEFAULT_RETRY_BASE_DELAY_MS,
  DEFAULT_RETRY_MAX_DELAY_MS,
  type OfflineCommandSendOutcome,
} from "./command-outcome";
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
  HttpOfflineCommandSource,
  HttpOfflineFileSource,
  HttpOfflineSnapshotSource,
  type OfflineCommandSource,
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
  type OfflineWritePauseReason,
  type SnapshotCheckOutcome,
  type SnapshotOutcome,
} from "./types";
import {
  isOfflineCommandType,
  type OfflineWriteAvailability,
  type OfflineWriteAvailabilityOptions,
  type OfflineWriteBlockedReason,
} from "./write-interface";
import {
  hasCompleteWritePreparedSnapshot,
  EMPTY_QUEUE_COUNTS,
  isAcceptedResult,
  OFFLINE_OPERATION_VERSION,
  isJsonRecord,
  readWriteBasis,
  type AcceptServerStateResult,
  type DiscardOfflineOperationResult,
  type OfflineCommandEnvelope,
  type OfflineLocalView,
  type OfflineNewOperation,
  type OfflineOperationDraft,
  type OfflineOperationError,
  type OfflineOutgoingFileInput,
  type OfflineQueueSummary,
  type OfflineWorkLease,
  type OfflineWriteBasis,
  type OfflineWriteFailure,
  type OfflineWriteSnapshot,
  type SaveOfflineOperationResult,
  type StoredOfflineOperation,
  type TransferOfflineOperationsResult,
} from "./write-queue";

export interface OfflineSyncClientOptions {
  instanceId: string;
  principalId: string;
  source: OfflineSnapshotSource;
  /** File bytes transport. When provided, confirmed snapshots start file sync automatically. */
  fileSource?: OfflineFileSource;
  /** Command route transport for queued offline writes. */
  commandSource?: OfflineCommandSource;
  store?: OfflineStore;
  indexedDB?: IDBFactory;
  databaseName?: string;
  now?: () => Date;
  /** Monotonic clock in epoch milliseconds for leases and retry delays. */
  nowMs?: () => number;
  /** Stable per-tab lease owner identifier; generated when omitted. */
  ownerId?: string;
  /** Cross-tab operation lease duration before another tab may take over. */
  leaseTtlMs?: number;
  /** Upper bound for one command request before retry with the same ID. */
  commandTimeoutMs?: number;
  retryBaseDelayMs?: number;
  retryMaxDelayMs?: number;
  /** Connectivity probe before automatic sending; defaults to navigator.onLine. */
  isOnline?: () => boolean;
  /** Whether a successful local save triggers an immediate foreground send. */
  autoSync?: boolean;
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
const DEFAULT_COMMAND_TIMEOUT_MS = 30_000;
const DEFAULT_LEASE_TTL_MS = 30_000;
const MAX_WRITE_PASS_ITERATIONS = 100;

interface WriteInflightEntry {
  controller: AbortController;
  lease: OfflineWorkLease;
  abortReason: "close" | "removed" | "offline" | "timeout" | "lease_lost" | "barrier" | null;
  abortError: OfflineOperationError | null;
  renewTimer: ReturnType<typeof setInterval> | null;
  timeout: ReturnType<typeof setTimeout> | null;
}

interface WriteRuntime {
  running: Promise<void> | null;
  rerun: boolean;
  runningBackground: boolean;
  attempts: Map<string, number>;
  nextAttemptAt: Map<string, number>;
  timers: Map<string, ReturnType<typeof setTimeout>>;
  inflight: Map<string, WriteInflightEntry>;
  membershipStoppedBasis: string | null;
}

function newWriteRuntime(): WriteRuntime {
  return {
    running: null,
    rerun: false,
    runningBackground: false,
    attempts: new Map(),
    nextAttemptAt: new Map(),
    timers: new Map(),
    inflight: new Map(),
    membershipStoppedBasis: null,
  };
}

function writeBasisKey(basis: Pick<OfflineWriteBasis, "membershipId" | "instanceEpoch">): string {
  return `${basis.instanceEpoch}|${basis.membershipId}`;
}

const CROSS_TAB_CHANNEL = "thingatlas-offline-sync";
const CROSS_TAB_STORAGE_KEY = "thingatlas-offline-purge";

interface CrossTabPurgeMessage {
  kind: "purge_principal" | "purge_collection";
  instanceId: string;
  principalId: string;
  collectionId?: string;
  sourceId: string;
  nonce: string;
}

interface RuntimeState {
  token: number;
  syncing: boolean;
  controller: AbortController | null;
  lastOutcome: SnapshotCheckOutcome | null;
  forcedOffline: boolean;
  finalRefusal: boolean;
  confirmAfterWrites: boolean;
  /** Incremented on every accepted write so older snapshot checks cannot confirm it. */
  acceptedWriteEpoch: number;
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
    confirmAfterWrites: false,
    acceptedWriteEpoch: 0,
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

function defaultIsOnline(): boolean {
  return typeof navigator === "undefined" || navigator.onLine !== false;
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
  private readonly commandSource: OfflineCommandSource;
  private readonly providedStore?: OfflineStore;
  private readonly indexedDBFactory?: IDBFactory;
  private readonly databaseName?: string;
  private readonly now: () => Date;
  private readonly nowMs: () => number;
  private readonly ownerId: string;
  private readonly leaseTtlMs: number;
  private readonly commandTimeoutMs: number;
  private readonly retryBaseDelayMs: number;
  private readonly retryMaxDelayMs: number;
  private readonly isOnline: () => boolean;
  private readonly autoSync: boolean;
  private readonly snapshotTimeoutMs: number;

  private readonly tabId = createUuid();
  private crossTabChannel: BroadcastChannel | null = null;
  private storageListener: ((event: StorageEvent) => void) | null = null;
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
  private readonly writeRuntime = new Map<string, WriteRuntime>();
  private readonly listeners = new Set<(collectionId: string) => void>();
  private readonly pending = new Set<Promise<unknown>>();
  private stopLifecycle: (() => void) | null = null;
  private sessionPaused = false;
  private offlineEvent = false;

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
    this.commandSource = options.commandSource ?? new HttpOfflineCommandSource();
    this.providedStore = options.store;
    this.indexedDBFactory = options.indexedDB;
    this.databaseName = options.databaseName;
    this.now = options.now ?? (() => new Date());
    this.nowMs = options.nowMs ?? (() => this.now().getTime());
    this.ownerId = options.ownerId ?? `tab-${createUuid()}`;
    this.leaseTtlMs = Math.max(1, options.leaseTtlMs ?? DEFAULT_LEASE_TTL_MS);
    this.commandTimeoutMs = Math.max(1, options.commandTimeoutMs ?? DEFAULT_COMMAND_TIMEOUT_MS);
    this.retryBaseDelayMs = Math.max(1, options.retryBaseDelayMs ?? DEFAULT_RETRY_BASE_DELAY_MS);
    this.retryMaxDelayMs = Math.max(this.retryBaseDelayMs, options.retryMaxDelayMs ?? DEFAULT_RETRY_MAX_DELAY_MS);
    this.isOnline = options.isOnline ?? defaultIsOnline;
    this.autoSync = options.autoSync ?? true;
    this.snapshotTimeoutMs = Math.max(1, options.snapshotTimeoutMs ?? DEFAULT_SNAPSHOT_TIMEOUT_MS);
    this.setupCrossTab();
  }

  private setupCrossTab(): void {
    if (typeof window === "undefined") {
      return;
    }
    if (typeof BroadcastChannel !== "undefined") {
      try {
        const channel = new BroadcastChannel(CROSS_TAB_CHANNEL);
        channel.onmessage = event => this.handlePurgeMessage(event.data);
        this.crossTabChannel = channel;
      } catch {
        this.crossTabChannel = null;
      }
    }
    if (typeof window.addEventListener === "function") {
      const listener = (event: StorageEvent) => {
        if (event.key !== CROSS_TAB_STORAGE_KEY || !event.newValue) {
          return;
        }
        try {
          this.handlePurgeMessage(JSON.parse(event.newValue));
        } catch {
          // Ignore malformed cross-tab hints.
        }
      };
      window.addEventListener("storage", listener);
      this.storageListener = listener;
    }
  }

  private broadcastPurge(collectionId?: string): void {
    const message: CrossTabPurgeMessage = {
      kind: collectionId ? "purge_collection" : "purge_principal",
      instanceId: this.instanceId,
      principalId: this.principalId,
      ...(collectionId ? { collectionId } : {}),
      sourceId: this.tabId,
      nonce: createUuid(),
    };
    if (this.crossTabChannel) {
      try {
        this.crossTabChannel.postMessage(message);
      } catch {
        // A closed channel must not block local purge.
      }
    }
    if (typeof localStorage !== "undefined") {
      try {
        localStorage.setItem(CROSS_TAB_STORAGE_KEY, JSON.stringify(message));
      } catch {
        // Storage may be unavailable in private modes.
      }
    }
  }

  private handlePurgeMessage(value: unknown): void {
    if (!isJsonRecord(value) || value.sourceId === this.tabId) {
      return;
    }
    if (value.instanceId !== this.instanceId || value.principalId !== this.principalId) {
      return;
    }
    if (value.kind === "purge_collection" && typeof value.collectionId === "string") {
      this.applyExternalPurge(value.collectionId);
    } else if (value.kind === "purge_principal") {
      this.applyExternalPurge();
    }
  }

  private applyExternalPurge(collectionId?: string): void {
    if (this.closed) {
      return;
    }
    const ids = new Set<string>();
    if (collectionId) {
      ids.add(collectionId);
    } else {
      for (const id of this.runtime.keys()) ids.add(id);
      for (const id of this.fileRuntime.keys()) ids.add(id);
      for (const id of this.writeRuntime.keys()) ids.add(id);
      if (this.activeCollectionId) ids.add(this.activeCollectionId);
    }
    for (const id of ids) {
      this.cancelInFlight(id);
      this.cancelCollectionWrites(id, collectionId ? "removed" : "close");
      if (collectionId) {
        const fileRuntime = this.fileRuntime.get(id);
        if (fileRuntime) {
          fileRuntime.failedFileIds = [];
          fileRuntime.error = null;
        }
      }
    }
    if (!collectionId) {
      this.runtime.clear();
      this.fileRuntime.clear();
      this.writeRuntime.clear();
      this.sessionPaused = false;
      this.offlineEvent = false;
    }
    for (const id of ids) {
      this.emit(id);
    }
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
    const collectionIds = new Set<string>([
      ...this.runtime.keys(),
      ...this.fileRuntime.keys(),
      ...this.writeRuntime.keys(),
    ]);
    for (const collectionId of collectionIds) {
      this.cancelInFlight(collectionId);
    }
    for (const runtime of this.writeRuntime.values()) {
      this.clearWriteTimers(runtime);
      for (const entry of runtime.inflight.values()) {
        this.abortInflightEntry(entry, "close");
      }
      runtime.inflight.clear();
    }
    if (this.ownsStore) {
      this.store?.close();
    }
    this.store = null;
    this.listeners.clear();
    this.pending.clear();
    if (this.crossTabChannel) {
      try {
        this.crossTabChannel.close();
      } catch {
        // Ignore already closed channels.
      }
      this.crossTabChannel = null;
    }
    if (this.storageListener && typeof window !== "undefined") {
      window.removeEventListener("storage", this.storageListener);
      this.storageListener = null;
    }
  }

  subscribe(listener: (collectionId: string) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  setActiveCollection(collectionId: string | null): void {
    this.activeCollectionId = collectionId;
    if (collectionId && !this.closed && this.opened) {
      void this.flushWrites(collectionId).catch(() => undefined);
    }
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

  private writeRuntimeFor(collectionId: string): WriteRuntime {
    let runtime = this.writeRuntime.get(collectionId);
    if (!runtime) {
      runtime = newWriteRuntime();
      this.writeRuntime.set(collectionId, runtime);
    }
    return runtime;
  }

  private clearWriteTimers(runtime: WriteRuntime): void {
    for (const timer of runtime.timers.values()) {
      clearTimeout(timer);
    }
    runtime.timers.clear();
    runtime.nextAttemptAt.clear();
  }

  private abortInflightEntry(
    entry: WriteInflightEntry,
    reason: WriteInflightEntry["abortReason"],
    error: OfflineOperationError | null = null
  ): void {
    entry.abortReason = reason;
    entry.abortError = error;
    if (entry.timeout !== null) {
      clearTimeout(entry.timeout);
      entry.timeout = null;
    }
    if (entry.renewTimer !== null) {
      clearInterval(entry.renewTimer);
      entry.renewTimer = null;
    }
    entry.controller.abort();
  }

  private cancelCollectionWrites(collectionId: string, reason: "close" | "removed" | "offline"): void {
    const runtime = this.writeRuntime.get(collectionId);
    if (!runtime) {
      return;
    }
    this.clearWriteTimers(runtime);
    for (const entry of runtime.inflight.values()) {
      this.abortInflightEntry(entry, reason);
    }
  }

  private abortSiblingWrites(
    collectionId: string,
    commandId: string,
    error: OfflineOperationError,
    allCollections = false
  ): void {
    for (const [runtimeCollectionId, runtime] of this.writeRuntime) {
      if (!allCollections && runtimeCollectionId !== collectionId) {
        continue;
      }
      for (const [id, entry] of runtime.inflight) {
        if (runtimeCollectionId === collectionId && id === commandId) {
          continue;
        }
        if (entry.abortReason !== null) {
          continue;
        }
        this.abortInflightEntry(entry, "barrier", error);
      }
    }
  }

  private hasMembershipStoppedOperation(
    operations: readonly StoredOfflineOperation[],
    basis: OfflineWriteBasis
  ): boolean {
    return operations.some(
      operation =>
        (operation.status === "requires_review" || operation.status === "conflict") &&
        operation.membershipId === basis.membershipId &&
        operation.instanceEpoch === basis.instanceEpoch &&
        operation.lastError?.code === "membership_changed"
    );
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
    const acceptedWriteEpoch = runtime.acceptedWriteEpoch;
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
          if (acceptedWriteEpoch >= runtime.acceptedWriteEpoch) {
            runtime.confirmAfterWrites = false;
          }
          if (this.fileSource) {
            void this.startFileSync(collectionId);
          }
          this.handleSnapshotConfirmed(collectionId, outcome.snapshot);
        } else if (outcome.kind === "final_refusal" && outcome.applied) {
          runtime.finalRefusal = true;
          this.broadcastPurge(collectionId);
        }
        this.emit(collectionId);
      }
      return outcome;
    } finally {
      if (runtime.token === token) {
        runtime.syncing = false;
        runtime.controller = null;
        this.emit(collectionId);
        if (runtime.confirmAfterWrites) {
          this.confirmCollectionAfterWrites(collectionId);
        }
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
      const stagingId = `snapshot-${++this.nextStagingId}-${createUuid()}`;
      const nowIso = this.now().toISOString();
      try {
        const staged = await store.stageSnapshot(
          scope,
          stagingId,
          outcome.snapshot,
          base,
          nowIso,
          outcome.historyAvailable ?? Array.isArray(outcome.snapshot.history)
        );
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

  private emitAllCollections(): void {
    const ids = new Set<string>([...this.runtime.keys(), ...this.fileRuntime.keys(), ...this.writeRuntime.keys()]);
    if (this.activeCollectionId) {
      ids.add(this.activeCollectionId);
    }
    for (const id of ids) {
      this.emit(id);
    }
  }

  private handleSnapshotConfirmed(collectionId: string, snapshot: OfflineSnapshotV1): void {
    const basis = readWriteBasis(snapshot);
    const runtime = this.writeRuntimeFor(collectionId);
    if (basis && runtime.membershipStoppedBasis && runtime.membershipStoppedBasis !== writeBasisKey(basis)) {
      runtime.membershipStoppedBasis = null;
    }
    this.sessionPaused = false;
    this.offlineEvent = false;
    if (!this.closed) {
      void this.flushWrites().catch(() => undefined);
    }
  }

  private failureFromAvailability(reason: OfflineWriteBlockedReason | null): OfflineWriteFailure {
    switch (reason) {
      case "not_saved":
        return "not_saved";
      case "hidden":
        return "not_visible";
      case "incompatible_server":
        return "incompatible_server";
      case "not_write_prepared":
        return "not_write_prepared";
      case "unsupported_operation":
        return "unsupported_operation";
      case "session_unverified":
        return "session_unverified";
      case "membership_changed":
        return "membership_changed";
      case "write_basis_mismatch":
        return "write_basis_mismatch";
      case "dependency_missing":
        return "missing_dependency";
      case "dependency_blocked":
        return "dependency_blocked";
      case "principal_changed":
      case "not_open":
      default:
        return "principal_changed";
    }
  }

  private writeBarrierFor(
    view: OfflineLocalView,
    basis: OfflineWriteBasis | null,
    runtime: WriteRuntime | undefined
  ): { reason: OfflineWriteBlockedReason; paused: OfflineWritePauseReason } | null {
    if (view.saved && !view.visible) {
      return { reason: "hidden", paused: "temporary_refusal" };
    }
    if (view.compatibility === "incompatible_write") {
      return { reason: "incompatible_server", paused: "incompatible_server" };
    }
    if (this.sessionPaused) {
      return { reason: "session_unverified", paused: "session_unverified" };
    }
    if (
      basis &&
      (runtime?.membershipStoppedBasis === writeBasisKey(basis) ||
        this.hasMembershipStoppedOperation(view.operations, basis))
    ) {
      return { reason: "membership_changed", paused: "membership_changed" };
    }
    return null;
  }

  private writePausedReasonFor(
    view: OfflineLocalView,
    basis: OfflineWriteBasis | null,
    runtime: WriteRuntime | undefined
  ): OfflineWritePauseReason {
    return this.writeBarrierFor(view, basis, runtime)?.paused ?? null;
  }

  /**
   * Returning the visible local snapshot: confirmed base, accepted results not
   * yet reflected by a snapshot, then pending local effects in save order.
   */
  async getLocalView(collectionId: string): Promise<OfflineLocalView | null> {
    if (!this.opened || !this.store || this.generation === null) {
      return null;
    }
    const view = await this.store.readLocalView(this.scope(collectionId), {
      generation: this.generation,
    });
    return view.active ? view : null;
  }

  /** Count unsubmitted operations a sign-out or copy removal would delete, including hidden copies. */
  async getUnsubmittedCount(collectionId?: string | null): Promise<number> {
    if (!this.opened || !this.store || this.generation === null) {
      return 0;
    }
    return this.store
      .countUnsubmittedOperations(
        this.instanceId,
        this.principalId,
        { generation: this.generation },
        collectionId ?? undefined
      )
      .catch(() => 0);
  }

  async getQueueSummary(): Promise<OfflineQueueSummary | null> {
    if (!this.opened || !this.store || this.generation === null) {
      return null;
    }
    return this.store.getQueueSummary(this.instanceId, this.principalId, {
      generation: this.generation,
    });
  }

  async checkWriteAvailability(
    collectionId: string,
    options: OfflineWriteAvailabilityOptions = {}
  ): Promise<OfflineWriteAvailability> {
    const unavailable: OfflineWriteAvailability = {
      available: false,
      reason: "not_open",
      writePrepared: false,
      saved: false,
      visible: false,
      scope: this.scope(collectionId),
      writeBasis: null,
      writePausedReason: null,
    };
    if (!this.opened || !this.store || this.generation === null) {
      return unavailable;
    }
    const store = this.store;
    const scope = this.scope(collectionId);
    const view = await store.readLocalView(scope, { generation: this.generation });
    if (!view.active || view.generation !== this.generation) {
      return { ...unavailable, reason: "principal_changed" };
    }
    const basis = view.confirmedSnapshot ? readWriteBasis(view.confirmedSnapshot) : null;
    const runtime = this.writeRuntime.get(collectionId);
    const barrier = this.writeBarrierFor(view, basis, runtime);
    const base: OfflineWriteAvailability = {
      available: false,
      reason: null,
      writePrepared: view.writePrepared && view.visible,
      saved: view.saved,
      visible: view.visible,
      scope,
      writeBasis: basis,
      writePausedReason: barrier?.paused ?? null,
    };
    if (!view.saved) {
      return { ...base, reason: "not_saved" };
    }
    if (barrier?.reason === "hidden" || barrier?.reason === "incompatible_server") {
      return { ...base, reason: barrier.reason };
    }
    if (
      !view.writePrepared ||
      !hasCompleteWritePreparedSnapshot(view.confirmedSnapshot as OfflineSnapshotV1) ||
      !basis
    ) {
      return { ...base, reason: "not_write_prepared" };
    }
    if (options.type !== undefined && !isOfflineCommandType(options.type)) {
      return { ...base, reason: "unsupported_operation" };
    }
    if (
      (options.membershipId !== undefined && options.membershipId !== basis.membershipId) ||
      (options.instanceEpoch !== undefined && options.instanceEpoch !== basis.instanceEpoch)
    ) {
      return { ...base, reason: "write_basis_mismatch" };
    }
    if (barrier) {
      return { ...base, reason: barrier.reason };
    }
    if (options.dependsOn && options.dependsOn.length > 0) {
      const byId = new Map(view.operations.map(operation => [operation.commandId, operation]));
      for (const dependencyId of options.dependsOn) {
        const dependency = byId.get(dependencyId);
        if (!dependency) {
          return { ...base, reason: "dependency_missing" };
        }
        if (dependency.status === "conflict" || dependency.status === "requires_review") {
          return { ...base, reason: "dependency_blocked" };
        }
      }
    }
    return { ...base, available: true, reason: null };
  }

  /**
   * Save one durable domain command under the current confirmed write basis
   * and immediately make its local effect visible. Network sending is
   * triggered in the foreground and never blocks this local commit.
   */
  async saveOperation(
    collectionId: string,
    draft: OfflineOperationDraft,
    outgoingFiles: OfflineOutgoingFileInput[] = []
  ): Promise<SaveOfflineOperationResult> {
    const availability = await this.checkWriteAvailability(collectionId, {
      type: draft.type,
      dependsOn: draft.dependsOn,
      membershipId: draft.membershipId,
      instanceEpoch: draft.instanceEpoch,
    });
    if (!availability.available || !availability.writeBasis || !availability.scope) {
      return { saved: false, reason: this.failureFromAvailability(availability.reason) };
    }
    if (this.generation === null) {
      return { saved: false, reason: "principal_changed" };
    }
    const operation: OfflineNewOperation = {
      operationVersion: OFFLINE_OPERATION_VERSION,
      commandId: draft.commandId,
      batchId: draft.batchId ?? null,
      scope: availability.scope,
      membershipId: availability.writeBasis.membershipId,
      instanceEpoch: availability.writeBasis.instanceEpoch,
      type: draft.type,
      intent: draft.intent,
      dependsOn: draft.dependsOn ?? [],
      resolvedWire: draft.resolvedWire ?? null,
      localEffect: draft.localEffect,
      outgoingFileIds: draft.outgoingFileIds ?? [],
    };
    let saved: SaveOfflineOperationResult;
    try {
      saved = await this.requireStore().saveOperation(
        availability.scope,
        { generation: this.generation },
        operation,
        outgoingFiles
      );
    } catch {
      return { saved: false, reason: "transaction_failed" };
    }
    if (saved.saved) {
      this.emit(collectionId);
      if (this.autoSync) {
        void this.flushWrites(collectionId).catch(() => undefined);
      }
    }
    return saved;
  }

  /**
   * Explicitly discard one unresolved local operation with its overlay and
   * outgoing files. Accepted results are immutable.
   */
  async discardOperation(collectionId: string, commandId: string): Promise<DiscardOfflineOperationResult> {
    if (this.closed || !this.opened || !this.store || this.generation === null) {
      return { discarded: false, reason: "schema_unavailable" };
    }
    const result = await this.store
      .discardOperation(this.scope(collectionId), { generation: this.generation }, commandId)
      .catch(() => ({ discarded: false as const, reason: "transaction_failed" as const }));
    if (result.discarded) {
      const runtime = this.writeRuntime.get(collectionId);
      const timerKey = `retry:${commandId}`;
      const timer = runtime?.timers.get(timerKey);
      if (timer !== undefined) {
        clearTimeout(timer);
        runtime?.timers.delete(timerKey);
      }
      runtime?.nextAttemptAt.delete(commandId);
      const entry = runtime?.inflight.get(commandId);
      if (entry) {
        this.abortInflightEntry(entry, "removed");
      }
      this.emit(collectionId);
    }
    return result;
  }

  /**
   * Explicitly accept the server state for one unresolved operation: remove
   * the local effect, apply authoritative conflict records, and refresh a
   * snapshot when the outcome was unknown and no current records were supplied.
   */
  async acceptServerState(collectionId: string, commandId: string): Promise<AcceptServerStateResult> {
    if (this.closed || !this.opened || !this.store || this.generation === null) {
      return { applied: false, reason: "schema_unavailable" };
    }
    const result = await this.store
      .acceptServerOperation(this.scope(collectionId), { generation: this.generation }, commandId)
      .catch(() => ({ applied: false as const, reason: "transaction_failed" as const }));
    if (!result.applied) {
      return result;
    }
    if (result.needsRefresh && this.isOnline() && !this.closed) {
      await this.refreshCollection(collectionId).catch(() => null);
    }
    this.emit(collectionId);
    return result;
  }

  /**
   * Explicitly submit a new version of a conflicted/reviewed operation with a
   * new command ID and expectations rebuilt from the current authoritative state.
   */
  async resubmitOperation(
    collectionId: string,
    commandId: string,
    edits: Record<string, unknown> = {}
  ): Promise<SaveOfflineOperationResult> {
    if (this.closed || !this.opened || !this.store || this.generation === null) {
      return { saved: false, reason: "schema_unavailable" };
    }
    const store = this.store;
    const guard = { generation: this.generation };
    const scope = this.scope(collectionId);
    const view = await store.readLocalView(scope, guard).catch(() => null);
    if (!view || !view.active) {
      return { saved: false, reason: "principal_changed" };
    }
    if (!view.saved) {
      return { saved: false, reason: "not_saved" };
    }
    if (!view.visible) {
      return { saved: false, reason: "not_visible" };
    }
    const operation = view.operations.find(entry => entry.commandId === commandId);
    if (!operation) {
      return { saved: false, reason: "operation_missing" };
    }
    if (operation.status === "accepted") {
      return { saved: false, reason: "operation_resolved" };
    }
    const { buildResubmissionDraft } = await import("./queue-review");
    const built = buildResubmissionDraft(operation, view.confirmedSnapshot, edits);
    if (!built.ok) {
      return { saved: false, reason: this.draftFailure(built.reason) };
    }
    const availability = await this.checkWriteAvailability(collectionId, { type: built.draft.type });
    if (!availability.available || !availability.writeBasis || !availability.scope) {
      if (availability.reason === "unsupported_operation") {
        return { saved: false, reason: "unsupported_operation" };
      }
      return { saved: false, reason: this.failureFromAvailability(availability.reason) };
    }
    const input = this.newOperationInput(availability.scope, availability.writeBasis, built.draft);
    const saved = await store
      .replaceOperation(scope, guard, commandId, input, [])
      .catch(() => ({ saved: false as const, reason: "transaction_failed" as const }));
    if (saved.saved) {
      this.emit(collectionId);
      if (this.autoSync) {
        void this.flushWrites(collectionId).catch(() => undefined);
      }
    }
    return saved;
  }

  /**
   * Explicitly transfer still-existing old-membership operations onto the
   * fresh write-prepared snapshot. Only allowed creates/values/files and edits
   * to currently existing records are transferred, each with a new command ID;
   * uncertain old creations require an explicit reconciliation acknowledgement.
   */
  async transferOperations(
    collectionId: string,
    commandIds: string[],
    reconciledCommandIds: string[] = []
  ): Promise<TransferOfflineOperationsResult> {
    const outcome: TransferOfflineOperationsResult = { transferred: [], failures: [] };
    const uniqueIds = [...new Set(commandIds)].filter(id => typeof id === "string" && id.length > 0);
    const {
      buildTransferredDraft,
      classifyTransferCandidate,
      generateCommandId,
      isOperationOnOldBasis,
      isUncertainOldCreation,
    } = await import("./queue-review");
    const failAll = (reason: OfflineWriteFailure): TransferOfflineOperationsResult => {
      for (const commandId of uniqueIds) {
        outcome.failures.push({ commandId, reason });
      }
      return outcome;
    };
    if (this.closed || !this.opened || !this.store || this.generation === null) {
      return failAll("schema_unavailable");
    }
    const store = this.store;
    const guard = { generation: this.generation };
    const scope = this.scope(collectionId);
    const view = await store.readLocalView(scope, guard).catch(() => null);
    if (!view || !view.active) {
      return failAll("principal_changed");
    }
    if (!view.saved) {
      return failAll("not_saved");
    }
    if (!view.visible) {
      return failAll("not_visible");
    }
    const snapshot = view.confirmedSnapshot;
    const basis = snapshot ? readWriteBasis(snapshot as unknown as OfflineSnapshotV1) : null;
    if (
      !snapshot ||
      !basis ||
      !view.writePrepared ||
      !hasCompleteWritePreparedSnapshot(snapshot as unknown as OfflineSnapshotV1)
    ) {
      return failAll("not_write_prepared");
    }

    const byId = new Map(view.operations.map(operation => [operation.commandId, operation]));
    const reconciled = new Set(reconciledCommandIds);
    const selected: StoredOfflineOperation[] = [];
    for (const commandId of uniqueIds) {
      const operation = byId.get(commandId);
      if (!operation) {
        outcome.failures.push({ commandId, reason: "operation_missing" });
        continue;
      }
      if (operation.status === "accepted") {
        outcome.failures.push({ commandId, reason: "operation_resolved" });
        continue;
      }
      if (!isOperationOnOldBasis(operation, basis)) {
        outcome.failures.push({ commandId, reason: "write_basis_mismatch" });
        continue;
      }
      const candidate = classifyTransferCandidate(operation, snapshot as unknown as OfflineWriteSnapshot);
      if (!candidate.eligible) {
        outcome.failures.push({
          commandId,
          reason: this.draftFailure(candidate.reason ?? "unsupported"),
        });
        continue;
      }
      if (isUncertainOldCreation(operation) && !reconciled.has(commandId)) {
        outcome.failures.push({ commandId, reason: "uncertain_creation" });
        continue;
      }
      selected.push(operation);
    }
    selected.sort(
      (left, right) => (left.sequence ?? 0) - (right.sequence ?? 0) || left.commandId.localeCompare(right.commandId)
    );
    const commandIdMap = new Map<string, string>();
    for (const operation of selected) {
      commandIdMap.set(operation.commandId, generateCommandId());
    }

    for (const operation of selected) {
      const newCommandId = commandIdMap.get(operation.commandId);
      if (!newCommandId) {
        continue;
      }
      const built = buildTransferredDraft(
        operation,
        snapshot as unknown as OfflineWriteSnapshot,
        newCommandId,
        commandIdMap
      );
      if (!built.ok) {
        outcome.failures.push({ commandId: operation.commandId, reason: this.draftFailure(built.reason) });
        commandIdMap.delete(operation.commandId);
        continue;
      }
      const outgoingInputs: OfflineOutgoingFileInput[] = [];
      let fileFailure: OfflineWriteFailure | null = null;
      for (const fileId of operation.outgoingFileIds ?? []) {
        const file = await store.readOutgoingFile(scope, guard, fileId).catch(() => null);
        if (!file) {
          fileFailure = "file_mismatch";
          break;
        }
        const input: OfflineOutgoingFileInput = {
          fileId: file.fileId,
          blob: file.blob,
          mimeType: file.mimeType,
          sizeBytes: file.sizeBytes,
          kind: file.kind,
        };
        if (file.parentAttachmentId !== undefined) {
          input.parentAttachmentId = file.parentAttachmentId;
        }
        if (file.title !== undefined) {
          input.title = file.title;
        }
        outgoingInputs.push(input);
      }
      if (fileFailure) {
        outcome.failures.push({ commandId: operation.commandId, reason: fileFailure });
        commandIdMap.delete(operation.commandId);
        continue;
      }
      const input = this.newOperationInput(scope, basis, built.draft);
      const saved = await store
        .replaceOperation(scope, guard, operation.commandId, input, outgoingInputs)
        .catch(() => ({ saved: false as const, reason: "transaction_failed" as const }));
      if (!saved.saved) {
        outcome.failures.push({ commandId: operation.commandId, reason: saved.reason ?? "transaction_failed" });
        commandIdMap.delete(operation.commandId);
        continue;
      }
      outcome.transferred.push(newCommandId);
    }
    if (outcome.transferred.length > 0) {
      this.emit(collectionId);
      if (this.autoSync) {
        void this.flushWrites(collectionId).catch(() => undefined);
      }
    }
    return outcome;
  }

  private draftFailure(reason: string): OfflineWriteFailure {
    if (reason === "dependency_missing") {
      return "missing_dependency";
    }
    if (reason === "unsupported") {
      return "unsupported_operation";
    }
    if (reason === "target_missing" || reason === "record_exists" || reason === "uncertain_creation") {
      return reason;
    }
    return "unsupported_operation";
  }

  private newOperationInput(
    scope: OfflineScope,
    basis: OfflineWriteBasis,
    draft: OfflineOperationDraft
  ): OfflineNewOperation {
    return {
      operationVersion: OFFLINE_OPERATION_VERSION,
      commandId: draft.commandId,
      batchId: draft.batchId ?? null,
      scope,
      membershipId: basis.membershipId,
      instanceEpoch: basis.instanceEpoch,
      type: draft.type,
      intent: draft.intent,
      dependsOn: draft.dependsOn ?? [],
      resolvedWire: draft.resolvedWire ?? null,
      localEffect: draft.localEffect,
      outgoingFileIds: draft.outgoingFileIds ?? [],
    };
  }

  private async runFlushWrites(collectionId?: string | null): Promise<void> {
    if (this.closed || !this.opened || !this.store || this.generation === null) {
      return;
    }
    if (this.sessionPaused || this.offlineEvent || !this.isOnline()) {
      return;
    }
    const ids = collectionId
      ? [collectionId]
      : await this.store.listSavedCollectionIds(this.instanceId, this.principalId);
    await Promise.all(ids.map(id => this.runCollectionWrites(id).catch(() => undefined)));
  }

  /** Send ready operations for one collection or all saved collections now. */
  flushWrites(collectionId?: string | null): Promise<void> {
    return this.track(this.runFlushWrites(collectionId));
  }

  private async runCollectionWrites(collectionId: string): Promise<void> {
    const runtime = this.writeRuntimeFor(collectionId);
    if (runtime.running) {
      runtime.rerun = true;
      return runtime.running;
    }
    const run = (async () => {
      try {
        do {
          runtime.rerun = false;
          await this.executeCollectionWritePass(collectionId, runtime);
        } while (runtime.rerun && !this.closed && !this.sessionPaused && !this.offlineEvent && this.isOnline());
      } finally {
        runtime.running = null;
      }
      this.confirmCollectionAfterWrites(collectionId);
    })();
    runtime.running = run;
    return run;
  }

  /**
   * A successful command response proves the server accepted the write, but
   * the local snapshot only gains the accepted state, including new history,
   * after a fresh snapshot read. Once the queue pass settles, request one real
   * snapshot confirmation when no check that started after the latest accepted
   * write has confirmed it; a failed check does not loop.
   */
  private confirmCollectionAfterWrites(collectionId: string): void {
    if (this.closed || this.sessionPaused || this.offlineEvent || !this.isOnline()) {
      return;
    }
    const runtime = this.runtimeFor(collectionId);
    if (!runtime.confirmAfterWrites) {
      return;
    }
    if (runtime.syncing) {
      return;
    }
    runtime.confirmAfterWrites = false;
    void this.refreshCollection(collectionId).catch(() => undefined);
  }

  private async executeCollectionWritePass(collectionId: string, runtime: WriteRuntime): Promise<void> {
    const store = this.requireStore();
    if (this.generation === null) {
      return;
    }
    const guard = { generation: this.generation };
    const scope = this.scope(collectionId);
    for (let iteration = 0; iteration < MAX_WRITE_PASS_ITERATIONS; iteration += 1) {
      if (this.closed || this.sessionPaused || this.offlineEvent || !this.isOnline()) {
        return;
      }
      const view = await store.readLocalView(scope, guard);
      if (!view.active || view.generation !== guard.generation || !view.saved || !view.visible || !view.writePrepared) {
        return;
      }
      const basis = readWriteBasis(view.confirmedSnapshot as OfflineSnapshotV1);
      if (!basis) {
        return;
      }
      const basisKey = writeBasisKey(basis);
      if (runtime.membershipStoppedBasis === basisKey || this.hasMembershipStoppedOperation(view.operations, basis)) {
        runtime.membershipStoppedBasis = basisKey;
        return;
      }
      const candidates = view.operations.filter(
        operation => operation.status === "pending" || operation.status === "paused"
      );
      if (candidates.length === 0) {
        return;
      }
      const claimed: Array<{ operation: StoredOfflineOperation; lease: OfflineWorkLease }> = [];
      for (const candidate of candidates) {
        if (this.closed || this.sessionPaused || this.offlineEvent || !this.isOnline()) {
          return;
        }
        const now = this.nowMs();
        const nextAttempt = runtime.nextAttemptAt.get(candidate.commandId);
        if (nextAttempt !== undefined && nextAttempt > now) {
          continue;
        }
        if (candidate.membershipId !== basis.membershipId || candidate.instanceEpoch !== basis.instanceEpoch) {
          continue;
        }
        const claim = await store.claimOperation(scope, guard, candidate.commandId, this.ownerId, this.leaseTtlMs, now);
        if (!claim.claimed || !claim.operation || !claim.lease) {
          if (claim.reason === "lease_held") {
            this.scheduleLeaseWake(collectionId, runtime, candidate, now);
          } else if (
            claim.reason === "dependency_blocked" ||
            claim.reason === "dependency_missing" ||
            claim.reason === "dependency_unresolved"
          ) {
            this.emit(collectionId);
          }
          continue;
        }
        claimed.push({ operation: claim.operation, lease: claim.lease });
      }
      if (claimed.length === 0) {
        return;
      }
      // Independent claims send concurrently so one slow upload cannot stall
      // other independent operations in the same collection.
      const results = await Promise.all(
        claimed.map(({ operation, lease }) => this.sendClaimedOperation(collectionId, guard, operation, lease, runtime))
      );
      if (results.some(result => result === "stop")) {
        return;
      }
      if (!results.some(result => result === "progress")) {
        return;
      }
    }
  }

  private scheduleRetryTimer(collectionId: string, commandId: string, delayMs: number, runtime: WriteRuntime): void {
    const key = `retry:${commandId}`;
    const existing = runtime.timers.get(key);
    if (existing !== undefined) {
      clearTimeout(existing);
    }
    const timer = setTimeout(
      () => {
        runtime.timers.delete(key);
        runtime.nextAttemptAt.delete(commandId);
        if (!this.closed) {
          void this.flushWrites(collectionId).catch(() => undefined);
        }
      },
      Math.max(0, delayMs)
    );
    runtime.timers.set(key, timer);
  }

  private scheduleLeaseWake(
    collectionId: string,
    runtime: WriteRuntime,
    operation: StoredOfflineOperation,
    nowMs: number
  ): void {
    const expiresAt = operation.inflight?.expiresAt;
    if (!expiresAt || expiresAt <= nowMs) {
      return;
    }
    const key = `lease:${operation.commandId}`;
    if (runtime.timers.has(key)) {
      return;
    }
    const timer = setTimeout(
      () => {
        runtime.timers.delete(key);
        if (!this.closed) {
          void this.flushWrites(collectionId).catch(() => undefined);
        }
      },
      Math.max(1, expiresAt - nowMs + 1)
    );
    runtime.timers.set(key, timer);
  }

  private async handleRetryableSendFailure(
    collectionId: string,
    guard: { generation: number },
    operation: StoredOfflineOperation,
    lease: OfflineWorkLease,
    runtime: WriteRuntime,
    error: { code: string; reason?: string | null; status?: number | null; retryAfter?: string | null }
  ): Promise<void> {
    const store = this.requireStore();
    const scope = this.scope(collectionId);
    const paused = await store
      .pauseOperation(scope, guard, operation.commandId, lease, error)
      .catch(() => ({ paused: false as const }));
    if (!paused.paused) {
      return;
    }
    const attempts = (runtime.attempts.get(operation.commandId) ?? 0) + 1;
    runtime.attempts.set(operation.commandId, attempts);
    const delay = computeRetryDelayMs(
      error,
      attempts,
      { baseDelayMs: this.retryBaseDelayMs, maxDelayMs: this.retryMaxDelayMs },
      this.nowMs()
    );
    runtime.nextAttemptAt.set(operation.commandId, this.nowMs() + delay);
    this.scheduleRetryTimer(collectionId, operation.commandId, delay, runtime);
    this.emit(collectionId);
  }

  private async sendClaimedOperation(
    collectionId: string,
    guard: { generation: number },
    operation: StoredOfflineOperation,
    lease: OfflineWorkLease,
    runtime: WriteRuntime
  ): Promise<"progress" | "stop" | "none"> {
    const store = this.requireStore();
    const scope = this.scope(collectionId);
    const entry: WriteInflightEntry = {
      controller: new AbortController(),
      lease,
      abortReason: null,
      abortError: null,
      renewTimer: null,
      timeout: null,
    };
    runtime.inflight.set(operation.commandId, entry);
    const timeout = setTimeout(() => {
      if (entry.abortReason === null) {
        entry.abortReason = "timeout";
        entry.controller.abort();
      }
    }, this.commandTimeoutMs);
    entry.timeout = timeout;
    const renewInterval = Math.max(10, Math.floor(this.leaseTtlMs / 2));
    entry.renewTimer = setInterval(() => {
      if (entry.abortReason !== null) {
        return;
      }
      void store
        .renewLease(scope, guard, lease, this.leaseTtlMs, this.nowMs())
        .then(renewed => {
          if (!renewed.renewed && renewed.reason === "lease_lost" && entry.abortReason === null) {
            entry.abortReason = "lease_lost";
            entry.controller.abort();
          }
        })
        .catch(() => undefined);
    }, renewInterval);

    try {
      let outcome: OfflineCommandSendOutcome | null = null;
      try {
        const wire: OfflineCommandEnvelope | null = operation.resolvedWire;
        if (!wire) {
          await this.handleRetryableSendFailure(collectionId, guard, operation, lease, runtime, {
            code: "invalid_operation",
            reason: "wire_unresolved",
          });
          return "progress";
        }
        let response: Response;
        if (operation.type === "attachment.createFile") {
          const fileId =
            operation.outgoingFileIds[0] ??
            (typeof wire.payload.attachmentId === "string" ? wire.payload.attachmentId : "");
          const outgoing = await store.readOutgoingFile(scope, guard, fileId).catch(() => null);
          if (!outgoing) {
            await this.handleRetryableSendFailure(collectionId, guard, operation, lease, runtime, {
              code: "file_unavailable",
              reason: fileId,
            });
            return "progress";
          }
          response = await this.commandSource.sendAttachmentCommand(collectionId, wire, outgoing.blob, {
            signal: entry.controller.signal,
          });
        } else {
          response = await this.commandSource.sendCommand(collectionId, wire, {
            signal: entry.controller.signal,
          });
        }
        outcome = await classifyCommandResponse(response, operation.commandId);
      } catch (error) {
        if (entry.abortReason === "close" || entry.abortReason === "removed" || entry.abortReason === "lease_lost") {
          return "none";
        }
        if (entry.abortReason === "barrier") {
          await store
            .pauseOperation(
              scope,
              guard,
              operation.commandId,
              lease,
              entry.abortError ?? { code: "barrier", reason: "access_barrier" }
            )
            .catch(() => undefined);
          this.emit(collectionId);
          return "none";
        }
        if (entry.abortReason === "offline") {
          await store
            .pauseOperation(scope, guard, operation.commandId, lease, {
              code: "offline",
              reason: "connectivity_lost",
            })
            .catch(() => undefined);
          runtime.attempts.delete(operation.commandId);
          runtime.nextAttemptAt.delete(operation.commandId);
          this.emit(collectionId);
          return "none";
        }
        const failure =
          entry.abortReason === "timeout"
            ? { code: "timeout", reason: "request_timeout" }
            : {
                code: "network_error",
                reason: error instanceof Error ? error.name : "network_error",
              };
        await this.handleRetryableSendFailure(collectionId, guard, operation, lease, runtime, failure);
        return "progress";
      }

      if (outcome.kind === "cancelled") {
        return "none";
      }

      if (outcome.kind === "result") {
        const recorded = await store
          .recordOutcome(scope, guard, operation.commandId, outcome.result, lease)
          .catch(() => ({ recorded: false as const, reason: "transaction_failed" as const }));
        if (!recorded.recorded) {
          if (
            recorded.reason === "lease_lost" ||
            recorded.reason === "operation_resolved" ||
            recorded.reason === "operation_missing" ||
            recorded.reason === "principal_changed"
          ) {
            return "none";
          }
          await this.handleRetryableSendFailure(collectionId, guard, operation, lease, runtime, {
            code: recorded.reason ?? "result_not_recorded",
            reason: "result_not_recorded",
          });
          return "progress";
        }
        const result = outcome.result;
        if (result.status === "membership_changed" || result.code === "membership_changed") {
          runtime.membershipStoppedBasis = writeBasisKey(operation);
          runtime.attempts.delete(operation.commandId);
          runtime.nextAttemptAt.delete(operation.commandId);
          this.abortSiblingWrites(collectionId, operation.commandId, {
            code: "membership_changed",
            reason: "membership_changed",
          });
          this.emit(collectionId);
          return "stop";
        }
        if (isAcceptedResult(result)) {
          runtime.attempts.delete(operation.commandId);
          runtime.nextAttemptAt.delete(operation.commandId);
          const snapshotRuntime = this.runtimeFor(collectionId);
          snapshotRuntime.acceptedWriteEpoch += 1;
          snapshotRuntime.confirmAfterWrites = true;
          this.emit(collectionId);
          return "progress";
        }
        runtime.attempts.delete(operation.commandId);
        runtime.nextAttemptAt.delete(operation.commandId);
        this.emit(collectionId);
        return "progress";
      }

      if (outcome.kind === "session_unverified") {
        const error = {
          code: "session_unverified",
          reason: "session_unverified",
          status: 401,
        };
        await store.pauseOperation(scope, guard, operation.commandId, lease, error).catch(() => undefined);
        this.sessionPaused = true;
        this.abortSiblingWrites(collectionId, operation.commandId, error, true);
        for (const rt of this.writeRuntime.values()) {
          this.clearWriteTimers(rt);
        }
        this.emitAllCollections();
        return "stop";
      }

      if (outcome.kind === "temporary_refusal") {
        const code = outcome.code;
        const error = {
          code,
          reason: "temporary_refusal",
          status: 403,
          temporaryRefusal: code,
        };
        await store.pauseOperation(scope, guard, operation.commandId, lease, error).catch(() => undefined);
        this.abortSiblingWrites(collectionId, operation.commandId, error);
        const read = await store.readCollection(scope).catch(() => null);
        if (read?.active && read.generation === guard.generation) {
          await store
            .applyTemporaryRefusal(
              scope,
              code,
              { generation: guard.generation, revision: read.revision, sequence: read.sequence },
              this.now().toISOString()
            )
            .catch(() => undefined);
        }
        this.clearWriteTimers(runtime);
        this.emit(collectionId);
        return "stop";
      }

      if (outcome.kind === "final_refusal") {
        this.abortSiblingWrites(collectionId, operation.commandId, {
          code: outcome.code,
          reason: "final_refusal",
          status: 403,
        });
        const read = await store.readCollection(scope).catch(() => null);
        if (read?.active && read.generation === guard.generation) {
          const applied = await store
            .applyFinalRefusal(scope, {
              generation: guard.generation,
              revision: read.revision,
              sequence: read.sequence,
            })
            .catch(() => null);
          if (applied?.applied) {
            this.broadcastPurge(collectionId);
          }
        }
        const collectionRuntime = this.runtimeFor(collectionId);
        collectionRuntime.finalRefusal = true;
        this.clearWriteTimers(runtime);
        this.emit(collectionId);
        return "stop";
      }

      await this.handleRetryableSendFailure(collectionId, guard, operation, lease, runtime, outcome.error);
      return "progress";
    } finally {
      clearTimeout(timeout);
      entry.timeout = null;
      if (entry.renewTimer !== null) {
        clearInterval(entry.renewTimer);
        entry.renewTimer = null;
      }
      if (runtime.inflight.get(operation.commandId) === entry) {
        runtime.inflight.delete(operation.commandId);
      }
    }
  }

  /** Manual retry for one command or one collection after a recoverable failure. */
  async retryOperation(collectionId: string, commandId?: string): Promise<void> {
    if (this.closed || !this.opened) {
      return;
    }
    if (!commandId) {
      await this.retryWrites(collectionId);
      return;
    }
    const runtime = this.writeRuntimeFor(collectionId);
    const timerKey = `retry:${commandId}`;
    const timer = runtime.timers.get(timerKey);
    if (timer !== undefined) {
      clearTimeout(timer);
      runtime.timers.delete(timerKey);
    }
    runtime.attempts.delete(commandId);
    runtime.nextAttemptAt.delete(commandId);
    this.emitAllCollections();
    await this.flushWrites(collectionId);
  }

  /** Manual retry for one collection or every saved collection. */
  async retryWrites(collectionId?: string | null): Promise<void> {
    if (this.closed || !this.opened) {
      return;
    }
    const runtimes = collectionId ? [this.writeRuntimeFor(collectionId)] : [...this.writeRuntime.values()];
    for (const runtime of runtimes) {
      this.clearWriteTimers(runtime);
      runtime.attempts.clear();
    }
    this.emitAllCollections();
    await this.flushWrites(collectionId);
  }

  /** True while a 401 session barrier keeps automatic sending paused. */
  isSessionPaused(): boolean {
    return this.sessionPaused;
  }

  /** Called only after an explicit sign-in confirmed the same principal. */
  async notifyAuthenticated(): Promise<void> {
    if (this.closed || !this.opened) {
      return;
    }
    this.sessionPaused = false;
    this.offlineEvent = false;
    this.emitAllCollections();
    await this.flushWrites();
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
              this.broadcastPurge(collectionId);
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
    this.cancelCollectionWrites(collectionId, "removed");
    const fileRuntime = this.fileRuntimeFor(collectionId);
    fileRuntime.failedFileIds = [];
    fileRuntime.error = null;
    await store.removeCollection(this.scope(collectionId));
    this.broadcastPurge(collectionId);
    this.writeRuntime.delete(collectionId);
    const runtime = this.runtimeFor(collectionId);
    runtime.lastOutcome = null;
    runtime.forcedOffline = false;
    runtime.finalRefusal = false;
    this.emit(collectionId);
  }

  /** Explicit sign-out: clears every copy of this principal even without network. */
  async logout(): Promise<void> {
    const store = this.requireStore();
    const collectionIds = new Set<string>([
      ...this.runtime.keys(),
      ...this.fileRuntime.keys(),
      ...this.writeRuntime.keys(),
    ]);
    if (this.activeCollectionId) {
      collectionIds.add(this.activeCollectionId);
    }
    for (const collectionId of collectionIds) {
      this.cancelInFlight(collectionId);
      this.cancelCollectionWrites(collectionId, "close");
    }
    this.runtime.clear();
    this.fileRuntime.clear();
    this.writeRuntime.clear();
    this.sessionPaused = false;
    this.offlineEvent = false;
    await store.clearPrincipal(this.instanceId, this.principalId);
    this.broadcastPurge();
    for (const collectionId of collectionIds) {
      this.emit(collectionId);
    }
  }

  async getState(collectionId: string): Promise<OfflineCollectionState> {
    const store = this.requireStore();
    const read = await store.readCollection(this.scope(collectionId));
    const localView =
      this.generation !== null
        ? await store.readLocalView(this.scope(collectionId), { generation: this.generation }).catch(() => null)
        : null;
    const writeRuntime = this.writeRuntime.get(collectionId);
    const basis =
      localView?.confirmedSnapshot !== null && localView?.confirmedSnapshot !== undefined
        ? readWriteBasis(localView.confirmedSnapshot as OfflineSnapshotV1)
        : null;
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
      writePrepared: Boolean(localView?.visible && localView.writePrepared),
      writeCompatibility: localView?.compatibility ?? null,
      writePausedReason: localView ? this.writePausedReasonFor(localView, basis, writeRuntime) : null,
      queueCounts: localView?.counts ?? { ...EMPTY_QUEUE_COUNTS },
      writesSyncing: Boolean(writeRuntime && writeRuntime.inflight.size > 0),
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
    if (this.generation === null) {
      return null;
    }
    const view = await store.readLocalView(this.scope(collectionId), {
      generation: this.generation,
    });
    if (!view.active || !view.visible || !view.snapshot) {
      return null;
    }
    return view.snapshot as OfflineSnapshotV1;
  }

  async getFile(collectionId: string, fileId: string): Promise<StoredOfflineFile | null> {
    const store = this.requireStore();
    return store.readAvailableFile(this.scope(collectionId), fileId);
  }

  async listAvailableFileIds(collectionId: string): Promise<string[]> {
    const store = this.requireStore();
    return store.listAvailableFileIds(this.scope(collectionId));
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

  private async runForegroundSync(): Promise<SnapshotCheckOutcome | null> {
    const refreshed = this.refreshActiveSavedCollection().catch(() => null);
    const flushed = this.flushWrites().catch(() => undefined);
    const [outcome] = await Promise.all([refreshed, flushed]);
    return outcome;
  }

  /** Launch/open foreground check and ready queue sending. */
  handleLaunch(): Promise<SnapshotCheckOutcome | null> {
    return this.runForegroundSync();
  }

  /**
   * Reconnect handler. The browser event only triggers a real server check
   * and foreground send attempts; it never marks the app online by itself.
   */
  handleOnline(): Promise<SnapshotCheckOutcome | null> {
    this.offlineEvent = false;
    return this.runForegroundSync();
  }

  handlePageShow(): Promise<SnapshotCheckOutcome | null> {
    return this.runForegroundSync();
  }

  handleVisibilityVisible(): Promise<SnapshotCheckOutcome | null> {
    return this.runForegroundSync();
  }

  handleOffline(): void {
    this.offlineEvent = true;
    const collectionId = this.activeCollectionId;
    const ids = new Set<string>(collectionId ? [collectionId] : []);
    for (const id of this.runtime.keys()) {
      ids.add(id);
    }
    for (const id of this.fileRuntime.keys()) {
      ids.add(id);
    }
    for (const id of this.writeRuntime.keys()) {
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
      this.cancelCollectionWrites(id, "offline");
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
