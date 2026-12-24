import { findSnapshotAttachment, isBlobBackedAttachment, requiredOfflineFileIds } from "./files";
import {
  DEFAULT_FILE_SELECTION,
  OFFLINE_SCHEMA_VERSION,
  type OfflineFileSelection,
  type OfflineScope,
  type OfflineSnapshotV1,
  type OfflineVisibility,
  type TemporaryRefusalCode,
} from "./types";

export const OFFLINE_DATABASE_NAME = "thingatlas-offline";
export const OFFLINE_DATABASE_VERSION = 1;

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
}

interface StoredStaging {
  instanceId: string;
  principalId: string;
  collectionId: string;
  stagingId: string;
  kind: "snapshot";
  schemaVersion: number;
  snapshot: OfflineSnapshotV1;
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

type StoreName = "principals" | "versions" | "copies" | "files" | "staging";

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

function keyFor(store: IDBObjectStore, record: JsonRecord): IDBValidKey {
  const keyPath = store.keyPath;
  if (Array.isArray(keyPath)) {
    return keyPath.map(field => record[field]) as IDBValidKey;
  }
  return record[String(keyPath)] as IDBValidKey;
}

async function deleteMatching(store: IDBObjectStore, predicate: (record: JsonRecord) => boolean): Promise<void> {
  const records = await requestToPromise<JsonRecord[]>(store.getAll());
  for (const record of records) {
    if (predicate(record)) {
      await requestToPromise(store.delete(keyFor(store, record)));
    }
  }
}

function normalizeStoredSnapshot(snapshot: OfflineSnapshotV1): OfflineSnapshotV1 {
  if (Array.isArray(snapshot.collection.legacyLabelOrigins)) {
    return snapshot;
  }
  return {
    ...snapshot,
    collection: { ...snapshot.collection, legacyLabelOrigins: [] },
  };
}

function normalizeStoredCopy(copy: StoredOfflineCopy | null): StoredOfflineCopy | null {
  if (!copy) {
    return null;
  }
  const snapshot = normalizeStoredSnapshot(copy.snapshot);
  return snapshot === copy.snapshot ? copy : { ...copy, snapshot };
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

  private constructor(db: IDBDatabase) {
    this.db = db;
  }

  static open(options: OfflineStoreOptions = {}): Promise<OfflineStore> {
    const factory = options.indexedDB ?? globalThis.indexedDB;
    if (!factory) {
      return Promise.reject(new Error("IndexedDB is unavailable"));
    }

    return new Promise((resolve, reject) => {
      const request = factory.open(options.databaseName ?? OFFLINE_DATABASE_NAME, OFFLINE_DATABASE_VERSION);
      request.onupgradeneeded = () => {
        const db = request.result;
        if (!db.objectStoreNames.contains("principals")) {
          db.createObjectStore("principals", { keyPath: "instanceId" });
        }
        if (!db.objectStoreNames.contains("versions")) {
          db.createObjectStore("versions", { keyPath: ["instanceId", "principalId", "collectionId"] });
        }
        if (!db.objectStoreNames.contains("copies")) {
          db.createObjectStore("copies", { keyPath: ["instanceId", "principalId", "collectionId"] });
        }
        if (!db.objectStoreNames.contains("files")) {
          db.createObjectStore("files", { keyPath: ["instanceId", "principalId", "collectionId", "fileId"] });
        }
        if (!db.objectStoreNames.contains("staging")) {
          db.createObjectStore("staging", {
            keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
          });
        }
      };
      request.onsuccess = () => resolve(new OfflineStore(request.result));
      request.onerror = () => reject(request.error ?? new Error("Failed to open IndexedDB"));
      request.onblocked = () => reject(new Error("IndexedDB upgrade is blocked by another tab"));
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
    return this.run(["principals", "versions", "copies", "files", "staging"], "readwrite", async tx => {
      const principals = tx.objectStore("principals");
      const existing = await requestToPromise<StoredPrincipal | undefined>(principals.get(instanceId));
      let generation = existing?.generation ?? 0;

      if (!existing || existing.principalId !== principalId) {
        generation += 1;
        for (const name of ["versions", "copies", "files", "staging"] as const) {
          const store = tx.objectStore(name);
          await deleteMatching(store, record => record.instanceId === instanceId && record.principalId !== principalId);
        }
        await requestToPromise(principals.put({ instanceId, principalId, generation } satisfies StoredPrincipal));
      }

      // Cold start: anything left in staging belongs to an interrupted update.
      const staging = tx.objectStore("staging");
      await deleteMatching(staging, record => record.instanceId === instanceId);
      return generation;
    });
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
    await this.run(["principals", "versions", "copies", "files", "staging"], "readwrite", async tx => {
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

      for (const name of ["versions", "copies", "files", "staging"] as const) {
        const store = tx.objectStore(name);
        await deleteMatching(store, record => record.instanceId === instanceId && record.principalId === principalId);
      }
    });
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
        tx.objectStore("versions").get([scope.instanceId, scope.principalId, scope.collectionId])
      );
      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get([scope.instanceId, scope.principalId, scope.collectionId])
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
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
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
        } satisfies StoredVersion)
      );

