import { normalizeHistorySource } from "../entity-history";
import { findSnapshotAttachment, isBlobBackedAttachment, isQuotaExceededError, requiredOfflineFileIds } from "./files";
import { applyCommandResult, buildLocalSnapshot, queueNeededFileIds } from "./overlay";
import {
  DEFAULT_FILE_SELECTION,
  OFFLINE_SCHEMA_VERSION,
  normalizeLabelSettings,
  type OfflineFileSelection,
  type OfflineScope,
  type OfflineSnapshotHistorySource,
  type OfflineSnapshotV1,
  type OfflineVisibility,
  type TemporaryRefusalCode,
} from "./types";
import {
  EMPTY_QUEUE_COUNTS,
  OFFLINE_OPERATION_VERSION,
  OFFLINE_WRITE_CONTRACT_VERSION,
  buildResolvedWireEnvelope,
  canonicalJsonString,
  conflictRecordBucket,
  containsBindPlaceholder,
  countOperationStatuses,
  defaultPreconditionsForCommand,
  isAcceptedResult,
  isJsonRecord,
  hasCompleteWritePreparedSnapshot,
  operationErrorFromResult,
  operationMatchesWriteBasis,
  queueStatusForResult,
  readWriteBasis,
  resolveCommandIntentBindings,
  resultCoversOperation,
  validateCommandResult,
  validateResolvedWire,
  type AcceptServerStateResult,
  type AcquireOfflineLeaseResult,
  type RenewOfflineLeaseResult,
  type ClaimOfflineOperationResult,
  type DiscardOfflineOperationResult,
  type FreezeOfflineWireResult,
  type OfflineCommandResult,
  type OfflineLocalView,
  type OfflineNewOperation,
  type OfflineOperationError,
  type OfflineOutgoingFileInput,
  type OfflineQueueSummary,
  type OfflineWorkLease,
  type OfflineWriteGuard,
  type OfflineWriteSnapshot,
  type PauseOfflineOperationResult,
  type RecordOfflineOutcomeResult,
  type ReleaseOfflineLeaseResult,
  type SaveOfflineOperationResult,
  type StoredOfflineConfirmedResult,
  type StoredOfflineLease,
  type StoredOfflineOperation,
  type StoredOfflineOutgoingFile,
  type StoredOfflineOverlay,
} from "./write-queue";

export const OFFLINE_DATABASE_NAME = "thingatlas-offline";
export const OFFLINE_DATABASE_VERSION = 2;

const LEGACY_STORE_NAMES = ["principals", "versions", "copies", "files", "staging"] as const;
const WRITE_STORE_NAMES = ["queue", "overlays", "confirmedResults", "outgoingFiles", "leases"] as const;

function scopeKey(scope: OfflineScope, ...extra: Array<string | number>): IDBValidKey {
  return [scope.instanceId, scope.principalId, scope.collectionId, ...extra];
}

function recordInScope(
  record: { instanceId: string; principalId: string; collectionId: string },
  scope: OfflineScope
): boolean {
  return (
    record.instanceId === scope.instanceId &&
    record.principalId === scope.principalId &&
    record.collectionId === scope.collectionId
  );
}

function ensureOfflineSchema(db: IDBDatabase): void {
  if (!db.objectStoreNames.contains("principals")) {
    db.createObjectStore("principals", { keyPath: "instanceId" });
  }
  if (!db.objectStoreNames.contains("versions")) {
    db.createObjectStore("versions", {
      keyPath: ["instanceId", "principalId", "collectionId"],
    });
  }
  if (!db.objectStoreNames.contains("copies")) {
    db.createObjectStore("copies", {
      keyPath: ["instanceId", "principalId", "collectionId"],
    });
  }
  if (!db.objectStoreNames.contains("files")) {
    db.createObjectStore("files", {
      keyPath: ["instanceId", "principalId", "collectionId", "fileId"],
    });
  }
  if (!db.objectStoreNames.contains("staging")) {
    db.createObjectStore("staging", {
      keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
    });
  }
  if (!db.objectStoreNames.contains("queue")) {
    db.createObjectStore("queue", {
      keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
    });
  }
  if (!db.objectStoreNames.contains("overlays")) {
    db.createObjectStore("overlays", {
      keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
    });
  }
  if (!db.objectStoreNames.contains("confirmedResults")) {
    db.createObjectStore("confirmedResults", {
      keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
    });
  }
  if (!db.objectStoreNames.contains("outgoingFiles")) {
    db.createObjectStore("outgoingFiles", {
      keyPath: ["instanceId", "principalId", "collectionId", "commandId", "fileId"],
    });
  }
  if (!db.objectStoreNames.contains("leases")) {
    db.createObjectStore("leases", {
      keyPath: ["instanceId", "principalId", "collectionId", "key"],
    });
  }
}

export interface OfflineStoreOptions {
  indexedDB?: IDBFactory;
  databaseName?: string;
}

export interface StoredOfflineCopy {
  instanceId: string;
  principalId: string;
  collectionId: string;
  schemaVersion: number;
  snapshot: OfflineSnapshotV1;
  snapshotVersion: string;
  capturedAt: string;
  visibility: OfflineVisibility;
  hiddenReason: TemporaryRefusalCode | null;
  selection: OfflineFileSelection;
  lastConfirmedAt: string;
  updatedAt: string;
  /** Last snapshot from this server was incompatible for offline writes. */
  writeIncompatible?: boolean;
  /** False when the stored snapshot omitted history (an older copy or server). */
  historyAvailable?: boolean;
}

export interface StoredOfflineFile {
  instanceId: string;
  principalId: string;
  collectionId: string;
  fileId: string;
  schemaVersion: number;
  blob: Blob;
  mimeType: string;
  sizeBytes: number;
  kind: "original" | "thumbnail";
  parentAttachmentId?: string;
  snapshotVersion: string;
  committedAt: string;
  /** True when the bytes come from a still-outgoing local upload, not a committed download. */
  outgoing?: boolean;
}

export interface OfflineFileInput {
  fileId: string;
  blob: Blob;
  mimeType: string;
  sizeBytes: number;
  kind: "original" | "thumbnail";
  parentAttachmentId?: string;
  committedAt: string;
}

export interface OfflineFileCommitInput extends OfflineFileInput {
  /** Snapshot generation the file bytes were downloaded for. */
  snapshotVersion: string;
}

export interface StoredOfflineFileSummary {
  fileId: string;
  mimeType: string;
  sizeBytes: number;
  kind: "original" | "thumbnail";
  parentAttachmentId?: string;
  committedAt: string;
}

interface StoredPrincipal {
  instanceId: string;
  principalId: string | null;
  generation: number;
}

interface StoredVersion {
  instanceId: string;
  principalId: string;
  collectionId: string;
  revision: number;
  sequence: number;
  /** Monotonic save order for local overlays; never derived from a clock. */
  operationSequence?: number;
}

interface StoredStaging {
  instanceId: string;
  principalId: string;
  collectionId: string;
  stagingId: string;
  kind: "snapshot";
  schemaVersion: number;
  snapshot: OfflineSnapshotV1;
  historyAvailable?: boolean;
  baseRevision: number;
  baseSequence: number;
  generation: number;
  createdAt: string;
}

export interface OfflineUpdateToken {
  generation: number;
  revision: number;
  sequence: number;
}

export interface OfflineUpdateBase extends OfflineUpdateToken {
  copy: StoredOfflineCopy | null;
}

export interface OfflineCollectionRead {
  active: boolean;
  generation: number | null;
  copy: StoredOfflineCopy | null;
  revision: number;
  sequence: number;
  committedFileIds: string[];
  committedFiles: StoredOfflineFileSummary[];
}

type StoreName =
  | "principals"
  | "versions"
  | "copies"
  | "files"
  | "staging"
  | "queue"
  | "overlays"
  | "confirmedResults"
  | "outgoingFiles"
  | "leases";

type JsonRecord = Record<string, unknown>;

function requestToPromise<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("IndexedDB request failed"));
  });
}

function transactionDone(transaction: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    transaction.oncomplete = () => resolve();
    transaction.onerror = () => reject(transaction.error ?? new Error("IndexedDB transaction failed"));
    transaction.onabort = () => reject(transaction.error ?? new DOMException("Aborted", "AbortError"));
  });
}

async function acquireStoredLease(
  transaction: IDBTransaction,
  scope: OfflineScope,
  key: string,
  ownerId: string,
  ttlMs: number,
  nowMs: number
): Promise<{ acquired: true; lease: OfflineWorkLease } | { acquired: false }> {
  const leases = transaction.objectStore("leases");
  const leaseKey = scopeKey(scope, key);
  const existing = await requestToPromise<StoredOfflineLease | undefined>(leases.get(leaseKey));
  if (existing && existing.expiresAt > nowMs && existing.ownerId !== ownerId) {
    return { acquired: false };
  }
  const lease: OfflineWorkLease = {
    key,
    ownerId,
    fence: (existing?.fence ?? 0) + 1,
    expiresAt: nowMs + ttlMs,
  };
  await requestToPromise(
    leases.put({
      ...lease,
      instanceId: scope.instanceId,
      principalId: scope.principalId,
      collectionId: scope.collectionId,
      acquiredAt: nowMs,
    } satisfies StoredOfflineLease)
  );
  return { acquired: true, lease };
}

async function markStoredLeaseExpired(transaction: IDBTransaction, scope: OfflineScope, key: string): Promise<void> {
  const leases = transaction.objectStore("leases");
  const leaseKey = scopeKey(scope, key);
  const existing = await requestToPromise<StoredOfflineLease | undefined>(leases.get(leaseKey));
  if (existing) {
    await requestToPromise(leases.put({ ...existing, expiresAt: 0 } satisfies StoredOfflineLease));
  }
}

async function deleteOutgoingFilesForCommand(
  transaction: IDBTransaction,
  scope: OfflineScope,
  commandId: string
): Promise<void> {
  const outgoingStore = transaction.objectStore("outgoingFiles");
  const outgoingFiles = await requestToPromise<StoredOfflineOutgoingFile[]>(outgoingStore.getAll());
  for (const file of outgoingFiles) {
    if (recordInScope(file, scope) && file.commandId === commandId) {
      await requestToPromise(outgoingStore.delete(scopeKey(scope, file.commandId, file.fileId)));
    }
  }
}

function keyFor(store: IDBObjectStore, record: JsonRecord): IDBValidKey {
  const keyPath = store.keyPath;
  if (Array.isArray(keyPath)) {
    return keyPath.map(field => record[field]) as IDBValidKey;
  }
  return record[String(keyPath)] as IDBValidKey;
}

async function promoteAcceptedOutgoingFiles(
  transaction: IDBTransaction,
  scope: OfflineScope,
  commandId: string,
  copy: StoredOfflineCopy | undefined,
  acceptedAt: string | undefined
): Promise<void> {
  const storedCopy = copy && copy.schemaVersion === OFFLINE_SCHEMA_VERSION ? copy : null;
  const outgoingStore = transaction.objectStore("outgoingFiles");
  const outgoingFiles = await requestToPromise<StoredOfflineOutgoingFile[]>(outgoingStore.getAll());
  const filesStore = transaction.objectStore("files");
  for (const file of outgoingFiles) {
    if (!recordInScope(file, scope) || file.commandId !== commandId) {
      continue;
    }
    if (storedCopy) {
      const record: StoredOfflineFile = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        fileId: file.fileId,
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        blob: file.blob,
        mimeType: file.mimeType,
        sizeBytes: file.sizeBytes,
        kind: file.kind,
        snapshotVersion: storedCopy.snapshotVersion,
        committedAt: acceptedAt ?? new Date().toISOString(),
      };
      if (file.parentAttachmentId !== undefined) {
        record.parentAttachmentId = file.parentAttachmentId;
      }
      await requestToPromise(filesStore.put(record));
    }
    await requestToPromise(outgoingStore.delete(scopeKey(scope, file.commandId, file.fileId)));
  }
}