      const storedCopy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get([scope.instanceId, scope.principalId, scope.collectionId])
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
    createdAt: string
  ): Promise<boolean> {
    return this.run(["principals", "versions", "staging"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== base.generation) {
        return false;
      }

      const version = await requestToPromise<StoredVersion | undefined>(
        tx.objectStore("versions").get([scope.instanceId, scope.principalId, scope.collectionId])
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
  ): Promise<{ applied: boolean; reason?: "principal_changed" | "stale_revision" | "missing_staging" }> {
    return this.run(["principals", "versions", "copies", "files", "staging"], "readwrite", async tx => {
      const stagingStore = tx.objectStore("staging");
      const stagingKey = [scope.instanceId, scope.principalId, scope.collectionId, stagingId];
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
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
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
      const copyKey = [scope.instanceId, scope.principalId, scope.collectionId];
      const existingStored = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(copyKey));
      const existing =
        existingStored && existingStored.schemaVersion === OFFLINE_SCHEMA_VERSION ? existingStored : null;

      const allowed = referencedFileIds(staging.snapshot);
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
        } satisfies StoredVersion)
      );
      await requestToPromise(stagingStore.delete(stagingKey));
      return { applied: true };
    });
  }

  async deleteStaging(scope: OfflineScope, stagingId: string): Promise<void> {
    await this.run(["staging"], "readwrite", async tx => {
      await requestToPromise(
        tx.objectStore("staging").delete([scope.instanceId, scope.principalId, scope.collectionId, stagingId])
      );
    });
  }

  async applyTemporaryRefusal(
    scope: OfflineScope,
    code: TemporaryRefusalCode,
    expected: OfflineUpdateToken,
    hiddenAt: string
  ): Promise<{ applied: boolean; reason?: "principal_changed" | "superseded" }> {
    return this.run(["principals", "versions", "copies", "staging"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const versions = tx.objectStore("versions");
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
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
      const copyKey = [scope.instanceId, scope.principalId, scope.collectionId];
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

      return { applied: true };
    });
  }

  async applyFinalRefusal(
    scope: OfflineScope,
    expected: OfflineUpdateToken
  ): Promise<{ applied: boolean; reason?: "principal_changed" | "superseded" }> {
    return this.run(["principals", "versions", "copies", "files", "staging"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const versions = tx.objectStore("versions");
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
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
        } satisfies StoredVersion)
      );

      await requestToPromise(
        tx.objectStore("copies").delete([scope.instanceId, scope.principalId, scope.collectionId])
      );
      for (const name of ["files", "staging"] as const) {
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
    await this.run(["versions", "copies", "files", "staging"], "readwrite", async tx => {
      const versions = tx.objectStore("versions");
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      await requestToPromise(
        versions.put({
          instanceId: scope.instanceId,
          principalId: scope.principalId,
          collectionId: scope.collectionId,
          revision: (version?.revision ?? 0) + 1,
          sequence: (version?.sequence ?? 0) + 1,
        } satisfies StoredVersion)
      );

      await requestToPromise(
        tx.objectStore("copies").delete([scope.instanceId, scope.principalId, scope.collectionId])
      );
      for (const name of ["files", "staging"] as const) {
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
    return this.run(["principals", "copies", "files"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId) {
        return { applied: false, removedFileIds: [] };
      }

      const copies = tx.objectStore("copies");
      const copyKey = [scope.instanceId, scope.principalId, scope.collectionId];
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(copies.get(copyKey));
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return { applied: false, removedFileIds: [] };
      }

      const normalized = normalizeSelection(selection);
      await requestToPromise(copies.put({ ...copy, selection: normalized } satisfies StoredOfflineCopy));

      const allowed = new Set(requiredOfflineFileIds(copy.snapshot, normalized));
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
          await requestToPromise(
            filesStore.delete([scope.instanceId, scope.principalId, scope.collectionId, file.fileId])
          );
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

      const copy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get([scope.instanceId, scope.principalId, scope.collectionId])
      );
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
  ): Promise<{ applied: boolean; reason?: "principal_changed" | "not_saved" | "not_referenced" | "not_selected" }> {
    return this.run(["principals", "versions", "copies", "files"], "readwrite", async tx => {
      const principal = await requestToPromise<StoredPrincipal | undefined>(
        tx.objectStore("principals").get(scope.instanceId)
      );
      if (principal?.principalId !== scope.principalId || principal.generation !== expected.generation) {
        return { applied: false, reason: "principal_changed" };
      }

      const copies = tx.objectStore("copies");
      const copy = await requestToPromise<StoredOfflineCopy | undefined>(
        copies.get([scope.instanceId, scope.principalId, scope.collectionId])
      );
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
      const versionKey = [scope.instanceId, scope.principalId, scope.collectionId];
      const version = await requestToPromise<StoredVersion | undefined>(versions.get(versionKey));
      if (version) {
        await requestToPromise(versions.put({ ...version, revision: version.revision + 1 } satisfies StoredVersion));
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

      const copy = await requestToPromise<StoredOfflineCopy | undefined>(
        tx.objectStore("copies").get([scope.instanceId, scope.principalId, scope.collectionId])
      );
      if (!copy || copy.schemaVersion !== OFFLINE_SCHEMA_VERSION || copy.visibility !== "visible") {
        return null;
      }

      const file = await requestToPromise<StoredOfflineFile | undefined>(
        tx.objectStore("files").get([scope.instanceId, scope.principalId, scope.collectionId, fileId])
      );
      if (!file || file.schemaVersion !== OFFLINE_SCHEMA_VERSION) {
        return null;
      }
      return file;
    });
  }
}