async function deleteMatching(store: IDBObjectStore, predicate: (record: JsonRecord) => boolean): Promise<void> {
  const records = await requestToPromise<JsonRecord[]>(store.getAll());
  for (const record of records) {
    if (predicate(record)) {
      await requestToPromise(store.delete(keyFor(store, record)));
    }
  }
}

function normalizeSnapshotHistory(history: OfflineSnapshotV1["history"]): {
  history: OfflineSnapshotV1["history"];
  changed: boolean;
} {
  if (!Array.isArray(history) || !history.some(event => (event.source as string) === "offline")) {
    return { history, changed: false };
  }
  return {
    history: history.map(event =>
      (event.source as string) === "offline"
        ? { ...event, source: normalizeHistorySource(event.source) as OfflineSnapshotHistorySource }
        : event
    ),
    changed: true,
  };
}

function normalizeStoredSnapshot(snapshot: OfflineSnapshotV1): OfflineSnapshotV1 {
  const hasLegacyLabelOrigins = Array.isArray(snapshot.collection.legacyLabelOrigins);
  const hasLabelSettings =
    snapshot.collection.labelSettings !== undefined && snapshot.collection.labelSettings !== null;
  const normalizedHistory = normalizeSnapshotHistory(snapshot.history);
  if (hasLegacyLabelOrigins && hasLabelSettings && !normalizedHistory.changed) {
    return snapshot;
  }
  return {
    ...snapshot,
    ...(normalizedHistory.changed ? { history: normalizedHistory.history } : {}),
    collection: {
      ...snapshot.collection,
      legacyLabelOrigins: hasLegacyLabelOrigins ? snapshot.collection.legacyLabelOrigins : [],
      labelSettings: normalizeLabelSettings(snapshot.collection.labelSettings),
    },
  };
}

function normalizeStoredCopy(copy: StoredOfflineCopy | null): StoredOfflineCopy | null {
  if (!copy) {
    return null;
  }
  const snapshot = normalizeStoredSnapshot(copy.snapshot);
  const historyAvailable = copy.historyAvailable ?? Array.isArray(snapshot.history);
  if (snapshot === copy.snapshot && historyAvailable === copy.historyAvailable) {
    return copy;
  }
  return { ...copy, snapshot, historyAvailable };
}

function referencedFileIds(snapshot: OfflineSnapshotV1): Set<string> {
  const ids = new Set<string>();
  for (const entity of snapshot.entities) {
    for (const attachment of entity.attachments) {
      if (!attachment.externalLink) {
        ids.add(attachment.id);
      }
    }
  }
  return ids;
}

function normalizeSelection(selection: OfflineFileSelection): OfflineFileSelection {
  return {
    originalTypes: [...new Set(selection.originalTypes.filter(Boolean))],
    originalIds: [...new Set(selection.originalIds.filter(Boolean))],
  };
}

export class OfflineStore {
  private readonly db: IDBDatabase;
  private readonly writeStoresAvailable: boolean;

  private constructor(db: IDBDatabase) {
    this.db = db;
    this.writeStoresAvailable = WRITE_STORE_NAMES.every(name => db.objectStoreNames.contains(name));
  }

  static open(options: OfflineStoreOptions = {}): Promise<OfflineStore> {
    const factory = options.indexedDB ?? globalThis.indexedDB;
    if (!factory) {
      return Promise.reject(new Error("IndexedDB is unavailable"));
    }
    const databaseName = options.databaseName ?? OFFLINE_DATABASE_NAME;

    return new Promise((resolve, reject) => {
      let settled = false;
      let upgradeStarted = false;
      let previousVersion = 0;

      const finishResolve = (store: OfflineStore) => {
        if (!settled) {
          settled = true;
          resolve(store);
        }
      };
      const finishReject = (error: unknown) => {
        if (!settled) {
          settled = true;
          reject(error);
        }
      };

      const request = factory.open(databaseName, OFFLINE_DATABASE_VERSION);
      request.onupgradeneeded = event => {
        upgradeStarted = true;
        previousVersion = event.oldVersion;
        try {
          ensureOfflineSchema(request.result);
        } catch {
          try {
            request.transaction?.abort();
          } catch {
            // The transaction may already be aborting.
          }
        }
      };
      request.onsuccess = () => finishResolve(new OfflineStore(request.result));
      request.onerror = () => {
        const error = request.error ?? new Error("Failed to open IndexedDB");
        // A failed schema upgrade rolls back to the old schema; keep the old
        // read-only store usable and leave queue features disabled.
        if (upgradeStarted && previousVersion >= 1) {
          const fallback = factory.open(databaseName, previousVersion);
          fallback.onsuccess = () => finishResolve(new OfflineStore(fallback.result));
          fallback.onerror = () => finishReject(fallback.error ?? error);
          fallback.onblocked = () => finishReject(new Error("IndexedDB upgrade is blocked by another tab"));
          return;
        }
        finishReject(error);
      };
      request.onblocked = () => finishReject(new Error("IndexedDB upgrade is blocked by another tab"));
    });
  }

  close(): void {
    this.db.close();
  }

  private async run<T>(
    stores: StoreName[],
    mode: IDBTransactionMode,
    body: (transaction: IDBTransaction) => Promise<T> | T
  ): Promise<T> {
    const transaction = this.db.transaction(stores, mode);
    const done = transactionDone(transaction);
    // Avoid an unhandled rejection while the body is still awaiting requests.
    void done.catch(() => undefined);

    let result: T;
    try {
      result = await body(transaction);
    } catch (error) {
      try {
        transaction.abort();
      } catch {
        // The transaction may already have aborted.
      }
      await done.catch(() => undefined);
      throw error;
    }

    await done;
    return result;
  }

  async activatePrincipal(instanceId: string, principalId: string): Promise<number> {
    return this.run(
      [...LEGACY_STORE_NAMES, ...(this.writeStoresAvailable ? WRITE_STORE_NAMES : [])],
      "readwrite",
      async tx => {
        const principals = tx.objectStore("principals");
        const existing = await requestToPromise<StoredPrincipal | undefined>(principals.get(instanceId));
        let generation = existing?.generation ?? 0;

        if (!existing || existing.principalId !== principalId) {
          generation += 1;
          for (const name of [...LEGACY_STORE_NAMES, ...WRITE_STORE_NAMES] as const) {
            if (!this.db.objectStoreNames.contains(name)) {
              continue;
            }
            const store = tx.objectStore(name);
            await deleteMatching(
              store,
              record => record.instanceId === instanceId && record.principalId !== principalId
            );
          }
          await requestToPromise(
            principals.put({
              instanceId,
              principalId,
              generation,
            } satisfies StoredPrincipal)
          );
        }

        // Cold start: anything left in staging belongs to an interrupted update.
        const staging = tx.objectStore("staging");
        await deleteMatching(staging, record => record.instanceId === instanceId);
        return generation;
      }
    );
  }

  async getActivePrincipal(instanceId: string): Promise<string | null> {
    return this.run(["principals"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(instanceId)
      );
      return principal?.principalId ?? null;
    });
  }

  async listSavedCollectionIds(instanceId: string, principalId: string): Promise<string[]> {
    return this.run(["principals", "copies"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(instanceId)
      );
      if (principal?.principalId !== principalId) {
        return [];
      }
      const copies = await requestToPromise<StoredOfflineCopy[]>(tx.objectStore("copies").getAll());
      return copies
        .filter(
          copy =>
            copy.instanceId === instanceId &&
            copy.principalId === principalId &&
            copy.schemaVersion === OFFLINE_SCHEMA_VERSION
        )
        .map(copy => copy.collectionId);
    });
  }

  async clearPrincipal(instanceId: string, principalId: string): Promise<void> {
    await this.run(
      [...LEGACY_STORE_NAMES, ...(this.writeStoresAvailable ? WRITE_STORE_NAMES : [])],
      "readwrite",
      async tx => {
        const principals = tx.objectStore("principals");
        const existing = await requestToPromise<StoredPrincipal | undefined>(principals.get(instanceId));
        if (existing?.principalId === principalId) {
          await requestToPromise(
            principals.put({
              instanceId,
              principalId: null,
              generation: existing.generation + 1,
            } satisfies StoredPrincipal)
          );
        }

        for (const name of ["versions", "copies", "files", "staging", ...WRITE_STORE_NAMES] as const) {
          if (!this.db.objectStoreNames.contains(name)) {
            continue;
          }
          const store = tx.objectStore(name);
          await deleteMatching(store, record => record.instanceId === instanceId && record.principalId === principalId);
        }
      }
    );
  }

  async readCollection(scope: OfflineScope): Promise<OfflineCollectionRead> {
    return this.run(["principals", "versions", "copies", "files"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return {
          active: false,
          generation: principal?.generation ?? null,
          copy: null,
          revision: 0,
          sequence: 0,
          committedFileIds: [],
          committedFiles: [],
        };
      }

      const version = await requestToPromise<StoredVersion | undefined>(
        tx.objectStore("versions").get(scopeKey(scope))
      );
      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get(scopeKey(scope))
      );
      const copy = normalizeStoredCopy(
        storedCopy && storedCopy.schemaVersion === OFFLINE_SCHEMA_VERSION ? storedCopy : null
      );

      const files = await requestToPromise<StoredOfflineFile[]>(tx.objectStore("files").getAll());
      const committedFiles = files
        .filter(
          file =>
            file.instanceId === scope.instanceId &&
            file.principalId === scope.principalId &&
            file.collectionId === scope.collectionId &&
            file.schemaVersion === OFFLINE_SCHEMA_VERSION
        )
        .map(file => {
          const summary: StoredOfflineFileSummary = {
            fileId: file.fileId,
            mimeType: file.mimeType,
            sizeBytes: file.sizeBytes,
            kind: file.kind,
            committedAt: file.committedAt,
          };
          if (file.parentAttachmentId !== undefined) {
            summary.parentAttachmentId = file.parentAttachmentId;
          }
          return summary;
        });

      return {
        active: true,
        generation: principal.generation,
        copy: copy ?? null,
        revision: version?.revision ?? 0,
        sequence: version?.sequence ?? 0,
        committedFileIds: committedFiles.map(file => file.fileId),
        committedFiles,
      };
    });
  }

  async beginSnapshotCheck(scope: OfflineScope): Promise<OfflineUpdateBase | null> {
    return this.run(["principals", "versions", "copies"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return null;
      }

      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      const revision = version?.revision ?? 0;
      const sequence = (version?.sequence ?? 0) + 1;
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision,
          sequence,
          operationSequence: version?.operationSequence ?? 0,
        } satisfies StoredVersion)
      );

      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get(scopeKey(scope))
      );
      const copy = normalizeStoredCopy(
        storedCopy && storedCopy.schemaVersion === OFFLINE_SCHEMA_VERSION ? storedCopy : null
      );

      return {
        generation: principal.generation,
        revision,
        sequence,
        copy: copy ?? null,
      };
    });
  }

  async stageSnapshot(
    scope: OfflineScope,
    stagingId: string,
    snapshot: OfflineSnapshotV1,
    base: OfflineUpdateToken,
    createdAt: string,
    historyAvailable?: boolean
  ): Promise<boolean> {
    return this.run(["principals", "versions", "staging"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== base.generation) {
        return false;
      }

      const version = await requestToPromise<StoredVersion | undefined>(
        tx.objectStore("versions").get(scopeKey(scope))
      );
      if ((version?.revision ?? 0) !== base.revision || (version?.sequence ?? 0) !== base.sequence) {
        return false;
      }

      const staging: StoredStaging = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        stagingId,
        kind: "snapshot",
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        snapshot,
        ...(historyAvailable === undefined ? {} : { historyAvailable }),
        baseRevision: base.revision,
        baseSequence: base.sequence,
        generation: base.generation,
        createdAt,
      };
      await requestToPromise(tx.objectStore("staging").put(staging));
      return true;
    });
  }

  async publishStagedSnapshot(
    scope: OfflineScope,
    stagingId: string,
    expected: OfflineUpdateToken,
    confirmedAt: string
  ): Promise<{
    applied: boolean;
    reason?: "principal_changed" | "stale_revision" | "missing_staging" | "incompatible_snapshot";
  }> {
    const stores: StoreName[] = ["principals", "versions", "copies", "files", "staging"];
    if (this.writeStoresAvailable) {
      stores.push("queue", "overlays", "confirmedResults");
    }
    return this.run(stores, "readwrite", async tx => {
      const stagingStore = tx.objectStore("staging");
      const stagingKey = scopeKey(scope, stagingId);
      const cleanStaging = async () => {
        const remaining = await requestToPromise<StoredStaging | undefined>(stagingStore.get(stagingKey));
        if (remaining) {
          await requestToPromise(stagingStore.delete(stagingKey));
        }
      };

      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        await cleanStaging();
        return { applied: false, reason: "principal_changed" };
      }

      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      const currentRevision = version?.revision ?? 0;
      const currentSequence = version?.sequence ?? 0;
      if (currentRevision !== expected.revision || currentSequence !== expected.sequence) {
        await cleanStaging();
        return { applied: false, reason: "stale_revision" };
      }

      const staging = await requestToPromise<StoredStaging | undefined>(stagingStore.get(stagingKey));
      if (
        !staging ||
        staging.kind !== "snapshot" ||
        staging.schemaVersion !== OFFLINE_SCHEMA_VERSION ||
        staging.snapshot.collectionId !== scope.collectionId ||
        staging.baseRevision !== expected.revision ||
        staging.baseSequence !== expected.sequence ||
        staging.generation !== expected.generation
      ) {
        await cleanStaging();
        return { applied: false, reason: "missing_staging" };
      }
      const copies = tx.objectStore("copies");
      const copyKey = scopeKey(scope);
      const existingStored = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(copyKey));
      const existing =
        existingStored && existingStored.schemaVersion === OFFLINE_SCHEMA_VERSION ? existingStored : null;

      if (Object.hasOwn(staging.snapshot as object, "write") && !hasCompleteWritePreparedSnapshot(staging.snapshot)) {
        // Keep the last visible copy, queue and files; only persist a
        // compatibility notice blocking new writes until a valid snapshot.
        if (existing) {
          await requestToPromise(copies.put({ ...existing, writeIncompatible: true } satisfies StoredOfflineCopy));
        }
        if (this.writeStoresAvailable) {
          const queueStore = tx.objectStore("queue");
          const operations = await requestToPromise<StoredOfflineOperation[]>(queueStore.getAll());
          for (const operation of operations) {
            if (recordInScope(operation, scope) && operation.status === "pending") {
              await requestToPromise(
                queueStore.put({
                  ...operation,
                  status: "paused",
                  lastError: { code: "incompatible_server", reason: "snapshot_incompatible" },
                } satisfies StoredOfflineOperation)
              );
            }
          }
        }
        await cleanStaging();
        return { applied: false, reason: "incompatible_snapshot" };
      }

      const allowed = referencedFileIds(staging.snapshot);
      if (this.writeStoresAvailable) {
        const operations = await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll());
        const overlays = await requestToPromise<StoredOfflineOverlay[]>(tx.objectStore("overlays").getAll());
        const confirmedResults = await requestToPromise<StoredOfflineConfirmedResult[]>(
          tx.objectStore("confirmedResults").getAll()
        );
        for (const fileId of queueNeededFileIds(
          operations.filter(record => recordInScope(record, scope)),
          overlays.filter(record => recordInScope(record, scope)),
          confirmedResults.filter(record => recordInScope(record, scope))
        )) {
          allowed.add(fileId);
        }
      }
      const filesStore = tx.objectStore("files");
      await deleteMatching(
        filesStore,
        record =>
          record.instanceId === scope.instanceId &&
          record.principalId === scope.principalId &&
          record.collectionId === scope.collectionId &&
          (record.schemaVersion !== OFFLINE_SCHEMA_VERSION || !allowed.has(String(record.fileId)))
      );

      const copy: StoredOfflineCopy = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        snapshot: staging.snapshot,
        snapshotVersion: staging.snapshot.snapshotVersion,
        capturedAt: staging.snapshot.capturedAt,
        historyAvailable: staging.historyAvailable ?? Array.isArray(staging.snapshot.history),
        visibility: "visible",
        hiddenReason: null,
        selection: existing?.selection ?? {
          originalTypes: [...DEFAULT_FILE_SELECTION.originalTypes],
          originalIds: [...DEFAULT_FILE_SELECTION.originalIds],
        },
        lastConfirmedAt: confirmedAt,
        updatedAt: confirmedAt,
      };

      await requestToPromise(copies.put(copy));
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision: currentRevision + 1,
          sequence: currentSequence,
          operationSequence: version?.operationSequence ?? 0,
        } satisfies StoredVersion)
      );
      if (this.writeStoresAvailable) {
        const newBasis = readWriteBasis(staging.snapshot);
        if (newBasis) {
          const resultsStore = tx.objectStore("confirmedResults");
          const results = await requestToPromise<StoredOfflineConfirmedResult[]>(resultsStore.getAll());
          for (const record of results) {
            if (
              record.instanceId === scope.instanceId &&
              record.principalId === scope.principalId &&
              record.collectionId === scope.collectionId &&
              record.stateRevision <= newBasis.stateRevision
            ) {
              await requestToPromise(resultsStore.delete(scopeKey(scope, record.commandId)));
            }
          }
        }
        const queueStore = tx.objectStore("queue");
        const operations = await requestToPromise<StoredOfflineOperation[]>(queueStore.getAll());
        for (const operation of operations) {
          if (
            operation.instanceId !== scope.instanceId ||
            operation.principalId !== scope.principalId ||
            operation.collectionId !== scope.collectionId ||
            operation.status === "accepted"
          ) {
            continue;
          }
          if (!newBasis) {
            if (
              operation.status === "pending" ||
              (operation.status === "paused" && operation.lastError?.code === "incompatible_server")
            ) {
              await requestToPromise(
                queueStore.put({
                  ...operation,
                  status: "paused",
                  lastError: { code: "write_paused", reason: "read_only_snapshot" },
                } satisfies StoredOfflineOperation)
              );
            }
            continue;
          }
          if (
            (operation.membershipId !== newBasis.membershipId || operation.instanceEpoch !== newBasis.instanceEpoch) &&
            (operation.status === "pending" || operation.status === "paused")
          ) {
            await requestToPromise(
              queueStore.put({
                ...operation,
                status: "requires_review",
                lastError: { code: "membership_changed", reason: "snapshot_basis_changed" },
              } satisfies StoredOfflineOperation)
            );
            continue;
          }
          if (
            operation.status === "paused" &&
            operation.membershipId === newBasis.membershipId &&
            operation.instanceEpoch === newBasis.instanceEpoch &&
            (operation.lastError?.code === "incompatible_server" ||
              operation.lastError?.code === "write_paused" ||
              operation.lastError?.temporaryRefusal !== undefined)
          ) {
            await requestToPromise(
              queueStore.put({
                ...operation,
                status: "pending",
                lastError: null,
              } satisfies StoredOfflineOperation)
            );
          }
        }
      }
      await requestToPromise(stagingStore.delete(stagingKey));
      return { applied: true };
    });
  }

  async deleteStaging(scope: OfflineScope, stagingId: string): Promise<void> {
    await this.run(["staging"], "readwrite", async tx => {
      await requestToPromise(tx.objectStore("staging").delete(scopeKey(scope, stagingId)));
    });
  }

  async applyTemporaryRefusal(
    scope: OfflineScope,
    code: TemporaryRefusalCode,
    expected: OfflineUpdateToken,
    hiddenAt: string
  ): Promise<{
    applied: boolean;
    reason?: "principal_changed" | "superseded";
  }> {
    const stores: StoreName[] = ["principals", "versions", "copies", "staging"];
    if (this.writeStoresAvailable) {
      stores.push("queue", "overlays", "confirmedResults", "outgoingFiles", "leases");
    }
    return this.run(stores, "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      if ((version?.sequence ?? 0) !== expected.sequence) {
        return { applied: false, reason: "superseded" };
      }
      const currentRevision = version?.revision ?? 0;
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision: currentRevision + 1,
          sequence: expected.sequence,
          operationSequence: version?.operationSequence ?? 0,
        } satisfies StoredVersion)
      );

      const staging = tx.objectStore("staging");
      await deleteMatching(
        staging,
        record =>
          record.instanceId === scope.instanceId &&
          record.principalId === scope.principalId &&
          record.collectionId === scope.collectionId
      );

      const copies = tx.objectStore("copies");
      const copyKey = scopeKey(scope);
      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(copyKey));
      if (storedCopy && storedCopy.schemaVersion === OFFLINE_SCHEMA_VERSION) {
        await requestToPromise(
          copies.put({
            ...storedCopy,
            visibility: "hidden",
            hiddenReason: code,
            updatedAt: hiddenAt,
          } satisfies StoredOfflineCopy)
        );
      }

      // A temporary refusal hides the copy and pauses ready work without
      // deleting operations, overlays, files or leases.
      if (this.writeStoresAvailable) {
        const queueStore = tx.objectStore("queue");
        const operations = await requestToPromise<StoredOfflineOperation[]>(queueStore.getAll());
        for (const operation of operations) {
          if (
            operation.instanceId === scope.instanceId &&
            operation.principalId === scope.principalId &&
            operation.collectionId === scope.collectionId &&
            operation.status === "pending"
          ) {
            await requestToPromise(
              queueStore.put({
                ...operation,
                status: "paused",
                lastError: {
                  code,
                  reason: "temporary_refusal",
                  temporaryRefusal: code,
                },
              } satisfies StoredOfflineOperation)
            );
          }
        }
      }

      return { applied: true };
    });
  }

  async applyFinalRefusal(
    scope: OfflineScope,
    expected: OfflineUpdateToken
  ): Promise<{
    applied: boolean;
    reason?: "principal_changed" | "superseded";
  }> {
    const stores: StoreName[] = ["principals", "versions", "copies", "files", "staging"];
    if (this.writeStoresAvailable) {
      stores.push("queue", "overlays", "confirmedResults", "outgoingFiles", "leases");
    }
    return this.run(stores, "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      if ((version?.sequence ?? 0) !== expected.sequence) {
        return { applied: false, reason: "superseded" };
      }
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision: (version?.revision ?? 0) + 1,
          sequence: expected.sequence,
          operationSequence: version?.operationSequence ?? 0,
        } satisfies StoredVersion)
      );

      await requestToPromise(tx.objectStore("copies").delete(scopeKey(scope)));
      for (const name of ["files", "staging", ...WRITE_STORE_NAMES] as const) {
        if (!this.db.objectStoreNames.contains(name)) {
          continue;
        }
        await deleteMatching(
          tx.objectStore(name),
          record =>
            record.instanceId === scope.instanceId &&
            record.principalId === scope.principalId &&
            record.collectionId === scope.collectionId
        );
      }

      return { applied: true };
    });
  }

  async removeCollection(scope: OfflineScope): Promise<void> {
    const stores: StoreName[] = ["versions", "copies", "files", "staging"];
    if (this.writeStoresAvailable) {
      stores.push("queue", "overlays", "confirmedResults", "outgoingFiles", "leases");
    }
    await this.run(stores, "readwrite", async tx => {
      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision: (version?.revision ?? 0) + 1,
          sequence: (version?.sequence ?? 0) + 1,
          operationSequence: version?.operationSequence ?? 0,
        } satisfies StoredVersion)
      );

      await requestToPromise(tx.objectStore("copies").delete(scopeKey(scope)));
      for (const name of ["files", "staging", ...WRITE_STORE_NAMES] as const) {
        if (!this.db.objectStoreNames.contains(name)) {
          continue;
        }
        await deleteMatching(
          tx.objectStore(name),
          record =>
            record.instanceId === scope.instanceId &&
            record.principalId === scope.principalId &&
            record.collectionId === scope.collectionId
        );
      }
    });
  }

  async updateFileSelection(
    scope: OfflineScope,
    selection: OfflineFileSelection
  ): Promise<{ applied: boolean; removedFileIds: string[] }> {
    const stores: StoreName[] = ["principals", "copies", "files"];
    if (this.writeStoresAvailable) {
      stores.push("queue", "overlays", "confirmedResults");
    }
    return this.run(stores, "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return { applied: false, removedFileIds: [] };
      }

      const copies = tx.objectStore("copies");
      const copyKey = scopeKey(scope);
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(copyKey));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return { applied: false, removedFileIds: [] };
      }

      const normalized = normalizeSelection(selection);
      await requestToPromise(
        copies.put({
          ...copy,
          selection: normalized,
        } satisfies StoredOfflineCopy)
      );

      const allowed = new Set(requiredOfflineFileIds(copy.snapshot, normalized));
      if (this.writeStoresAvailable) {
        const operations = await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll());
        const overlays = await requestToPromise<StoredOfflineOverlay[]>(tx.objectStore("overlays").getAll());
        const confirmedResults = await requestToPromise<StoredOfflineConfirmedResult[]>(
          tx.objectStore("confirmedResults").getAll()
        );
        for (const fileId of queueNeededFileIds(
          operations.filter(record => recordInScope(record, scope)),
          overlays.filter(record => recordInScope(record, scope)),
          confirmedResults.filter(record => recordInScope(record, scope))
        )) {
          allowed.add(fileId);
        }
      }
      const filesStore = tx.objectStore("files");
      const files = await requestToPromise<StoredOfflineFile[]>(filesStore.getAll());
      const removedFileIds: string[] = [];
      for (const file of files) {
        if (
          file.instanceId === scope.instanceId &&
          file.principalId === scope.principalId &&
          file.collectionId === scope.collectionId &&
          !allowed.has(file.fileId)
        ) {
          await requestToPromise(filesStore.delete(scopeKey(scope, file.fileId)));
          removedFileIds.push(file.fileId);
        }
      }
      return { applied: true, removedFileIds };
    });
  }

  async putCommittedFile(scope: OfflineScope, input: OfflineFileInput): Promise<boolean> {
    return this.run(["principals", "copies", "files"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return false;
      }

      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return false;
      }

      const attachment = findSnapshotAttachment(copy.snapshot, input.fileId);
      if (
        !attachment ||
        attachment.externalLink ||
        attachment.kind !== input.kind ||
        attachment.mimeType !== input.mimeType
      ) {
        return false;
      }

      const record: StoredOfflineFile = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        fileId: input.fileId,
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        blob: input.blob,
        mimeType: input.mimeType,
        sizeBytes: input.sizeBytes,
        kind: input.kind,
        snapshotVersion: copy.snapshotVersion,
        committedAt: input.committedAt,
      };
      if (input.parentAttachmentId !== undefined) {
        record.parentAttachmentId = input.parentAttachmentId;
      }
      await requestToPromise(tx.objectStore("files").put(record));
      return true;
    });
  }

  /**
   * Commit a complete file response for the active snapshot. A successful file
   * response confirms access: if the copy was temporarily hidden for the same
   * snapshot generation, it becomes visible again with refreshed timestamps.
   * Files removed from the selection, from a replaced snapshot, of another
   * principal or of a deleted collection are rejected atomically.
   */
  async commitFileSuccess(
    scope: OfflineScope,
    input: OfflineFileCommitInput,
    expected: { generation: number }
  ): Promise<{
    applied: boolean;
    reason?: "principal_changed" | "not_saved" | "not_referenced" | "not_selected";
  }> {
    return this.run(["principals", "versions", "copies", "files"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const copies = tx.objectStore("copies");
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return { applied: false, reason: "not_saved" };
      }
      if (copy.snapshotVersion !== input.snapshotVersion) {
        return { applied: false, reason: "not_referenced" };
      }

      const attachment = findSnapshotAttachment(copy.snapshot, input.fileId);
      if (
        !attachment ||
        !isBlobBackedAttachment(attachment) ||
        attachment.kind !== input.kind ||
        attachment.mimeType !== input.mimeType
      ) {
        return { applied: false, reason: "not_referenced" };
      }
      const allowed = new Set(requiredOfflineFileIds(copy.snapshot, copy.selection));
      if (!allowed.has(input.fileId)) {
        return { applied: false, reason: "not_selected" };
      }

      const record: StoredOfflineFile = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        fileId: input.fileId,
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        blob: input.blob,
        mimeType: input.mimeType,
        sizeBytes: input.sizeBytes,
        kind: input.kind,
        snapshotVersion: copy.snapshotVersion,
        committedAt: input.committedAt,
      };
      if (input.parentAttachmentId !== undefined) {
        record.parentAttachmentId = input.parentAttachmentId;
      }
      await requestToPromise(tx.objectStore("files").put(record));

      await requestToPromise(
        copies.put({
          ...copy,
          visibility: "visible",
          hiddenReason: null,
          lastConfirmedAt: input.committedAt,
          updatedAt: input.committedAt,
        } satisfies StoredOfflineCopy)
      );

      const versions = tx.objectStore("versions");
      const versionKey = scopeKey(scope);
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      if (version) {
        await requestToPromise(
          versions.put({
            ...version,
            revision: version.revision + 1,
          } satisfies StoredVersion)
        );
      }
      return { applied: true };
    });
  }

  async readFile(scope: OfflineScope, fileId: string): Promise<StoredOfflineFile | null> {
    return this.run(["principals", "copies", "files"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return null;
      }

      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return null;
      }

      const file = await requestToPromise<StoredOfflineFile | undefined>(
        tx.objectStore("files").get(scopeKey(scope, fileId))
      );
      if (!file || file.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return null;
      }
      return file;
    });
  }

  private inactiveLocalView(generation: number | null): OfflineLocalView {
    return {
      active: false,
      generation,
      saved: false,
      visible: false,
      writePrepared: false,
      compatibility: null,
      snapshotVersion: null,
      hiddenReason: null,
      snapshot: null,
      confirmedSnapshot: null,
      operations: [],
      overlays: [],
      counts: { ...EMPTY_QUEUE_COUNTS },
    };
  }

  /**
   * Read the confirmed snapshot together with accepted results not yet in the
   * base and local effects overlaid in save order. Hidden copies return no
   * snapshot, operations or effects while their durable data stays untouched.
   */
  async readLocalView(scope: OfflineScope, guard: OfflineWriteGuard): Promise<OfflineLocalView> {
    if (!this.writeStoresAvailable) {
      const read = await this.readCollection(scope);
      if (!read.active || read.generation !== guard.generation) {
        return this.inactiveLocalView(read.generation);
      }
      if (!read.copy) {
        return {
          active: true,
          generation: read.generation,
          saved: false,
          visible: false,
          writePrepared: false,
          compatibility: null,
          snapshotVersion: null,
          hiddenReason: null,
          snapshot: null,
          confirmedSnapshot: null,
          operations: [],
          overlays: [],
          counts: { ...EMPTY_QUEUE_COUNTS },
        };
      }
      if (read.copy.visibility !== "visible") {
        return {
          active: true,
          generation: read.generation,
          saved: true,
          visible: false,
          writePrepared: false,
          compatibility: null,
          snapshotVersion: read.copy.snapshotVersion,
          hiddenReason: read.copy.hiddenReason,
          snapshot: null,
          confirmedSnapshot: null,
          operations: [],
          overlays: [],
          counts: { ...EMPTY_QUEUE_COUNTS },
        };
      }
      const base = read.copy.snapshot as unknown as OfflineWriteSnapshot;
      return {
        active: true,
        generation: read.generation,
        saved: true,
        visible: true,
        writePrepared: false,
        compatibility: null,
        snapshotVersion: read.copy.snapshotVersion,
        hiddenReason: null,
        historyAvailable: read.copy.historyAvailable ?? Array.isArray(read.copy.snapshot.history),
        snapshot: buildLocalSnapshot(base, [], []),
        confirmedSnapshot: base,
        operations: [],
        overlays: [],
        counts: { ...EMPTY_QUEUE_COUNTS },
      };
    }

    return this.run(["principals", "copies", "queue", "overlays", "confirmedResults"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
        return this.inactiveLocalView(principal?.generation ?? null);
      }

      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get(scopeKey(scope))
      );
      const copy = normalizeStoredCopy(
        storedCopy && storedCopy.schemaVersion === OFFLINE_SCHEMA_VERSION ? storedCopy : null
      );
      if (!copy) {
        return {
          active: true,
          generation: principal.generation,
          saved: false,
          visible: false,
          writePrepared: false,
          compatibility: null,
          snapshotVersion: null,
          hiddenReason: null,
          snapshot: null,
          confirmedSnapshot: null,
          operations: [],
          overlays: [],
          counts: { ...EMPTY_QUEUE_COUNTS },
        };
      }
      if (copy.visibility !== "visible") {
        return {
          active: true,
          generation: principal.generation,
          saved: true,
          visible: false,
          writePrepared: false,
          compatibility: null,
          snapshotVersion: copy.snapshotVersion,
          hiddenReason: copy.hiddenReason,
          snapshot: null,
          confirmedSnapshot: null,
          operations: [],
          overlays: [],
          counts: { ...EMPTY_QUEUE_COUNTS },
        };
      }

      const operations = (await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll()))
        .filter(record => recordInScope(record, scope))
        .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
      const overlays = (await requestToPromise<StoredOfflineOverlay[]>(tx.objectStore("overlays").getAll()))
        .filter(record => recordInScope(record, scope))
        .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
      const confirmedResults = (
        await requestToPromise<StoredOfflineConfirmedResult[]>(tx.objectStore("confirmedResults").getAll())
      ).filter(record => recordInScope(record, scope));

      const base = copy.snapshot as unknown as OfflineWriteSnapshot;
      return {
        active: true,
        generation: principal.generation,
        saved: true,
        visible: true,
        writePrepared: hasCompleteWritePreparedSnapshot(copy.snapshot) && !copy.writeIncompatible,
        compatibility: copy.writeIncompatible ? "incompatible_write" : null,
        snapshotVersion: copy.snapshotVersion,
        hiddenReason: null,
        historyAvailable: copy.historyAvailable ?? Array.isArray(copy.snapshot.history),
        snapshot: buildLocalSnapshot(copy.snapshot, confirmedResults, overlays),
        confirmedSnapshot: base,
        operations,
        overlays,
        counts: countOperationStatuses(operations),
      };
    });
  }

  async listOperations(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    options: { includeHidden?: boolean } = {}
  ): Promise<StoredOfflineOperation[] | null> {
    if (!this.writeStoresAvailable) {
      const read = await this.readCollection(scope);
      return read.active && read.generation === guard.generation ? [] : null;
    }
    return this.run(["principals", "copies", "queue"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
        return null;
      }
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return [];
      }
      if (copy.visibility !== "visible" && !options.includeHidden) {
        return [];
      }
      const operations = await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll());
      return operations
        .filter(
          operation =>
            operation.instanceId === scope.instanceId &&
            operation.principalId === scope.principalId &&
            operation.collectionId === scope.collectionId
        )
        .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
    });
  }

  async getQueueSummary(
    instanceId: string,
    principalId: string,
    guard?: { generation: number }
  ): Promise<OfflineQueueSummary | null> {
    if (!this.writeStoresAvailable) {
      return null;
    }
    return this.run(["principals", "copies", "queue"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(instanceId)
      );
      if (principal?.principalId !== principalId || (guard && principal.generation !== guard.generation)) {
        return null;
      }
      const copies = await requestToPromise<StoredOfflineCopy[]>(tx.objectStore("copies").getAll());
      const visibleCollections = new Set(
        copies
          .filter(
            copy =>
              copy.instanceId === instanceId &&
              copy.principalId === principalId &&
              copy.schemaVersion === OFFLINE_SCHEMA_VERSION &&
              copy.visibility === "visible"
          )
          .map(copy => copy.collectionId)
      );
      const operations = await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll());
      const counts = countOperationStatuses(
        operations.filter(
          operation =>
            operation.instanceId === instanceId &&
            operation.principalId === principalId &&
            visibleCollections.has(operation.collectionId)
        )
      );
      return { ...counts, collections: visibleCollections.size };
    });
  }

  /**
   * Count unsubmitted operations that a destructive purge would delete,
   * including temporarily hidden copies whose queue is not shown in the
   * status summary. Accepted results are excluded like totalOutstanding.
   */
  async countUnsubmittedOperations(
    instanceId: string,
    principalId: string,
    guard?: { generation: number },
    collectionId?: string
  ): Promise<number> {
    if (!this.writeStoresAvailable) {
      return 0;
    }
    return this.run(["principals", "queue"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(instanceId)
      );
      if (principal?.principalId !== principalId || (guard && principal.generation !== guard.generation)) {
        return 0;
      }
      const operations = await requestToPromise<StoredOfflineOperation[]>(tx.objectStore("queue").getAll());
      return operations.filter(
        operation =>
          operation.instanceId === instanceId &&
          operation.principalId === principalId &&
          operation.status !== "accepted" &&
          (collectionId === undefined || operation.collectionId === collectionId)
      ).length;
    });
  }

  /**
   * Atomically save a new domain operation, its local overlay and any outgoing
   * files in one IndexedDB transaction. A quota or transaction failure returns
   * failure and leaves the previous snapshot, queue and files intact.
   */
  async saveOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    input: OfflineNewOperation,
    outgoingFiles: OfflineOutgoingFileInput[] = []
  ): Promise<SaveOfflineOperationResult> {
    return this.saveOperationInternal(scope, guard, input, outgoingFiles, null);
  }

  /**
   * Atomically replace one unresolved operation with a fresh explicit command
   * under the current write basis. Used by conflict resolution and explicit
   * transfer after a new membership incarnation.
   */
  async replaceOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    replaceCommandId: string,
    input: OfflineNewOperation,
    outgoingFiles: OfflineOutgoingFileInput[] = []
  ): Promise<SaveOfflineOperationResult> {
    if (typeof replaceCommandId !== "string" || replaceCommandId.length === 0) {
      return { saved: false, reason: "invalid_operation" };
    }
    if (replaceCommandId === input.commandId) {
      return { saved: false, reason: "invalid_operation" };
    }
    return this.saveOperationInternal(scope, guard, input, outgoingFiles, replaceCommandId);
  }

  private async saveOperationInternal(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    input: OfflineNewOperation,
    outgoingFiles: OfflineOutgoingFileInput[],
    replaceCommandId: string | null
  ): Promise<SaveOfflineOperationResult> {
    if (!this.writeStoresAvailable) {
      return { saved: false, reason: "schema_unavailable" };
    }
    try {
      return await this.run(
        ["principals", "versions", "copies", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"],
        "readwrite",
        async tx => {
          const principal = await requestToPromise<StoredPrincipal | undefined>(
            tx.objectStore("principals").get(scope.instanceId)
          );
          if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
            return { saved: false, reason: "principal_changed" };
          }

          const copy = await requestToPromise<StoredOfflineCopy | undefined>(
            tx.objectStore("copies").get(scopeKey(scope))
          );
          if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
            return { saved: false, reason: "not_saved" };
          }
          if (copy.visibility !== "visible") {
            return { saved: false, reason: "not_visible" };
          }
          if (copy.writeIncompatible) {
            return { saved: false, reason: "incompatible_server" };
          }
          if (!hasCompleteWritePreparedSnapshot(copy.snapshot)) {
            return { saved: false, reason: "not_write_prepared" };
          }
          const basis = readWriteBasis(copy.snapshot);
          if (!basis) {
            return { saved: false, reason: "not_write_prepared" };
          }

          if (
            !isJsonRecord(input) ||
            (input.operationVersion !== undefined && input.operationVersion !== OFFLINE_OPERATION_VERSION) ||
            !isJsonRecord(input.scope) ||
            input.scope.instanceId !== scope.instanceId ||
            input.scope.principalId !== scope.principalId ||
            input.scope.collectionId !== scope.collectionId ||
            typeof input.commandId !== "string" ||
            input.commandId.length === 0 ||
            typeof input.type !== "string" ||
            input.type.length === 0 ||
            typeof input.membershipId !== "string" ||
            input.membershipId.length === 0 ||
            typeof input.instanceEpoch !== "string" ||
            input.instanceEpoch.length === 0 ||
            !isJsonRecord(input.intent) ||
            !isJsonRecord(input.localEffect) ||
            typeof input.localEffect.kind !== "string" ||
            input.localEffect.kind.length === 0
          ) {
            return { saved: false, reason: "invalid_operation" };
          }
          if (input.membershipId !== basis.membershipId || input.instanceEpoch !== basis.instanceEpoch) {
            return { saved: false, reason: "write_basis_mismatch" };
          }
          if (
            input.batchId !== undefined &&
            input.batchId !== null &&
            (typeof input.batchId !== "string" || input.batchId.length === 0)
          ) {
            return { saved: false, reason: "invalid_operation" };
          }
          const dependsOn = input.dependsOn ?? [];
          if (
            !Array.isArray(dependsOn) ||
            dependsOn.some(
              commandId => typeof commandId !== "string" || commandId.length === 0 || commandId === input.commandId
            ) ||
            new Set(dependsOn).size !== dependsOn.length
          ) {
            return { saved: false, reason: "invalid_operation" };
          }
          const outgoingFileIds = input.outgoingFileIds ?? [];
          if (
            !Array.isArray(outgoingFileIds) ||
            outgoingFileIds.some(fileId => typeof fileId !== "string" || fileId.length === 0) ||
            new Set(outgoingFileIds).size !== outgoingFileIds.length
          ) {
            return { saved: false, reason: "invalid_operation" };
          }
          if (dependsOn.length === 0 && containsBindPlaceholder(input.intent)) {
            return { saved: false, reason: "invalid_operation" };
          }
          if (input.resolvedWire !== undefined && input.resolvedWire !== null) {
            if (containsBindPlaceholder(input.intent)) {
              return { saved: false, reason: "invalid_operation" };
            }
            const expectedWire = buildResolvedWireEnvelope(
              {
                commandId: input.commandId,
                batchId: input.batchId ?? null,
                scope,
                membershipId: input.membershipId,
                instanceEpoch: input.instanceEpoch,
                type: input.type,
              },
              input.intent,
              defaultPreconditionsForCommand(input.type)
            );
            if (
              canonicalJsonString(input.resolvedWire) !== canonicalJsonString(expectedWire) ||
              !validateResolvedWire(
                input.resolvedWire,
                scope,
                input.commandId,
                input.type,
                input.batchId ?? null,
                input.membershipId,
                input.instanceEpoch
              )
            ) {
              return { saved: false, reason: "invalid_operation" };
            }
          }
          if (!Array.isArray(outgoingFiles)) {
            return { saved: false, reason: "file_mismatch" };
          }
          const requestedFileIds = new Set(outgoingFileIds);
          const seenFileIds = new Set<string>();
          for (const file of outgoingFiles) {
            if (
              !isJsonRecord(file) ||
              typeof file.fileId !== "string" ||
              file.fileId.length === 0 ||
              seenFileIds.has(file.fileId) ||
              !requestedFileIds.has(file.fileId) ||
              typeof file.mimeType !== "string" ||
              file.mimeType.length === 0 ||
              typeof file.sizeBytes !== "number" ||
              !Number.isFinite(file.sizeBytes) ||
              file.sizeBytes < 0 ||
              !file.blob ||
              typeof file.blob !== "object" ||
              (file.kind !== undefined && file.kind !== "original" && file.kind !== "thumbnail")
            ) {
              return { saved: false, reason: "file_mismatch" };
            }
            seenFileIds.add(file.fileId);
          }
          if (seenFileIds.size !== requestedFileIds.size) {
            return { saved: false, reason: "file_mismatch" };
          }

          const queueStore = tx.objectStore("queue");
          if (replaceCommandId !== null) {
            const replaced = await requestToPromise<StoredOfflineOperation | undefined>(
              queueStore.get(scopeKey(scope, replaceCommandId))
            );
            if (!replaced) {
              return { saved: false, reason: "operation_missing" };
            }
            if (replaced.status === "accepted") {
              return { saved: false, reason: "operation_resolved" };
            }
          }
          for (const dependency of dependsOn) {
            const existing = await requestToPromise<StoredOfflineOperation | undefined>(
              queueStore.get(scopeKey(scope, dependency))
            );
            if (!existing) {
              return { saved: false, reason: "missing_dependency" };
            }
          }
          const existing = await requestToPromise<StoredOfflineOperation | undefined>(
            queueStore.get(scopeKey(scope, input.commandId))
          );
          if (existing) {
            return { saved: false, reason: "command_exists" };
          }
          const outgoingStore = tx.objectStore("outgoingFiles");
          const existingOutgoingFiles = await requestToPromise<StoredOfflineOutgoingFile[]>(outgoingStore.getAll());
          if (
            existingOutgoingFiles.some(
              file =>
                recordInScope(file, scope) && file.commandId !== replaceCommandId && requestedFileIds.has(file.fileId)
            )
          ) {
            return { saved: false, reason: "file_exists" };
          }

          const versionsStore = tx.objectStore("versions");
          const versionKey = scopeKey(scope);
          const version = await requestToPromise<StoredVersion | undefined>(versionsStore.get(versionKey));
          const sequence = (version?.operationSequence ?? 0) + 1;

          if (replaceCommandId !== null) {
            await requestToPromise(queueStore.delete(scopeKey(scope, replaceCommandId)));
            await requestToPromise(tx.objectStore("overlays").delete(scopeKey(scope, replaceCommandId)));
            await requestToPromise(tx.objectStore("confirmedResults").delete(scopeKey(scope, replaceCommandId)));
            await deleteOutgoingFilesForCommand(tx, scope, replaceCommandId);
            await markStoredLeaseExpired(tx, scope, replaceCommandId);
          }

          const operation: StoredOfflineOperation = {
            operationVersion: OFFLINE_OPERATION_VERSION,
            commandId: input.commandId,
            batchId: input.batchId ?? null,
            scope: {
              instanceId: scope.instanceId,
              principalId: scope.principalId,
              collectionId: scope.collectionId,
            },
            instanceId: scope.instanceId,
            principalId: scope.principalId,
            collectionId: scope.collectionId,
            membershipId: input.membershipId,
            instanceEpoch: input.instanceEpoch,
            type: input.type,
            intent: structuredClone(input.intent),
            dependsOn: [...dependsOn],
            resolvedWire: input.resolvedWire ? structuredClone(input.resolvedWire) : null,
            localEffect: structuredClone(input.localEffect),
            outgoingFileIds: [...outgoingFileIds],
            status: "pending",
            inflight: null,
            lastError: null,
            result: null,
            sequence,
          };
          await requestToPromise(queueStore.add(operation));

          const overlay: StoredOfflineOverlay = {
            instanceId: scope.instanceId,
            principalId: scope.principalId,
            collectionId: scope.collectionId,
            commandId: operation.commandId,
            operationVersion: OFFLINE_OPERATION_VERSION,
            scope: operation.scope,
            sequence,
            membershipId: operation.membershipId,
            instanceEpoch: operation.instanceEpoch,
            effect: structuredClone(operation.localEffect),
          };
          await requestToPromise(tx.objectStore("overlays").put(overlay));

          for (const file of outgoingFiles) {
            const record: StoredOfflineOutgoingFile = {
              instanceId: scope.instanceId,
              principalId: scope.principalId,
              collectionId: scope.collectionId,
              fileId: file.fileId,
              schemaVersion: OFFLINE_SCHEMA_VERSION,
              commandId: operation.commandId,
              blob: file.blob,
              mimeType: file.mimeType,
              sizeBytes: file.sizeBytes,
              kind: file.kind ?? "original",
            };
            if (file.parentAttachmentId !== undefined) {
              record.parentAttachmentId = file.parentAttachmentId;
            }
            if (file.title !== undefined) {
              record.title = file.title;
            }
            await requestToPromise(outgoingStore.add(record));
          }

          await requestToPromise(
            versionsStore.put({
              instanceId: scope.instanceId,
              principalId: scope.principalId,
              collectionId: scope.collectionId,
              revision: version?.revision ?? 0,
              sequence: version?.sequence ?? 0,
              operationSequence: sequence,
            } satisfies StoredVersion)
          );

          return { saved: true, operation };
        }
      );
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { saved: false, reason: "quota_exceeded" };
      }
      if (isJsonRecord(error) && error.name === "ConstraintError") {
        return { saved: false, reason: "command_exists" };
      }
      return { saved: false, reason: "transaction_failed" };
    }
  }

  async acquireLease(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    key: string,
    ownerId: string,
    ttlMs: number,
    nowMs: number = Date.now()
  ): Promise<AcquireOfflineLeaseResult> {
    if (!this.writeStoresAvailable) {
      return { acquired: false, reason: "schema_unavailable" };
    }
    if (
      typeof key !== "string" ||
      key.length === 0 ||
      typeof ownerId !== "string" ||
      ownerId.length === 0 ||
      !Number.isFinite(ttlMs) ||
      ttlMs <= 0 ||
      !Number.isFinite(nowMs)
    ) {
      return { acquired: false, reason: "invalid_operation" };
    }
    try {
      return await this.run(["principals", "leases"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { acquired: false, reason: "principal_changed" };
        }
        const acquired = await acquireStoredLease(tx, scope, key, ownerId, ttlMs, nowMs);
        if (!acquired.acquired) {
          return { acquired: false, reason: "lease_held" };
        }
        return { acquired: true, lease: acquired.lease };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { acquired: false, reason: "quota_exceeded" };
      }
      return { acquired: false, reason: "transaction_failed" };
    }
  }

  /**
   * Extend an active lease without changing its fence. A tab that resumed
   * after its lease already expired learns it lost ownership and must ignore
   * any late response instead of overwriting the new owner's result.
   */
  async renewLease(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    lease: OfflineWorkLease,
    ttlMs: number,
    nowMs: number = Date.now()
  ): Promise<RenewOfflineLeaseResult> {
    if (!this.writeStoresAvailable) {
      return { renewed: false, reason: "schema_unavailable" };
    }
    if (
      !isJsonRecord(lease) ||
      typeof lease.key !== "string" ||
      lease.key.length === 0 ||
      typeof lease.ownerId !== "string" ||
      lease.ownerId.length === 0 ||
      typeof lease.fence !== "number" ||
      !Number.isFinite(lease.fence) ||
      !Number.isFinite(ttlMs) ||
      ttlMs <= 0 ||
      !Number.isFinite(nowMs)
    ) {
      return { renewed: false, reason: "invalid_operation" };
    }
    try {
      return await this.run(["principals", "leases", "queue"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { renewed: false, reason: "principal_changed" };
        }
        const leases = tx.objectStore("leases");
        const leaseKey = scopeKey(scope, lease.key);
        const existing = await requestToPromise<StoredOfflineLease | undefined>(leases.get(leaseKey));
        if (
          !existing ||
          existing.ownerId !== lease.ownerId ||
          existing.fence !== lease.fence ||
          existing.key !== lease.key ||
          existing.expiresAt <= nowMs
        ) {
          return { renewed: false, reason: "lease_lost" };
        }
        const renewed: StoredOfflineLease = {
          ...existing,
          expiresAt: nowMs + ttlMs,
        };
        await requestToPromise(leases.put(renewed));
        const queueStore = tx.objectStore("queue");
        const operation = await requestToPromise<StoredOfflineOperation | undefined>(
          queueStore.get(scopeKey(scope, lease.key))
        );
        if (
          operation?.inflight &&
          operation.inflight.ownerId === lease.ownerId &&
          operation.inflight.fence === lease.fence
        ) {
          await requestToPromise(
            queueStore.put({
              ...operation,
              inflight: { ...operation.inflight, expiresAt: renewed.expiresAt },
            } satisfies StoredOfflineOperation)
          );
        }
        return {
          renewed: true,
          lease: {
            key: lease.key,
            ownerId: lease.ownerId,
            fence: lease.fence,
            expiresAt: renewed.expiresAt,
          },
        };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { renewed: false, reason: "quota_exceeded" };
      }
      return { renewed: false, reason: "transaction_failed" };
    }
  }

  /**
   * Claim one queued operation for sending across tabs. Only a visible
   * write-prepared copy whose write basis matches the operation may be claimed;
   * the persisted fence increases on each ownership change and the command ID
   * and content never change.
   */
  async claimOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string,
    ownerId: string,
    ttlMs: number,
    nowMs: number = Date.now()
  ): Promise<ClaimOfflineOperationResult> {
    if (!this.writeStoresAvailable) {
      return { claimed: false, reason: "schema_unavailable" };
    }
    if (
      typeof commandId !== "string" ||
      commandId.length === 0 ||
      typeof ownerId !== "string" ||
      ownerId.length === 0 ||
      !Number.isFinite(ttlMs) ||
      ttlMs <= 0 ||
      !Number.isFinite(nowMs)
    ) {
      return { claimed: false, reason: "invalid_operation" };
    }
    try {
      return await this.run(["principals", "copies", "queue", "leases"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { claimed: false, reason: "principal_changed" };
        }
        const copy = await requestToPromise<StoredOfflineCopy | undefined>(
          tx.objectStore("copies").get(scopeKey(scope))
        );
        if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
          return { claimed: false, reason: "not_saved" };
        }
        if (copy.visibility !== "visible") {
          return { claimed: false, reason: "not_visible" };
        }
        if (copy.writeIncompatible) {
          return { claimed: false, reason: "incompatible_server" };
        }
        if (!hasCompleteWritePreparedSnapshot(copy.snapshot)) {
          return { claimed: false, reason: "not_write_prepared" };
        }
        const basis = readWriteBasis(copy.snapshot);
        if (!basis) {
          return { claimed: false, reason: "not_write_prepared" };
        }
        const queueStore = tx.objectStore("queue");
        const queueKey = scopeKey(scope, commandId);
        const operation = await requestToPromise<StoredOfflineOperation | undefined>(queueStore.get(queueKey));
        if (!operation) {
          return { claimed: false, reason: "operation_missing" };
        }
        if (operation.status !== "pending" && operation.status !== "paused") {
          return { claimed: false, reason: "not_claimable" };
        }
        if (!operationMatchesWriteBasis(operation, basis)) {
          return { claimed: false, reason: "write_basis_mismatch" };
        }
        const acceptedResults = new Map<string, OfflineCommandResult>();
        for (const dependencyId of operation.dependsOn) {
          const dependency = await requestToPromise<StoredOfflineOperation | undefined>(
            queueStore.get(scopeKey(scope, dependencyId))
          );
          if (!dependency) {
            const blocked: StoredOfflineOperation = {
              ...operation,
              status: "requires_review",
              lastError: { code: "dependency_missing", reason: dependencyId },
            };
            await requestToPromise(queueStore.put(blocked));
            return { claimed: false, reason: "dependency_missing", operation: blocked };
          }
          if (dependency.status !== "accepted" || !dependency.result) {
            const blocked: StoredOfflineOperation = {
              ...operation,
              status: "paused",
              lastError: { code: "dependency_blocked", reason: dependencyId },
            };
            await requestToPromise(queueStore.put(blocked));
            return { claimed: false, reason: "dependency_blocked", operation: blocked };
          }
          acceptedResults.set(dependency.commandId, dependency.result);
        }
        let payload = operation.intent;
        if (containsBindPlaceholder(operation.intent)) {
          const resolution = resolveCommandIntentBindings(operation.intent, acceptedResults, operation);
          if (!resolution.resolved) {
            if (resolution.reason === "dependency_unresolved") {
              const conflict: StoredOfflineOperation = {
                ...operation,
                status: "conflict",
                lastError: { code: "dependency_unresolved", reason: resolution.commandId ?? null },
              };
              await requestToPromise(queueStore.put(conflict));
              return { claimed: false, reason: "dependency_unresolved", operation: conflict };
            }
            return { claimed: false, reason: "wire_unresolved" };
          }
          if (!isJsonRecord(resolution.value)) {
            return { claimed: false, reason: "wire_unresolved" };
          }
          payload = resolution.value;
        }
        const expectedWire = buildResolvedWireEnvelope(
          operation,
          payload,
          defaultPreconditionsForCommand(operation.type)
        );
        if (
          !validateResolvedWire(
            expectedWire,
            scope,
            operation.commandId,
            operation.type,
            operation.batchId,
            operation.membershipId,
            operation.instanceEpoch
          )
        ) {
          return { claimed: false, reason: "wire_unresolved" };
        }
        if (
          operation.resolvedWire &&
          (!validateResolvedWire(
            operation.resolvedWire,
            scope,
            operation.commandId,
            operation.type,
            operation.batchId,
            operation.membershipId,
            operation.instanceEpoch
          ) ||
            canonicalJsonString(operation.resolvedWire) !== canonicalJsonString(expectedWire))
        ) {
          return { claimed: false, reason: "wire_unresolved" };
        }
        const prepared: StoredOfflineOperation = operation.resolvedWire
          ? operation
          : { ...operation, resolvedWire: expectedWire };
        const acquired = await acquireStoredLease(tx, scope, commandId, ownerId, ttlMs, nowMs);
        if (!acquired.acquired) {
          return { claimed: false, reason: "lease_held" };
        }
        const lease = acquired.lease;
        const inflight: OfflineWorkLease = {
          key: commandId,
          ownerId,
          fence: lease.fence,
          expiresAt: lease.expiresAt,
        };
        const updated: StoredOfflineOperation = {
          ...prepared,
          status: "pending",
          lastError: null,
          inflight,
        };
        await requestToPromise(queueStore.put(updated));
        return { claimed: true, lease, operation: updated };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { claimed: false, reason: "quota_exceeded" };
      }
      return { claimed: false, reason: "transaction_failed" };
    }
  }

  async releaseLease(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    lease: OfflineWorkLease
  ): Promise<ReleaseOfflineLeaseResult> {
    if (!this.writeStoresAvailable) {
      return { released: false, reason: "schema_unavailable" };
    }
    if (!isJsonRecord(lease) || typeof lease.key !== "string" || typeof lease.ownerId !== "string") {
      return { released: false, reason: "invalid_operation" };
    }
    try {
      return await this.run(["principals", "queue", "leases"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { released: false, reason: "principal_changed" };
        }
        const leases = tx.objectStore("leases");
        const leaseKey = scopeKey(scope, lease.key);
        const existing = await requestToPromise<StoredOfflineLease | undefined>(leases.get(leaseKey));
        if (
          !existing ||
          existing.ownerId !== lease.ownerId ||
          existing.fence !== lease.fence ||
          existing.key !== lease.key
        ) {
          return { released: false, reason: "lease_lost" };
        }
        await requestToPromise(leases.put({ ...existing, expiresAt: 0 } satisfies StoredOfflineLease));
        const queueStore = tx.objectStore("queue");
        const operation = await requestToPromise<StoredOfflineOperation | undefined>(
          queueStore.get(scopeKey(scope, lease.key))
        );
        if (
          operation?.inflight &&
          operation.inflight.ownerId === lease.ownerId &&
          operation.inflight.fence === lease.fence
        ) {
          await requestToPromise(queueStore.put({ ...operation, inflight: null } satisfies StoredOfflineOperation));
        }
        return { released: true };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { released: false, reason: "quota_exceeded" };
      }
      return { released: false, reason: "transaction_failed" };
    }
  }

  /**
   * Persist a retryable sender failure (offline, 401, 429, 5xx, timeout):
   * the operation becomes paused with its error, its in-flight claim clears,
   * and the fence stays monotonically persisted for the next take-over.
   */
  async pauseOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string,
    lease: OfflineWorkLease,
    error: OfflineOperationError
  ): Promise<PauseOfflineOperationResult> {
    if (!this.writeStoresAvailable) {
      return { paused: false, reason: "schema_unavailable" };
    }
    if (
      !isJsonRecord(lease) ||
      lease.key !== commandId ||
      typeof lease.ownerId !== "string" ||
      typeof lease.fence !== "number"
    ) {
      return { paused: false, reason: "lease_required" };
    }
    if (!isJsonRecord(error) || typeof error.code !== "string" || error.code.length === 0) {
      return { paused: false, reason: "invalid_operation" };
    }
    try {
      return await this.run(["principals", "queue", "leases"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { paused: false, reason: "principal_changed" };
        }
        const queueStore = tx.objectStore("queue");
        const operation = await requestToPromise<StoredOfflineOperation | undefined>(
          queueStore.get(scopeKey(scope, commandId))
        );
        if (!operation) {
          return { paused: false, reason: "operation_missing" };
        }
        if (operation.status === "accepted") {
          return { paused: false, reason: "operation_resolved", operation };
        }
        const leases = tx.objectStore("leases");
        const storedLease = await requestToPromise<StoredOfflineLease | undefined>(
          leases.get(scopeKey(scope, commandId))
        );
        if (
          !storedLease ||
          storedLease.ownerId !== lease.ownerId ||
          storedLease.fence !== lease.fence ||
          !operation.inflight ||
          operation.inflight.ownerId !== lease.ownerId ||
          operation.inflight.fence !== lease.fence
        ) {
          return { paused: false, reason: "lease_lost" };
        }
        const lastError: OfflineOperationError = {
          code: error.code,
          ...(error.reason !== undefined ? { reason: error.reason } : {}),
          ...(error.status !== undefined ? { status: error.status } : {}),
          ...(error.retryAfter !== undefined ? { retryAfter: error.retryAfter } : {}),
          ...(error.temporaryRefusal !== undefined ? { temporaryRefusal: error.temporaryRefusal } : {}),
        };
        const paused: StoredOfflineOperation = {
          ...operation,
          status: "paused",
          inflight: null,
          lastError,
        };
        await requestToPromise(queueStore.put(paused));
        await requestToPromise(leases.put({ ...storedLease, expiresAt: 0 } satisfies StoredOfflineLease));
        return { paused: true, operation: paused };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { paused: false, reason: "quota_exceeded" };
      }
      return { paused: false, reason: "transaction_failed" };
    }
  }

  /**
   * Resolve `$bind` placeholders in an operation's intent from accepted
   * dependency results and freeze the complete wire envelope before its first
   * send. The frozen body never changes afterwards; retries reuse it as is.
   */
  async freezeOperationWire(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string
  ): Promise<FreezeOfflineWireResult> {
    if (!this.writeStoresAvailable) {
      return { frozen: false, reason: "schema_unavailable" };
    }
    try {
      return await this.run(["principals", "copies", "queue"], "readwrite", async tx => {
        const principal = await requestToPromise<StoredPrincipal | undefined>(
          tx.objectStore("principals").get(scope.instanceId)
        );
        if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
          return { frozen: false, reason: "principal_changed" };
        }
        const copy = await requestToPromise<StoredOfflineCopy | undefined>(
          tx.objectStore("copies").get(scopeKey(scope))
        );
        if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
          return { frozen: false, reason: "not_saved" };
        }
        if (copy.visibility !== "visible") {
          return { frozen: false, reason: "not_visible" };
        }
        if (copy.writeIncompatible) {
          return { frozen: false, reason: "incompatible_server" };
        }
        if (!hasCompleteWritePreparedSnapshot(copy.snapshot)) {
          return { frozen: false, reason: "not_write_prepared" };
        }
        const basis = readWriteBasis(copy.snapshot);
        if (!basis) {
          return { frozen: false, reason: "not_write_prepared" };
        }
        const queueStore = tx.objectStore("queue");
        const operation = await requestToPromise<StoredOfflineOperation | undefined>(
          queueStore.get(scopeKey(scope, commandId))
        );
        if (!operation) {
          return { frozen: false, reason: "operation_missing" };
        }
        if (operation.status === "accepted") {
          return { frozen: false, reason: "operation_resolved", operation };
        }
        if (!operationMatchesWriteBasis(operation, basis)) {
          return { frozen: false, reason: "write_basis_mismatch" };
        }
        if (operation.inflight) {
          return { frozen: false, reason: "already_inflight", operation };
        }
        if (
          operation.resolvedWire &&
          validateResolvedWire(
            operation.resolvedWire,
            scope,
            operation.commandId,
            operation.type,
            operation.batchId,
            operation.membershipId,
            operation.instanceEpoch
          )
        ) {
          return { frozen: true, alreadyFrozen: true, operation };
        }
        const acceptedResults = new Map<string, OfflineCommandResult>();
        for (const dependencyId of operation.dependsOn) {
          const dependency = await requestToPromise<StoredOfflineOperation | undefined>(
            queueStore.get(scopeKey(scope, dependencyId))
          );
          if (!dependency) {
            return { frozen: false, reason: "dependency_missing", operation };
          }
          if (dependency.status !== "accepted" || !dependency.result) {
            return { frozen: false, reason: "dependency_blocked", operation };
          }
          acceptedResults.set(dependency.commandId, dependency.result);
        }
        const resolution = resolveCommandIntentBindings(operation.intent, acceptedResults, operation);
        if (!resolution.resolved) {
          if (resolution.reason === "dependency_unresolved") {
            const conflict: StoredOfflineOperation = {
              ...operation,
              status: "conflict",
              lastError: {
                code: "dependency_unresolved",
                reason: resolution.commandId ?? null,
              },
            };
            await requestToPromise(queueStore.put(conflict));
            return { frozen: false, reason: "dependency_unresolved", operation: conflict };
          }
          return { frozen: false, reason: "invalid_operation", operation };
        }
        if (!isJsonRecord(resolution.value)) {
          return { frozen: false, reason: "invalid_operation", operation };
        }
        const envelope = buildResolvedWireEnvelope(
          operation,
          resolution.value,
          defaultPreconditionsForCommand(operation.type)
        );
        if (
          !validateResolvedWire(
            envelope,
            scope,
            operation.commandId,
            operation.type,
            operation.batchId,
            operation.membershipId,
            operation.instanceEpoch
          )
        ) {
          return { frozen: false, reason: "invalid_operation", operation };
        }
        const frozen: StoredOfflineOperation = {
          ...operation,
          resolvedWire: envelope,
        };
        await requestToPromise(queueStore.put(frozen));
        return { frozen: true, operation: frozen };
      });
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { frozen: false, reason: "quota_exceeded" };
      }
      return { frozen: false, reason: "transaction_failed" };
    }
  }

  /**
   * Record a server result under the current cross-tab lease. Accepted results
   * atomically replace the operation's local marker with authoritative records,
   * remove only that overlay, and delete its accepted outgoing files; newer
   * local operations on the same record remain applied on top. Conflicts and
   * unknown outcomes keep the operation, overlay and files until user action.
   */
  async recordOutcome(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string,
    result: OfflineCommandResult,
    lease: OfflineWorkLease
  ): Promise<RecordOfflineOutcomeResult> {
    if (!this.writeStoresAvailable) {
      return { recorded: false, reason: "schema_unavailable" };
    }
    if (!validateCommandResult(result) || result.commandId !== commandId) {
      return { recorded: false, reason: "invalid_result" };
    }
    if (
      !isJsonRecord(lease) ||
      lease.key !== commandId ||
      typeof lease.ownerId !== "string" ||
      typeof lease.fence !== "number"
    ) {
      return { recorded: false, reason: "lease_required" };
    }
    try {
      return await this.run(
        ["principals", "copies", "files", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"],
        "readwrite",
        async tx => {
          const principal = await requestToPromise<StoredPrincipal | undefined>(
            tx.objectStore("principals").get(scope.instanceId)
          );
          if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
            return { recorded: false, reason: "principal_changed" };
          }
          const queueStore = tx.objectStore("queue");
          const queueKey = scopeKey(scope, commandId);
          const operation = await requestToPromise<StoredOfflineOperation | undefined>(queueStore.get(queueKey));
          if (!operation) {
            return { recorded: false, reason: "operation_missing" };
          }
          if (operation.status === "accepted") {
            return { recorded: false, reason: "operation_resolved", operation };
          }
          const leases = tx.objectStore("leases");
          const leaseKey = scopeKey(scope, commandId);
          const storedLease = await requestToPromise<StoredOfflineLease | undefined>(leases.get(leaseKey));
          if (
            !storedLease ||
            storedLease.ownerId !== lease.ownerId ||
            storedLease.fence !== lease.fence ||
            storedLease.key !== commandId ||
            !operation.inflight ||
            operation.inflight.ownerId !== lease.ownerId ||
            operation.inflight.fence !== lease.fence
          ) {
            return { recorded: false, reason: "lease_lost" };
          }

          if (isAcceptedResult(result)) {
            if (result.membershipId !== operation.membershipId || result.instanceEpoch !== operation.instanceEpoch) {
              return { recorded: false, reason: "membership_mismatch" };
            }
            const copy = await requestToPromise<StoredOfflineCopy | undefined>(
              tx.objectStore("copies").get(scopeKey(scope))
            );
            const currentBasis =
              copy && copy.schemaVersion === OFFLINE_SCHEMA_VERSION ? readWriteBasis(copy.snapshot) : null;
            if (
              currentBasis &&
              (currentBasis.membershipId !== result.membershipId || currentBasis.instanceEpoch !== result.instanceEpoch)
            ) {
              return { recorded: false, reason: "membership_mismatch" };
            }
            if (!resultCoversOperation(operation, result) || result.stateRevision === undefined) {
              return { recorded: false, reason: "incomplete_result" };
            }
            const accepted: StoredOfflineOperation = {
              ...operation,
              status: "accepted",
              inflight: null,
              lastError: null,
              result: structuredClone(result),
            };
            const confirmed: StoredOfflineConfirmedResult = {
              instanceId: scope.instanceId,
              principalId: scope.principalId,
              collectionId: scope.collectionId,
              commandId,
              operationVersion: OFFLINE_OPERATION_VERSION,
              scope: operation.scope,
              sequence: operation.sequence,
              membershipId: result.membershipId,
              instanceEpoch: result.instanceEpoch,
              stateRevision: result.stateRevision,
              result: structuredClone(result),
            };
            await requestToPromise(queueStore.put(accepted));
            await requestToPromise(tx.objectStore("confirmedResults").put(confirmed));
            await requestToPromise(tx.objectStore("overlays").delete(scopeKey(scope, commandId)));
            await promoteAcceptedOutgoingFiles(tx, scope, commandId, copy, result.acceptedAt);
            await markStoredLeaseExpired(tx, scope, commandId);
            return { recorded: true, accepted: true, operation: accepted };
          }

          const resolved: StoredOfflineOperation = {
            ...operation,
            status: queueStatusForResult(result),
            inflight: null,
            lastError: operationErrorFromResult(result),
            result: structuredClone(result),
          };
          await requestToPromise(queueStore.put(resolved));
          if (result.status === "membership_changed" || result.code === "membership_changed") {
            // The server proved this membership incarnation no longer applies:
            // stop every still-sendable operation of the same old basis so no
            // dependant or independent command is auto-sent under it.
            const operations = await requestToPromise<StoredOfflineOperation[]>(queueStore.getAll());
            for (const other of operations) {
              if (!recordInScope(other, scope) || other.commandId === commandId) {
                continue;
              }
              if (
                other.membershipId === operation.membershipId &&
                other.instanceEpoch === operation.instanceEpoch &&
                (other.status === "pending" || other.status === "paused")
              ) {
                await requestToPromise(
                  queueStore.put({
                    ...other,
                    status: "requires_review",
                    inflight: null,
                    lastError: { code: "membership_changed", reason: "membership_changed" },
                  } satisfies StoredOfflineOperation)
                );
              }
            }
          }
          await markStoredLeaseExpired(tx, scope, commandId);
          return { recorded: true, accepted: false, operation: resolved };
        }
      );
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { recorded: false, reason: "quota_exceeded" };
      }
      return { recorded: false, reason: "transaction_failed" };
    }
  }

  /**
   * Explicit user decision to accept the server state for one unresolved
   * operation: remove its local overlay/outgoing files, apply the conflict's
   * authoritative current records to the confirmed copy when supplied, and
   * signal whether a fresh snapshot should be fetched for unknown outcomes.
   */
  async acceptServerOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string
  ): Promise<AcceptServerStateResult> {
    if (!this.writeStoresAvailable) {
      return { applied: false, reason: "schema_unavailable" };
    }
    try {
      return await this.run(
        ["principals", "copies", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"],
        "readwrite",
        async tx => {
          const principal = await requestToPromise<StoredPrincipal | undefined>(
            tx.objectStore("principals").get(scope.instanceId)
          );
          if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
            return { applied: false, reason: "principal_changed" };
          }
          const queueStore = tx.objectStore("queue");
          const queueKey = scopeKey(scope, commandId);
          const operation = await requestToPromise<StoredOfflineOperation | undefined>(queueStore.get(queueKey));
          if (!operation) {
            return { applied: false, reason: "operation_missing" };
          }
          if (operation.status === "accepted") {
            return { applied: false, reason: "already_accepted" };
          }
          const copy = await requestToPromise<StoredOfflineCopy | undefined>(
            tx.objectStore("copies").get(scopeKey(scope))
          );
          const currentBasis =
            copy && copy.schemaVersion === OFFLINE_SCHEMA_VERSION ? readWriteBasis(copy.snapshot) : null;
          if (!currentBasis || !operationMatchesWriteBasis(operation, currentBasis)) {
            return { applied: false, reason: "write_basis_mismatch" };
          }

          await requestToPromise(queueStore.delete(queueKey));
          await requestToPromise(tx.objectStore("overlays").delete(queueKey));
          await requestToPromise(tx.objectStore("confirmedResults").delete(queueKey));
          await deleteOutgoingFilesForCommand(tx, scope, commandId);
          await markStoredLeaseExpired(tx, scope, commandId);

          const result = operation.result;
          const current = result?.current;
          const removed: Record<string, string[]> = {};
          for (const conflict of result?.conflicts ?? []) {
            if (conflict.field !== "exists" || conflict.current !== false) {
              continue;
            }
            const bucket = conflictRecordBucket(conflict.recordType);
            if (bucket) {
              removed[bucket] = [...(removed[bucket] ?? []), conflict.recordId];
            }
          }
          const hasCurrent = Boolean(
            current && Object.values(current).some(list => Array.isArray(list) && list.length > 0)
          );
          const hasRemoved = Object.values(removed).some(list => list.length > 0);
          let snapshotChanged = false;
          if (hasCurrent || hasRemoved) {
            const copies = tx.objectStore("copies");
            if (copy && copy.schemaVersion === OFFLINE_SCHEMA_VERSION) {
              const snapshot = structuredClone(copy.snapshot) as unknown as OfflineWriteSnapshot;
              const previousRevision = snapshot.write?.stateRevision ?? 0;
              const effectiveRevision = Math.max(previousRevision, result?.stateRevision ?? 0);
              let partialResult: OfflineCommandResult | undefined;
              try {
                partialResult = {
                  contractVersion: OFFLINE_WRITE_CONTRACT_VERSION,
                  commandId,
                  status: "applied",
                  stateRevision: effectiveRevision,
                  membershipId: operation.membershipId,
                  instanceEpoch: operation.instanceEpoch,
                  records: current ?? {},
                  removed,
                };
                applyCommandResult(snapshot, partialResult);
                if (snapshot.write) {
                  snapshot.write = { ...snapshot.write, stateRevision: effectiveRevision };
                }
                snapshotChanged = true;
              } catch {
                snapshotChanged = false;
              }
              if (snapshotChanged && partialResult) {
                await requestToPromise(
                  copies.put({
                    ...copy,
                    snapshot: snapshot as unknown as OfflineSnapshotV1,
                  } satisfies StoredOfflineCopy)
                );
                // Protect accepted server values from a later snapshot with a
                // lower stateRevision; a snapshot at/above it replaces this overlay.
                await requestToPromise(
                  tx.objectStore("confirmedResults").put({
                    instanceId: scope.instanceId,
                    principalId: scope.principalId,
                    collectionId: scope.collectionId,
                    commandId,
                    operationVersion: OFFLINE_OPERATION_VERSION,
                    scope: operation.scope,
                    sequence: operation.sequence,
                    membershipId: operation.membershipId,
                    instanceEpoch: operation.instanceEpoch,
                    stateRevision: effectiveRevision,
                    result: partialResult,
                  } satisfies StoredOfflineConfirmedResult)
                );
              }
            }
          }
          return {
            applied: true,
            snapshotChanged,
            needsRefresh: !hasCurrent,
          };
        }
      );
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { applied: false, reason: "quota_exceeded" };
      }
      return { applied: false, reason: "transaction_failed" };
    }
  }

  /**
   * Explicit user decision to discard one unresolved local operation together
   * with its overlay and outgoing files. Accepted operations are immutable.
   */
  async discardOperation(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    commandId: string
  ): Promise<DiscardOfflineOperationResult> {
    if (!this.writeStoresAvailable) {
      return { discarded: false, reason: "schema_unavailable" };
    }
    try {
      return await this.run(
        ["principals", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"],
        "readwrite",
        async tx => {
          const principal = await requestToPromise<StoredPrincipal | undefined>(
            tx.objectStore("principals").get(scope.instanceId)
          );
          if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
            return { discarded: false, reason: "principal_changed" };
          }
          const queueStore = tx.objectStore("queue");
          const queueKey = scopeKey(scope, commandId);
          const operation = await requestToPromise<StoredOfflineOperation | undefined>(queueStore.get(queueKey));
          if (!operation) {
            return { discarded: false, reason: "operation_missing" };
          }
          if (operation.status === "accepted") {
            return { discarded: false, reason: "already_accepted" };
          }
          await requestToPromise(queueStore.delete(queueKey));
          await requestToPromise(tx.objectStore("overlays").delete(scopeKey(scope, commandId)));
          await requestToPromise(tx.objectStore("confirmedResults").delete(scopeKey(scope, commandId)));
          await deleteOutgoingFilesForCommand(tx, scope, commandId);
          await markStoredLeaseExpired(tx, scope, commandId);
          return { discarded: true };
        }
      );
    } catch (error) {
      if (isQuotaExceededError(error)) {
        return { discarded: false, reason: "quota_exceeded" };
      }
      return { discarded: false, reason: "transaction_failed" };
    }
  }

  /**
   * Read a locally previewable file of a visible copy: a committed download
   * first, otherwise a still-outgoing upload whose bytes remain on the device.
   */
  async readAvailableFile(
    scope: OfflineScope,
    fileId: string
  ): Promise<(StoredOfflineFile & { outgoing?: boolean }) | null> {
    return this.run(["principals", "copies", "files", "outgoingFiles"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return null;
      }
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return null;
      }
      const file = await requestToPromise<StoredOfflineFile | undefined>(
        tx.objectStore("files").get(scopeKey(scope, fileId))
      );
      if (file && file.schemaVersion === OFFLINE_SCHEMA_VERSION) {
        return file;
      }
      const outgoingFiles = await requestToPromise<StoredOfflineOutgoingFile[]>(
        tx.objectStore("outgoingFiles").getAll()
      );
      const outgoing = outgoingFiles.find(entry => recordInScope(entry, scope) && entry.fileId === fileId);
      if (!outgoing || outgoing.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return null;
      }
      const available: StoredOfflineFile & { outgoing?: boolean } = {
        instanceId: scope.instanceId,
        principalId: scope.principalId,
        collectionId: scope.collectionId,
        fileId: outgoing.fileId,
        schemaVersion: OFFLINE_SCHEMA_VERSION,
        blob: outgoing.blob,
        mimeType: outgoing.mimeType,
        sizeBytes: outgoing.sizeBytes,
        kind: outgoing.kind,
        snapshotVersion: copy.snapshotVersion,
        committedAt: "",
        outgoing: true,
      };
      if (outgoing.parentAttachmentId !== undefined) {
        available.parentAttachmentId = outgoing.parentAttachmentId;
      }
      return available;
    });
  }

  /** File IDs present in local storage (committed downloads or outgoing uploads). */
  async listAvailableFileIds(scope: OfflineScope): Promise<string[]> {
    return this.run(["principals", "copies", "files", "outgoingFiles"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return [];
      }
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return [];
      }
      const ids = new Set<string>();
      const files = await requestToPromise<StoredOfflineFile[]>(tx.objectStore("files").getAll());
      for (const file of files) {
        if (recordInScope(file, scope) && file.schemaVersion === OFFLINE_SCHEMA_VERSION && file.fileId) {
          ids.add(file.fileId);
        }
      }
      const outgoingFiles = await requestToPromise<StoredOfflineOutgoingFile[]>(
        tx.objectStore("outgoingFiles").getAll()
      );
      for (const file of outgoingFiles) {
        if (recordInScope(file, scope) && file.schemaVersion === OFFLINE_SCHEMA_VERSION && file.fileId) {
          ids.add(file.fileId);
        }
      }
      return [...ids];
    });
  }

  async readOutgoingFile(
    scope: OfflineScope,
    guard: OfflineWriteGuard,
    fileId: string
  ): Promise<StoredOfflineOutgoingFile | null> {
    if (!this.writeStoresAvailable) {
      return null;
    }
    return this.run(["principals", "copies", "outgoingFiles"], "readonly", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== guard.generation) {
        return null;
      }
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(tx.objectStore("copies").get(scopeKey(scope)));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return null;
      }
      const files = await requestToPromise<StoredOfflineOutgoingFile[]>(tx.objectStore("outgoingFiles").getAll());
      const file = files.find(entry => recordInScope(entry, scope) && entry.fileId === fileId);
      if (!file || file.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return null;
      }
      return file;
    });
  }
}
