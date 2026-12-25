import { IDBDatabase, IDBFactory, IDBObjectStore } from "fake-indexeddb";
import { afterEach, describe, expect, test, vi } from "vitest";
import {
  loadOfflineWriteExamples,
  offlineWriteResultFixture,
  writePreparedSnapshotFixture,
} from "../../test/support/offline-write-fixtures";
import { buildLocalSnapshot } from "./overlay";
import { OfflineStore, OFFLINE_DATABASE_NAME, OFFLINE_DATABASE_VERSION } from "./store";
import { OFFLINE_SCHEMA_VERSION, type OfflineScope, type OfflineSnapshotV1 } from "./types";
import {
  OFFLINE_OPERATION_VERSION,
  hasCompleteWritePreparedSnapshot,
  readWriteBasis,
  resultCoversOperation,
  validateCommandResult,
  type OfflineCommandResult,
  type OfflineNewOperation,
  type OfflineQueuedOperation,
  type OfflineWriteSnapshot,
  type StoredOfflineConfirmedResult,
  type StoredOfflineLease,
  type StoredOfflineOperation,
  type StoredOfflineOutgoingFile,
  type StoredOfflineOverlay,
} from "./write-queue";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const USER_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const COLLECTION_A = examples.ids.collectionId!;
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-9bbb-bbbbbbbbbbbb";
const ENTITY_ID = examples.ids.itemDrill!;
const ORIGINAL_ID = examples.ids.attachmentPhoto!;
const THUMBNAIL_ID = examples.ids.thumbnailPhoto!;
const OFFLINE_FILE_ID = examples.ids.fileOfflineNote!;
const COMMAND_UPDATE_NAME = examples.ids.commandUpdateName!;
const COMMAND_UPDATE_NOTES = examples.ids.commandUpdateNotes!;
const FIXTURE_WRITE = examples.snapshot.write!;

const stores: OfflineStore[] = [];

afterEach(() => {
  vi.restoreAllMocks();
  for (const store of stores.splice(0)) {
    store.close();
  }
});

function scope(collectionId = COLLECTION_A, principalId = USER_A, instanceId = INSTANCE_ID): OfflineScope {
  return { instanceId, principalId, collectionId };
}

function preparedSnapshot(
  options: {
    stateRevision?: number;
    snapshotVersion?: string;
    withoutAttachments?: boolean;
  } = {}
): OfflineWriteSnapshot {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.snapshotVersion = options.snapshotVersion ?? snapshot.snapshotVersion;
  if (options.stateRevision !== undefined) {
    snapshot.write = {
      ...snapshot.write!,
      stateRevision: options.stateRevision,
    };
  }
  if (options.withoutAttachments) {
    for (const entity of snapshot.entities) {
      entity.attachments = [];
    }
  }
  return snapshot;
}

function legacySnapshot(): OfflineSnapshotV1 {
  const snapshot = structuredClone(writePreparedSnapshotFixture()) as unknown as Record<string, unknown>;
  delete snapshot.write;
  delete snapshot.templates;
  delete snapshot.maintenanceEntries;
  for (const tag of snapshot.tags as Array<Record<string, unknown>>) {
    delete tag.version;
  }
  for (const type of snapshot.entityTypes as Array<Record<string, unknown>>) {
    delete type.version;
    delete type.defaultTemplateId;
  }
  for (const entity of snapshot.entities as Array<Record<string, unknown>>) {
    delete entity.version;
    for (const attachment of entity.attachments as Array<Record<string, unknown>>) {
      delete attachment.version;
    }
  }
  return snapshot as unknown as OfflineSnapshotV1;
}

async function withRawDb<T>(factory: IDBFactory, action: (db: IDBDatabase) => Promise<T>): Promise<T> {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const request = factory.open(OFFLINE_DATABASE_NAME);
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
  try {
    return await action(db);
  } finally {
    db.close();
  }
}

function requestResult<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

function done(transaction: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    transaction.oncomplete = () => resolve();
    transaction.onerror = () => reject(transaction.error);
    transaction.onabort = () => reject(transaction.error);
  });
}

async function rawGetAll<T>(factory: IDBFactory, storeName: string): Promise<T[]> {
  return withRawDb(factory, async db => {
    if (!db.objectStoreNames.contains(storeName)) {
      return [];
    }
    const tx = db.transaction(storeName, "readonly");
    return requestResult<T[]>(tx.objectStore(storeName).getAll());
  });
}

async function rawGet<T>(factory: IDBFactory, storeName: string, key: IDBValidKey): Promise<T | undefined> {
  return withRawDb(factory, async db => {
    if (!db.objectStoreNames.contains(storeName)) {
      return undefined;
    }
    const tx = db.transaction(storeName, "readonly");
    return requestResult<T | undefined>(tx.objectStore(storeName).get(key));
  });
}

async function rawPut(factory: IDBFactory, storeName: string, value: unknown): Promise<void> {
  await withRawDb(factory, async db => {
    const write = db.transaction(storeName, "readwrite");
    const completion = done(write);
    write.objectStore(storeName).put(value);
    await completion;
  });
}

async function openStore(factory: IDBFactory): Promise<OfflineStore> {
  const store = await OfflineStore.open({ indexedDB: factory });
  stores.push(store);
  return store;
}

interface SeededCopy {
  factory: IDBFactory;
  store: OfflineStore;
  scope: OfflineScope;
  generation: number;
  snapshot: OfflineWriteSnapshot;
}

async function seedPreparedCopy(
  options: {
    factory?: IDBFactory;
    principalId?: string;
    collectionId?: string;
    snapshot?: OfflineWriteSnapshot;
    files?: Array<{
      fileId: string;
      body: string;
      kind?: "original" | "thumbnail";
      mimeType?: string;
    }>;
  } = {}
): Promise<SeededCopy> {
  const factory = options.factory ?? new IDBFactory();
  const targetScope = scope(options.collectionId ?? COLLECTION_A, options.principalId ?? USER_A);
  const snapshot = options.snapshot ?? preparedSnapshot();
  const store = await openStore(factory);
  const generation = await store.activatePrincipal(INSTANCE_ID, targetScope.principalId);
  await rawPut(factory, "versions", {
    instanceId: targetScope.instanceId,
    principalId: targetScope.principalId,
    collectionId: targetScope.collectionId,
    revision: 1,
    sequence: 1,
    operationSequence: 0,
  });
  await rawPut(factory, "copies", {
    instanceId: targetScope.instanceId,
    principalId: targetScope.principalId,
    collectionId: targetScope.collectionId,
    schemaVersion: OFFLINE_SCHEMA_VERSION,
    snapshot: snapshot as unknown as OfflineSnapshotV1,
    snapshotVersion: snapshot.snapshotVersion,
    capturedAt: snapshot.capturedAt,
    visibility: "visible",
    hiddenReason: null,
    selection: { originalTypes: ["photo"], originalIds: [] },
    lastConfirmedAt: snapshot.capturedAt,
    updatedAt: snapshot.capturedAt,
  });
  for (const file of options.files ?? []) {
    const saved = await store.putCommittedFile(targetScope, {
      fileId: file.fileId,
      blob: new Blob([file.body], { type: file.mimeType ?? "image/jpeg" }),
      mimeType: file.mimeType ?? "image/jpeg",
      sizeBytes: new TextEncoder().encode(file.body).byteLength,
      kind: file.kind ?? (file.fileId === THUMBNAIL_ID ? "thumbnail" : "original"),
      ...(file.fileId === THUMBNAIL_ID ? { parentAttachmentId: ORIGINAL_ID } : {}),
      committedAt: snapshot.capturedAt,
    });
    expect(saved).toBe(true);
  }
  return { factory, store, scope: targetScope, generation, snapshot };
}

function newOperation(overrides: Partial<OfflineNewOperation> & { scope?: OfflineScope } = {}): OfflineNewOperation {
  const targetScope = overrides.scope ?? scope();
  const commandId = overrides.commandId ?? COMMAND_UPDATE_NAME;
  const set = overrides.localEffect?.set ?? { name: "Cordless drill 18 V" };
  return {
    operationVersion: OFFLINE_OPERATION_VERSION,
    commandId,
    batchId: overrides.batchId ?? null,
    scope: targetScope,
    membershipId: overrides.membershipId ?? FIXTURE_WRITE.membershipId,
    instanceEpoch: overrides.instanceEpoch ?? FIXTURE_WRITE.instanceEpoch,
    type: overrides.type ?? "entity.update",
    intent: overrides.intent ?? {
      entityId: ENTITY_ID,
      scalars: { set, expected: { name: "Cordless drill" } },
    },
    dependsOn: overrides.dependsOn ?? [],
    resolvedWire: overrides.resolvedWire ?? null,
    localEffect: overrides.localEffect ?? {
      kind: "entity.update",
      entityId: ENTITY_ID,
      set,
    },
    outgoingFileIds: overrides.outgoingFileIds ?? [],
  };
}

function resultFor(fixtureName: string, overrides: Partial<OfflineCommandResult> = {}): OfflineCommandResult {
  return { ...offlineWriteResultFixture(fixtureName), ...overrides };
}

async function seedOutgoingFileOperation(
  seeded: SeededCopy,
  commandId: string,
  options: { fileId?: string; body?: string; effectEntityId?: string } = {}
) {
  const fileId = options.fileId ?? OFFLINE_FILE_ID;
  const body = options.body ?? "hello";
  const result = await seeded.store.saveOperation(
    seeded.scope,
    { generation: seeded.generation },
    newOperation({
      commandId,
      type: "attachment.createFile",
      intent: {
        attachmentId: fileId,
        entityId: ENTITY_ID,
        title: "offline-note.txt",
      },
      localEffect: {
        kind: "attachment.createFile",
        entityId: ENTITY_ID,
        attachmentId: fileId,
        attachmentType: "attachment",
        title: "offline-note.txt",
        mimeType: "text/plain",
        sizeBytes: 5,
        primary: false,
      },
      outgoingFileIds: [fileId],
    }),
    [
      {
        fileId,
        blob: new Blob([body], { type: "text/plain" }),
        mimeType: "text/plain",
        sizeBytes: body.length,
        kind: "original",
        title: "offline-note.txt",
      },
    ]
  );
  expect(result.saved).toBe(true);
  return result;
}

describe("offline write storage migration and cold start", () => {
  test("upgrades a legacy version 1 database without dropping snapshots, files, selections or settings", async () => {
    const factory = new IDBFactory();
    const legacy = legacySnapshot();
    const oldFactoryDb = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = factory.open(OFFLINE_DATABASE_NAME, 1);
      request.onupgradeneeded = () => {
        const db = request.result;
        db.createObjectStore("principals", { keyPath: "instanceId" });
        db.createObjectStore("versions", {
          keyPath: ["instanceId", "principalId", "collectionId"],
        });
        db.createObjectStore("copies", {
          keyPath: ["instanceId", "principalId", "collectionId"],
        });
        db.createObjectStore("files", {
          keyPath: ["instanceId", "principalId", "collectionId", "fileId"],
        });
        db.createObjectStore("staging", {
          keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
        });
        db.createObjectStore("preferences", { keyPath: "key" });
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    oldFactoryDb.close();

    const targetScope = scope();
    await rawPut(factory, "principals", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      generation: 1,
    });
    await rawPut(factory, "versions", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      collectionId: COLLECTION_A,
      revision: 2,
      sequence: 3,
    });
    await rawPut(factory, "copies", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      collectionId: COLLECTION_A,
      schemaVersion: OFFLINE_SCHEMA_VERSION,
      snapshot: legacy,
      snapshotVersion: legacy.snapshotVersion,
      capturedAt: legacy.capturedAt,
      visibility: "visible",
      hiddenReason: null,
      selection: { originalTypes: ["photo"], originalIds: [ORIGINAL_ID] },
      lastConfirmedAt: legacy.capturedAt,
      updatedAt: legacy.capturedAt,
    });
    await rawPut(factory, "files", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      collectionId: COLLECTION_A,
      fileId: ORIGINAL_ID,
      schemaVersion: OFFLINE_SCHEMA_VERSION,
      blob: new Blob(["old-file"], { type: "image/jpeg" }),
      mimeType: "image/jpeg",
      sizeBytes: 8,
      kind: "original",
      snapshotVersion: legacy.snapshotVersion,
      committedAt: legacy.capturedAt,
    });
    await rawPut(factory, "preferences", { key: "theme", value: "dark" });

    const store = await openStore(factory);
    expect(OFFLINE_DATABASE_VERSION).toBe(2);
    await withRawDb(factory, async db => {
      expect(db.version).toBe(2);
      for (const name of ["queue", "overlays", "confirmedResults", "outgoingFiles", "leases"]) {
        expect(db.objectStoreNames.contains(name)).toBe(true);
      }
      expect(db.objectStoreNames.contains("preferences")).toBe(true);
    });
    expect(await rawGet(factory, "preferences", "theme")).toEqual({
      key: "theme",
      value: "dark",
    });

    const read = await store.readCollection(targetScope);
    expect(read.active).toBe(true);
    expect(read.generation).toBe(1);
    expect(read.copy?.snapshot.snapshotVersion).toBe(legacy.snapshotVersion);
    expect(read.copy?.selection).toEqual({
      originalTypes: ["photo"],
      originalIds: [ORIGINAL_ID],
    });
    expect(read.committedFileIds).toEqual([ORIGINAL_ID]);
    expect(await (await store.readFile(targetScope, ORIGINAL_ID))?.blob.text()).toBe("old-file");

    // Migrated copies stay read-only until a fresh write-prepared snapshot.
    const view = await store.readLocalView(targetScope, { generation: 1 });
    expect(view).toMatchObject({
      active: true,
      saved: true,
      visible: true,
      writePrepared: false,
    });
    expect(view.snapshot?.collection.name).toBe(examples.snapshot.collection.name);
    const saved = await store.saveOperation(targetScope, { generation: 1 }, newOperation());
    expect(saved).toEqual({ saved: false, reason: "not_write_prepared" });
    expect(await rawGetAll(factory, "queue")).toHaveLength(0);
    expect(await rawGetAll(factory, "overlays")).toHaveLength(0);
  });

  test("a failed schema upgrade leaves the old read-only store usable and queue disabled", async () => {
    const factory = new IDBFactory();
    const legacy = legacySnapshot();
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = factory.open(OFFLINE_DATABASE_NAME, 1);
      request.onupgradeneeded = () => {
        const opened = request.result;
        opened.createObjectStore("principals", { keyPath: "instanceId" });
        opened.createObjectStore("versions", {
          keyPath: ["instanceId", "principalId", "collectionId"],
        });
        opened.createObjectStore("copies", {
          keyPath: ["instanceId", "principalId", "collectionId"],
        });
        opened.createObjectStore("files", {
          keyPath: ["instanceId", "principalId", "collectionId", "fileId"],
        });
        opened.createObjectStore("staging", {
          keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
        });
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    db.close();
    await rawPut(factory, "principals", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      generation: 1,
    });
    await rawPut(factory, "copies", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      collectionId: COLLECTION_A,
      schemaVersion: OFFLINE_SCHEMA_VERSION,
      snapshot: legacy,
      snapshotVersion: legacy.snapshotVersion,
      capturedAt: legacy.capturedAt,
      visibility: "visible",
      hiddenReason: null,
      selection: { originalTypes: [], originalIds: [] },
      lastConfirmedAt: legacy.capturedAt,
      updatedAt: legacy.capturedAt,
    });

    const originalCreate = IDBDatabase.prototype.createObjectStore;
    const createSpy = vi.spyOn(IDBDatabase.prototype, "createObjectStore").mockImplementation(function (
      this: IDBDatabase,
      name: string,
      options?: IDBObjectStoreParameters
    ) {
      if (name === "queue") {
        throw new DOMException("storage full", "QuotaExceededError");
      }
      return originalCreate.call(this, name, options);
    });

    const store = await openStore(factory);
    createSpy.mockRestore();
    expect(await withRawDb(factory, db => Promise.resolve(db.version))).toBe(1);
    const targetScope = scope();
    const read = await store.readCollection(targetScope);
    expect(read.active).toBe(true);
    expect(read.copy?.snapshot.snapshotVersion).toBe(legacy.snapshotVersion);
    const view = await store.readLocalView(targetScope, { generation: 1 });
    expect(view).toMatchObject({
      active: true,
      saved: true,
      visible: true,
      writePrepared: false,
    });
    expect(view.snapshot?.snapshotVersion).toBe(legacy.snapshotVersion);
    expect(await store.saveOperation(targetScope, { generation: 1 }, newOperation())).toEqual({
      saved: false,
      reason: "schema_unavailable",
    });
  });

  test("a saved change is visible after a cold restart without a network", async () => {
    const seeded = await seedPreparedCopy();
    const saved = await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    expect(saved.saved).toBe(true);
    seeded.store.close();

    const reopened = await openStore(seeded.factory);
    const generation = await reopened.activatePrincipal(INSTANCE_ID, USER_A);
    expect(generation).toBe(seeded.generation);
    const view = await reopened.readLocalView(seeded.scope, { generation });
    expect(view).toMatchObject({
      active: true,
      saved: true,
      visible: true,
      writePrepared: true,
      snapshotVersion: "snap_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(view.confirmedSnapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill");
    expect(view.operations).toHaveLength(1);
    expect(view.operations[0]).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "pending",
      operationVersion: 1,
    });
    expect(view.counts).toMatchObject({ pending: 1, totalOutstanding: 1 });
  });
});

describe("offline write queue atomicity, overlays and snapshots", () => {
  test("saves dependencies and the local effect atomically, and rejects missing dependencies without writes", async () => {
    const seeded = await seedPreparedCopy();
    const first = await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    expect(first.saved).toBe(true);
    const second = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: COMMAND_UPDATE_NOTES,
        dependsOn: [COMMAND_UPDATE_NAME],
        intent: { entityId: ENTITY_ID, scalars: { set: { notes: "depends on name" } } },
        localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes: "depends on name" } },
      })
    );
    expect(second.saved).toBe(true);
    const storedSecond = await rawGet<StoredOfflineOperation>(seeded.factory, "queue", [
      INSTANCE_ID,
      USER_A,
      COLLECTION_A,
      COMMAND_UPDATE_NOTES,
    ]);
    expect(storedSecond?.dependsOn).toEqual([COMMAND_UPDATE_NAME]);

    const blocked = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NOTES,
      "tab-a",
      1000,
      1000
    );
    expect(blocked).toMatchObject({
      claimed: false,
      reason: "dependency_blocked",
      operation: { status: "paused", lastError: { code: "dependency_blocked" } },
    });
    const firstClaim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-a",
      1000,
      1000
    );
    expect(firstClaim.claimed).toBe(true);
    expect(
      await seeded.store.recordOutcome(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NAME,
        resultFor("entityUpdateNameApplied", { commandId: COMMAND_UPDATE_NAME }),
        firstClaim.lease!
      )
    ).toMatchObject({ recorded: true, accepted: true });
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NOTES,
        "tab-a",
        1000,
        1000
      )
    ).toMatchObject({ claimed: true });

    const missing = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e92",
        dependsOn: ["0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e99"],
      })
    );
    expect(missing).toEqual({ saved: false, reason: "missing_dependency" });
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(2);
    expect(await rawGetAll(seeded.factory, "overlays")).toHaveLength(1);
    expect(
      await rawGet<{ operationSequence?: number }>(seeded.factory, "versions", [INSTANCE_ID, USER_A, COLLECTION_A])
    ).toMatchObject({ operationSequence: 2 });
  });

  test("quota or interrupted transaction failure leaves no partial operation, overlay or outgoing file", async () => {
    const seeded = await seedPreparedCopy();
    const first = await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",
      body: "first",
    });
    expect(first.saved).toBe(true);
    const beforeQueue = await rawGetAll<StoredOfflineOperation>(seeded.factory, "queue");
    const beforeOverlays = await rawGetAll<StoredOfflineOverlay>(seeded.factory, "overlays");
    const beforeOutgoing = await rawGetAll<StoredOfflineOutgoingFile>(seeded.factory, "outgoingFiles");
    const beforeVersion = await rawGet<{ operationSequence?: number }>(seeded.factory, "versions", [
      INSTANCE_ID,
      USER_A,
      COLLECTION_A,
    ]);

    const originalAdd = IDBObjectStore.prototype.add;
    vi.spyOn(IDBObjectStore.prototype, "add").mockImplementation(function (
      this: IDBObjectStore,
      value: unknown,
      key?: IDBValidKey
    ) {
      if (this.name === "outgoingFiles") {
        throw new DOMException("storage full", "QuotaExceededError");
      }
      return originalAdd.call(this, value, key);
    });

    const failedFileId = "ffffffff-ffff-4fff-8fff-ffffffffffff";
    const failed = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e91",
        type: "attachment.createFile",
        intent: { attachmentId: failedFileId, entityId: ENTITY_ID },
        localEffect: {
          kind: "attachment.createFile",
          entityId: ENTITY_ID,
          attachmentId: failedFileId,
          attachmentType: "attachment",
          title: "second.txt",
          mimeType: "text/plain",
          sizeBytes: 6,
        },
        outgoingFileIds: [failedFileId],
      }),
      [
        {
          fileId: failedFileId,
          blob: new Blob(["second"], { type: "text/plain" }),
          mimeType: "text/plain",
          sizeBytes: 6,
        },
      ]
    );
    vi.restoreAllMocks();

    expect(failed).toMatchObject({ saved: false, reason: "quota_exceeded" });
    expect(await rawGetAll(seeded.factory, "queue")).toEqual(beforeQueue);
    expect(await rawGetAll(seeded.factory, "overlays")).toEqual(beforeOverlays);
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toEqual(beforeOutgoing);
    expect(JSON.stringify(beforeQueue)).not.toContain('"first"');
    expect(
      await rawGet<{ operationSequence?: number }>(seeded.factory, "versions", [INSTANCE_ID, USER_A, COLLECTION_A])
    ).toEqual(beforeVersion);
    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.operations.map(operation => operation.commandId)).toEqual(["0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90"]);
    expect(view.counts.totalOutstanding).toBe(1);
    expect(
      await seeded.store.readOutgoingFile(
        seeded.scope,
        { generation: seeded.generation },
        "ffffffff-ffff-4fff-8fff-ffffffffffff"
      )
    ).toBeNull();

    // A generic transaction error also rolls back every partial write.
    const originalAddAgain = IDBObjectStore.prototype.add;
    vi.spyOn(IDBObjectStore.prototype, "add").mockImplementation(function (
      this: IDBObjectStore,
      value: unknown,
      key?: IDBValidKey
    ) {
      if (this.name === "outgoingFiles") {
        throw new Error("write failed");
      }
      return originalAddAgain.call(this, value, key);
    });
    const failedAgainFileId = "abababab-abab-4bab-8bab-abababababab";
    const failedAgain = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e93",
        type: "attachment.createFile",
        intent: { attachmentId: failedAgainFileId, entityId: ENTITY_ID },
        localEffect: {
          kind: "attachment.createFile",
          entityId: ENTITY_ID,
          attachmentId: failedAgainFileId,
          attachmentType: "attachment",
          title: "third.txt",
          mimeType: "text/plain",
          sizeBytes: 5,
        },
        outgoingFileIds: [failedAgainFileId],
      }),
      [
        {
          fileId: failedAgainFileId,
          blob: new Blob(["third"], { type: "text/plain" }),
          mimeType: "text/plain",
          sizeBytes: 5,
        },
      ]
    );
    vi.restoreAllMocks();
    expect(failedAgain).toEqual({ saved: false, reason: "transaction_failed" });
    expect(await rawGetAll(seeded.factory, "queue")).toEqual(beforeQueue);
    expect(await rawGetAll(seeded.factory, "overlays")).toEqual(beforeOverlays);
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toEqual(beforeOutgoing);
  });

  test("confirming an older command never removes a newer local edit on the same record", async () => {
    const seeded = await seedPreparedCopy();
    const savedOlder = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation()
    );
    expect(savedOlder.saved).toBe(true);
    const savedNewer = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: COMMAND_UPDATE_NOTES,
        intent: {
          entityId: ENTITY_ID,
          scalars: { set: { name: "Cordless drill 20 V" } },
        },
        localEffect: {
          kind: "entity.update",
          entityId: ENTITY_ID,
          set: { name: "Cordless drill 20 V" },
        },
      })
    );
    expect(savedNewer.saved).toBe(true);
    const before = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(before.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 20 V");

    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-a",
      1000,
      1000
    );
    expect(claim.claimed).toBe(true);
    const outcome = await seeded.store.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      resultFor("entityUpdateNameApplied", { commandId: COMMAND_UPDATE_NAME }),
      claim.lease!
    );
    expect(outcome).toMatchObject({ recorded: true, accepted: true });

    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    const entity = view.snapshot?.entities.find(entry => entry.id === ENTITY_ID);
    expect(entity?.name).toBe("Cordless drill 20 V");
    expect(view.operations.map(operation => [operation.commandId, operation.status])).toEqual([
      [COMMAND_UPDATE_NAME, "accepted"],
      [COMMAND_UPDATE_NOTES, "pending"],
    ]);
    expect(view.overlays.map(overlay => overlay.commandId)).toEqual([COMMAND_UPDATE_NOTES]);
    expect(view.counts).toMatchObject({
      accepted: 1,
      pending: 1,
      totalOutstanding: 1,
    });
    const confirmed = await rawGetAll<StoredOfflineConfirmedResult>(seeded.factory, "confirmedResults");
    expect(confirmed.map(record => [record.commandId, record.stateRevision])).toEqual([[COMMAND_UPDATE_NAME, 43]]);
  });

  test("snapshot changes preserve pending operations, accepted overlays and files needed by the queue", async () => {
    const seeded = await seedPreparedCopy({
      files: [
        {
          fileId: ORIGINAL_ID,
          body: "original-photo",
          kind: "original",
          mimeType: "image/jpeg",
        },
        {
          fileId: THUMBNAIL_ID,
          body: "thumb-photo",
          kind: "thumbnail",
          mimeType: "image/jpeg",
        },
      ],
    });
    await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    // An unresolved local attachment update keeps the original file ID needed.
    const attachmentUpdate = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e91",
        type: "attachment.update",
        intent: {
          entityId: ENTITY_ID,
          attachmentId: ORIGINAL_ID,
          set: { title: "renamed.jpg" },
        },
        localEffect: {
          kind: "attachment.update",
          entityId: ENTITY_ID,
          attachmentId: ORIGINAL_ID,
          set: { title: "renamed.jpg" },
        },
      })
    );
    expect(attachmentUpdate.saved).toBe(true);

    // Publish a newer snapshot that no longer references either old attachment.
    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const nextSnapshot = preparedSnapshot({
      snapshotVersion: "snap_after_swap",
      stateRevision: 60,
      withoutAttachments: true,
    });
    expect(
      await seeded.store.stageSnapshot(
        seeded.scope,
        "stage-swap-1",
        nextSnapshot as unknown as OfflineSnapshotV1,
        token,
        "2026-12-22T10:00:00Z"
      )
    ).toBe(true);
    const published = await seeded.store.publishStagedSnapshot(
      seeded.scope,
      "stage-swap-1",
      token,
      "2026-12-22T10:00:00Z"
    );
    expect(published).toEqual({ applied: true });

    expect(await seeded.store.readFile(seeded.scope, ORIGINAL_ID)).not.toBeNull();
    expect(await seeded.store.readFile(seeded.scope, THUMBNAIL_ID)).toBeNull();
    const outgoing = await seeded.store.readOutgoingFile(
      seeded.scope,
      { generation: seeded.generation },
      OFFLINE_FILE_ID
    );
    expect(await outgoing?.blob.text()).toBe("hello");

    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.snapshotVersion).toBe("snap_after_swap");
    expect(view.operations.map(operation => operation.commandId)).toEqual([
      "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
      "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e91",
    ]);
    expect(view.overlays).toHaveLength(2);
    expect(view.counts.totalOutstanding).toBe(2);
  });

  test("a snapshot with a lower state revision does not undo an accepted result; a caught-up snapshot drops the overlay", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-a",
      1000,
      1000
    );
    await seeded.store.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      resultFor("entityUpdateNameApplied", { commandId: COMMAND_UPDATE_NAME }),
      claim.lease!
    );

    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const lowerSnapshot = preparedSnapshot({
      snapshotVersion: "snap_lower",
      stateRevision: 42,
    });
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-lower",
      lowerSnapshot as unknown as OfflineSnapshotV1,
      token,
      "2026-12-22T10:00:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-lower", token, "2026-12-22T10:00:00Z")
    ).toEqual({
      applied: true,
    });
    let view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(await rawGetAll(seeded.factory, "confirmedResults")).toHaveLength(1);

    const read2 = await seeded.store.readCollection(seeded.scope);
    const token2 = {
      generation: read2.generation!,
      revision: read2.revision,
      sequence: read2.sequence,
    };
    const caughtUp = preparedSnapshot({
      snapshotVersion: "snap_caught_up",
      stateRevision: 43,
    });
    caughtUp.entities.find(entity => entity.id === ENTITY_ID)!.name = "Cordless drill 18 V";
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-caught-up",
      caughtUp as unknown as OfflineSnapshotV1,
      token2,
      "2026-12-22T10:05:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-caught-up", token2, "2026-12-22T10:05:00Z")
    ).toEqual({
      applied: true,
    });
    view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(await rawGetAll(seeded.factory, "confirmedResults")).toHaveLength(0);
  });

  test("a new membership snapshot keeps the old queue but stops it for explicit review", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());

    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const newMembership = preparedSnapshot({
      snapshotVersion: "snap_new_membership",
      stateRevision: 50,
    });
    newMembership.write = {
      ...newMembership.write!,
      membershipId: "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2D",
    };
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-new-membership",
      newMembership as unknown as OfflineSnapshotV1,
      token,
      "2026-12-22T10:00:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-new-membership", token, "2026-12-22T10:00:00Z")
    ).toEqual({ applied: true });

    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view).toMatchObject({ visible: true, writePrepared: true });
    expect(view.operations).toHaveLength(1);
    expect(view.operations[0]).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "requires_review",
      lastError: { code: "membership_changed" },
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NAME,
        "tab-a",
        1000,
        1000
      )
    ).toEqual({ claimed: false, reason: "not_claimable" });
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(1);
  });

  test("a read-only snapshot pauses the queue and preserves local effects until a compatible snapshot returns", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());

    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const readOnly = preparedSnapshot({ snapshotVersion: "snap_read_only" });
    delete (readOnly as unknown as Record<string, unknown>).write;
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-read-only",
      readOnly as unknown as OfflineSnapshotV1,
      token,
      "2026-12-22T10:05:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-read-only", token, "2026-12-22T10:05:00Z")
    ).toEqual({ applied: true });
    const view = await seeded.store.readLocalView(seeded.scope, { generation: seeded.generation });
    expect(view).toMatchObject({ visible: true, writePrepared: false });
    expect(view.operations).toHaveLength(1);
    expect(view.operations[0]).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "paused",
      lastError: { code: "write_paused" },
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NAME,
        "tab-a",
        1000,
        2000
      )
    ).toEqual({ claimed: false, reason: "not_write_prepared" });
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(1);
    expect(await rawGetAll(seeded.factory, "overlays")).toHaveLength(1);
  });

  test("disabling a file type keeps files needed by queued operations", async () => {
    const manualId = "99999999-9999-4999-8999-999999999999";
    const prepared = preparedSnapshot();
    prepared.entities
      .find(entity => entity.id === ENTITY_ID)!
      .attachments.push({
        id: manualId,
        version: "ver_manual_attachment",
        kind: "original",
        type: "manual",
        primary: false,
        title: "manual.pdf",
        mimeType: "application/pdf",
        sizeBytes: 12,
        externalLink: false,
        url: null,
      });
    const seeded = await seedPreparedCopy({
      snapshot: prepared,
      files: [
        { fileId: ORIGINAL_ID, body: "original", kind: "original", mimeType: "image/jpeg" },
        { fileId: THUMBNAIL_ID, body: "thumb", kind: "thumbnail", mimeType: "image/jpeg" },
        { fileId: manualId, body: "manual-file", kind: "original", mimeType: "application/pdf" },
      ],
    });
    const update = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: COMMAND_UPDATE_NOTES,
        type: "attachment.update",
        intent: { entityId: ENTITY_ID, attachmentId: ORIGINAL_ID, set: { title: "renamed.jpg" } },
        localEffect: {
          kind: "attachment.update",
          entityId: ENTITY_ID,
          attachmentId: ORIGINAL_ID,
          set: { title: "renamed.jpg" },
        },
      })
    );
    expect(update.saved).toBe(true);

    expect(
      await seeded.store.updateFileSelection(seeded.scope, {
        originalTypes: [],
        originalIds: [],
      })
    ).toEqual({ applied: true, removedFileIds: [manualId] });
    expect(await seeded.store.readFile(seeded.scope, ORIGINAL_ID)).not.toBeNull();
    expect(await seeded.store.readFile(seeded.scope, THUMBNAIL_ID)).not.toBeNull();
    expect(await seeded.store.readFile(seeded.scope, manualId)).toBeNull();
  });

  test("a failed snapshot update leaves the queue and local effect untouched", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const nextSnapshot = preparedSnapshot({
      snapshotVersion: "snap_interrupted",
      stateRevision: 50,
    });
    expect(
      await seeded.store.stageSnapshot(
        seeded.scope,
        "interrupted",
        nextSnapshot as unknown as OfflineSnapshotV1,
        token,
        "2026-12-22T10:00:00Z"
      )
    ).toBe(true);
    // Another snapshot check increments the version sequence; the stale publish fails.
    await seeded.store.beginSnapshotCheck(seeded.scope);
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "interrupted", token, "2026-12-22T10:00:00Z")
    ).toEqual({ applied: false, reason: "stale_revision" });
    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.snapshotVersion).not.toBe("snap_interrupted");
    expect(view.operations).toHaveLength(1);
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(await rawGetAll(seeded.factory, "staging")).toHaveLength(0);
  });
});

describe("offline write hiding, deletion and owner isolation", () => {
  test("temporary hiding hides copy, queue and local effects while preserving them until a fresh success", async () => {
    const seeded = await seedPreparedCopy();
    await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const hidden = await seeded.store.applyTemporaryRefusal(
      seeded.scope,
      "personal_data_consent_required",
      token,
      "2026-12-22T10:00:00Z"
    );
    expect(hidden).toEqual({ applied: true });

    const hiddenView = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(hiddenView).toMatchObject({
      active: true,
      saved: true,
      visible: false,
      writePrepared: false,
      hiddenReason: "personal_data_consent_required",
      snapshot: null,
      confirmedSnapshot: null,
      operations: [],
      overlays: [],
    });
    expect(hiddenView.counts.totalOutstanding).toBe(0);
    expect(
      await seeded.store.listOperations(seeded.scope, {
        generation: seeded.generation,
      })
    ).toEqual([]);
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(1);
    expect(await rawGetAll(seeded.factory, "overlays")).toHaveLength(1);
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toHaveLength(1);
    expect(
      await rawGet<StoredOfflineOperation>(seeded.factory, "queue", [
        INSTANCE_ID,
        USER_A,
        COLLECTION_A,
        "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
      ])
    ).toMatchObject({
      status: "paused",
    });

    const saveHidden = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({ commandId: COMMAND_UPDATE_NOTES })
    );
    expect(saveHidden).toEqual({ saved: false, reason: "not_visible" });
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
        "tab-a",
        1000,
        1000
      )
    ).toMatchObject({
      claimed: false,
      reason: "not_visible",
    });

    // A fresh confirmed snapshot makes the same copy and local effect visible again.
    const readHidden = await seeded.store.readCollection(seeded.scope);
    const restoreToken = {
      generation: readHidden.generation!,
      revision: readHidden.revision,
      sequence: readHidden.sequence,
    };
    const restoredSnapshot = preparedSnapshot({
      snapshotVersion: "snap_restored",
    });
    await seeded.store.stageSnapshot(
      seeded.scope,
      "restore-stage",
      restoredSnapshot as unknown as OfflineSnapshotV1,
      restoreToken,
      "2026-12-22T11:00:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "restore-stage", restoreToken, "2026-12-22T11:00:00Z")
    ).toEqual({ applied: true });
    const restored = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(restored).toMatchObject({
      visible: true,
      writePrepared: true,
      hiddenReason: null,
      snapshotVersion: "snap_restored",
    });
    expect(restored.operations.map(operation => [operation.commandId, operation.status])).toEqual([
      ["0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", "pending"],
    ]);
    expect(
      restored.snapshot?.entities
        .find(entity => entity.id === ENTITY_ID)
        ?.attachments.some(attachment => attachment.id === OFFLINE_FILE_ID)
    ).toBe(true);
    expect(restored.counts).toMatchObject({ pending: 1, totalOutstanding: 1 });
    expect(
      await seeded.store.readOutgoingFile(seeded.scope, { generation: seeded.generation }, OFFLINE_FILE_ID)
    ).not.toBeNull();
  });

  test("final refusal and collection removal delete queue, overlays, confirmed results and outgoing files", async () => {
    const seeded = await seedPreparedCopy();
    await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    expect(await seeded.store.applyFinalRefusal(seeded.scope, token)).toEqual({
      applied: true,
    });

    for (const name of ["copies", "files", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"]) {
      expect(await rawGetAll(seeded.factory, name)).toHaveLength(0);
    }
    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view).toMatchObject({
      active: true,
      saved: false,
      visible: false,
      snapshot: null,
      operations: [],
      overlays: [],
    });
    expect(await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation())).toEqual({
      saved: false,
      reason: "not_saved",
    });

    const second = await seedPreparedCopy();
    await seedOutgoingFileOperation(second, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "bye",
    });
    await second.store.removeCollection(second.scope);
    for (const name of ["copies", "files", "queue", "overlays", "confirmedResults", "outgoingFiles", "leases"]) {
      expect(await rawGetAll(second.factory, name)).toHaveLength(0);
    }
  });

  test("another user, another collection or a stale tab cannot read or restore cleaned data", async () => {
    const seeded = await seedPreparedCopy();
    await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const otherCollection = await seedPreparedCopy({
      factory: seeded.factory,
      collectionId: COLLECTION_B,
    });
    expect(await otherCollection.store.activatePrincipal(INSTANCE_ID, USER_A)).toBe(seeded.generation);
    await otherCollection.store.saveOperation(
      otherCollection.scope,
      { generation: seeded.generation },
      newOperation({
        scope: otherCollection.scope,
        commandId: COMMAND_UPDATE_NOTES,
      })
    );

    // Clearing collection A must not touch collection B or another principal's scope.
    await seeded.store.removeCollection(seeded.scope);
    const collectionBView = await otherCollection.store.readLocalView(otherCollection.scope, {
      generation: seeded.generation,
    });
    expect(collectionBView.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe(
      "Cordless drill 18 V"
    );
    expect(collectionBView.operations).toHaveLength(1);

    // The old tab with a stale generation cannot read or write after logout/relogin.
    await otherCollection.store.clearPrincipal(INSTANCE_ID, USER_A);
    const staleView = await otherCollection.store.readLocalView(otherCollection.scope, {
      generation: seeded.generation,
    });
    expect(staleView).toMatchObject({
      active: false,
      snapshot: null,
      operations: [],
    });
    expect(
      await otherCollection.store.saveOperation(
        otherCollection.scope,
        { generation: seeded.generation },
        newOperation({
          scope: otherCollection.scope,
          commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e95",
        })
      )
    ).toEqual({ saved: false, reason: "principal_changed" });

    const newGeneration = await otherCollection.store.activatePrincipal(INSTANCE_ID, USER_A);
    expect(newGeneration).toBeGreaterThan(seeded.generation);
    expect(
      await otherCollection.store.readLocalView(otherCollection.scope, {
        generation: seeded.generation,
      })
    ).toMatchObject({ active: false });
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(0);
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toHaveLength(0);

    // A different user opening the storage purges the previous principal's queue and files.
    const third = await seedPreparedCopy();
    await seedOutgoingFileOperation(third, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const userB = await openStore(third.factory);
    const generationB = await userB.activatePrincipal(INSTANCE_ID, USER_B);
    expect(generationB).toBe(2);
    expect(await rawGetAll(third.factory, "queue")).toHaveLength(0);
    expect(await rawGetAll(third.factory, "overlays")).toHaveLength(0);
    expect(await rawGetAll(third.factory, "outgoingFiles")).toHaveLength(0);
    expect(
      await userB.readLocalView(scope(COLLECTION_A, USER_B), {
        generation: generationB,
      })
    ).toMatchObject({
      active: true,
      saved: false,
      snapshot: null,
      operations: [],
    });
    expect(await userB.readLocalView(third.scope, { generation: third.generation })).toMatchObject({
      active: false,
      snapshot: null,
      operations: [],
    });
  });
});

describe("offline write work claims and problem operations", () => {
  test("two tabs race for one operation; an expired tab lease is taken over with the same command ID", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    const before = await rawGet<StoredOfflineOperation>(seeded.factory, "queue", [
      INSTANCE_ID,
      USER_A,
      COLLECTION_A,
      COMMAND_UPDATE_NAME,
    ]);
    const tabA = await openStore(seeded.factory);
    expect(await tabA.activatePrincipal(INSTANCE_ID, USER_A)).toBe(seeded.generation);
    const tabB = await openStore(seeded.factory);
    expect(await tabB.activatePrincipal(INSTANCE_ID, USER_A)).toBe(seeded.generation);

    const claimA = await tabA.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-a",
      1000,
      1000
    );
    expect(claimA.claimed).toBe(true);
    expect(claimA.lease).toMatchObject({
      ownerId: "tab-a",
      fence: 1,
      expiresAt: 2000,
    });

    const busy = await tabB.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-b",
      1000,
      1500
    );
    expect(busy).toEqual({ claimed: false, reason: "lease_held" });

    // Tab A closes between send and confirmation; the queue keeps the same operation and lease metadata.
    tabA.close();
    const closedA = await rawGet<StoredOfflineOperation>(seeded.factory, "queue", [
      INSTANCE_ID,
      USER_A,
      COLLECTION_A,
      COMMAND_UPDATE_NAME,
    ]);
    expect(closedA).toMatchObject({
      status: "pending",
      commandId: COMMAND_UPDATE_NAME,
      inflight: { ownerId: "tab-a", fence: 1 },
    });

    const claimB = await tabB.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-b",
      1000,
      2000
    );
    expect(claimB.claimed).toBe(true);
    expect(claimB.lease).toMatchObject({ ownerId: "tab-b", fence: 2 });
    expect(claimB.operation).toMatchObject({
      commandId: before?.commandId,
      intent: before?.intent,
      membershipId: before?.membershipId,
      instanceEpoch: before?.instanceEpoch,
      outgoingFileIds: before?.outgoingFileIds,
      operationVersion: OFFLINE_OPERATION_VERSION,
    });
    expect(claimB.operation?.resolvedWire).toMatchObject({
      commandId: before?.commandId,
      type: before?.type,
      payload: before?.intent,
    });

    // A stale tab holding the old lease cannot overwrite the newer owner's result.
    const staleTab = await openStore(seeded.factory);
    expect(await staleTab.activatePrincipal(INSTANCE_ID, USER_A)).toBe(seeded.generation);
    const stale = await staleTab.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      resultFor("entityUpdateNameApplied", { commandId: COMMAND_UPDATE_NAME }),
      claimA.lease!
    );
    expect(stale).toEqual({ recorded: false, reason: "lease_lost" });
    const stillPending = await rawGet<StoredOfflineOperation>(seeded.factory, "queue", [
      INSTANCE_ID,
      USER_A,
      COLLECTION_A,
      COMMAND_UPDATE_NAME,
    ]);
    expect(stillPending?.status).toBe("pending");
    expect(stillPending?.result).toBeNull();
    expect(await rawGetAll(seeded.factory, "confirmedResults")).toHaveLength(0);

    const accepted = await tabB.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      resultFor("entityUpdateNameApplied", { commandId: COMMAND_UPDATE_NAME }),
      claimB.lease!
    );
    expect(accepted).toMatchObject({ recorded: true, accepted: true });
    const view = await tabB.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(view.operations[0]).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "accepted",
      inflight: null,
    });
    expect(await rawGetAll(seeded.factory, "leases")).toEqual([
      expect.objectContaining({
        key: COMMAND_UPDATE_NAME,
        ownerId: "tab-b",
        fence: 2,
        expiresAt: 0,
      }),
    ]);
  });

  test("conflicts and unknown outcomes keep the operation, local effect and outgoing file until user decision", async () => {
    const seeded = await seedPreparedCopy();
    const conflictCommand = COMMAND_UPDATE_NAME;
    await seedOutgoingFileOperation(seeded, conflictCommand, {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      conflictCommand,
      "tab-a",
      1000,
      1000
    );
    const conflict = await seeded.store.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      conflictCommand,
      resultFor("entityUpdateNameConflict", { commandId: conflictCommand }),
      claim.lease!
    );
    expect(conflict).toMatchObject({ recorded: true, accepted: false });

    let view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.operations[0]).toMatchObject({
      commandId: conflictCommand,
      status: "conflict",
      result: { code: "precondition_conflict" },
    });
    expect(view.overlays).toHaveLength(1);
    expect(view.counts).toMatchObject({ conflict: 1, totalOutstanding: 1 });
    expect(
      view.snapshot?.entities
        .find(entity => entity.id === ENTITY_ID)
        ?.attachments.some(attachment => attachment.id === OFFLINE_FILE_ID)
    ).toBe(true);
    expect(
      await seeded.store.readOutgoingFile(seeded.scope, { generation: seeded.generation }, OFFLINE_FILE_ID)
    ).not.toBeNull();
    expect(await rawGetAll(seeded.factory, "confirmedResults")).toHaveLength(0);

    // Another operation with an unknown outcome enters requires_review and stays too.
    const reviewCommand = COMMAND_UPDATE_NOTES;
    await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: reviewCommand,
        intent: {
          entityId: ENTITY_ID,
          scalars: { set: { notes: "local note" } },
        },
        localEffect: {
          kind: "entity.update",
          entityId: ENTITY_ID,
          set: { notes: "local note" },
        },
      })
    );
    const reviewClaim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      reviewCommand,
      "tab-a",
      1000,
      2000
    );
    const unknown = await seeded.store.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      reviewCommand,
      resultFor("outcomeUnknownReplayWindowClosed", {
        commandId: reviewCommand,
      }),
      reviewClaim.lease!
    );
    expect(unknown).toMatchObject({ recorded: true, accepted: false });
    view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.operations.map(operation => [operation.commandId, operation.status])).toEqual([
      [conflictCommand, "conflict"],
      [reviewCommand, "requires_review"],
    ]);
    expect(view.counts).toMatchObject({
      conflict: 1,
      requiresReview: 1,
      totalOutstanding: 2,
    });
    expect(view.overlays).toHaveLength(2);
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.notes).toBe("local note");
    expect(
      await seeded.store.readOutgoingFile(seeded.scope, { generation: seeded.generation }, OFFLINE_FILE_ID)
    ).not.toBeNull();

    // Explicit user decision removes the problem operation and local file.
    expect(
      await seeded.store.discardOperation(seeded.scope, { generation: seeded.generation }, conflictCommand)
    ).toEqual({ discarded: true });
    expect(
      await seeded.store.readOutgoingFile(seeded.scope, { generation: seeded.generation }, OFFLINE_FILE_ID)
    ).toBeNull();
    expect(await seeded.store.discardOperation(seeded.scope, { generation: seeded.generation }, reviewCommand)).toEqual(
      { discarded: true }
    );
    view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.operations).toHaveLength(0);
    expect(view.overlays).toHaveLength(0);
    expect(view.counts.totalOutstanding).toBe(0);
    expect(view.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill");
  });

  test("accepted result clears its outgoing file and accepted operations cannot be discarded", async () => {
    const seeded = await seedPreparedCopy();
    const commandId = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90";
    await seedOutgoingFileOperation(seeded, commandId, {
      fileId: OFFLINE_FILE_ID,
      body: "hello",
    });
    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      commandId,
      "tab-a",
      1000,
      1000
    );
    expect(claim.claimed).toBe(true);
    const result = resultFor("attachmentCreateFileApplied", { commandId });
    const recorded = await seeded.store.recordOutcome(
      seeded.scope,
      { generation: seeded.generation },
      commandId,
      result,
      claim.lease!
    );
    expect(recorded).toMatchObject({ recorded: true, accepted: true });
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toHaveLength(0);
    expect(await seeded.store.discardOperation(seeded.scope, { generation: seeded.generation }, commandId)).toEqual({
      discarded: false,
      reason: "already_accepted",
    });
    const view = await seeded.store.readLocalView(seeded.scope, {
      generation: seeded.generation,
    });
    expect(view.operations[0]).toMatchObject({ commandId, status: "accepted" });
    expect(view.counts).toMatchObject({ accepted: 1, totalOutstanding: 0 });
    expect(
      view.snapshot?.entities
        .find(entity => entity.id === ENTITY_ID)
        ?.attachments.some(attachment => attachment.id === OFFLINE_FILE_ID)
    ).toBe(true);
  });
});

describe("shared offline write contract fixtures", () => {
  test("the shared write-prepared snapshot fixture enables writes and all result fixtures parse", () => {
    const snapshot = writePreparedSnapshotFixture();
    expect(hasCompleteWritePreparedSnapshot(snapshot as unknown as OfflineSnapshotV1)).toBe(true);
    expect(readWriteBasis(snapshot)).toEqual(snapshot.write);

    for (const [name, result] of Object.entries(examples.results)) {
      expect(validateCommandResult(result), name).toBe(true);
    }
    for (const [name, command] of Object.entries(examples.commands)) {
      const envelope = (command.command && typeof command.command === "object" ? command.command : command) as Record<
        string,
        unknown
      >;
      expect(envelope.contractVersion, name).toBe(1);
      expect(envelope.collectionId, name).toBe(COLLECTION_A);
    }
    expect(examples.snapshot.templates?.[0]?.version).toBeTruthy();
    expect(examples.snapshot.maintenanceEntries?.[0]?.version).toBeTruthy();
  });

  test("incomplete results and write-prepared variants missing required fields never enable writes", () => {
    const snapshot = writePreparedSnapshotFixture();
    expect(hasCompleteWritePreparedSnapshot(snapshot as unknown as OfflineSnapshotV1)).toBe(true);

    const withoutWrite = structuredClone(snapshot);
    delete withoutWrite.write;
    expect(hasCompleteWritePreparedSnapshot(withoutWrite as unknown as OfflineSnapshotV1)).toBe(false);

    const missingVersion = structuredClone(snapshot);
    delete missingVersion.entities[0]!.version;
    expect(hasCompleteWritePreparedSnapshot(missingVersion as unknown as OfflineSnapshotV1)).toBe(false);

    const unsupportedWrite = structuredClone(snapshot) as unknown as {
      write?: { contractVersion: number };
    };
    unsupportedWrite.write!.contractVersion = 2;
    expect(readWriteBasis(unsupportedWrite)).toBeNull();
    expect(hasCompleteWritePreparedSnapshot(unsupportedWrite as unknown as OfflineSnapshotV1)).toBe(false);

    const operation = newOperation();
    const incomplete = resultFor("entityUpdateNameApplied", {
      commandId: operation.commandId,
      records: { entities: [] },
    });
    expect(resultCoversOperation(operation as OfflineQueuedOperation, incomplete)).toBe(false);
    const complete = resultFor("entityUpdateNameApplied", {
      commandId: operation.commandId,
    });
    expect(resultCoversOperation(operation as OfflineQueuedOperation, complete)).toBe(true);
  });
});

describe("offline write dependency, pause and follow-up safety", () => {
  test("rejects a new operation that would overwrite another operation's pending outgoing file", async () => {
    const seeded = await seedPreparedCopy();
    const first = await seedOutgoingFileOperation(seeded, "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90", {
      fileId: OFFLINE_FILE_ID,
      body: "first",
    });
    expect(first.saved).toBe(true);
    const second = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e94",
        type: "attachment.createFile",
        intent: { attachmentId: OFFLINE_FILE_ID, entityId: ENTITY_ID },
        localEffect: {
          kind: "attachment.createFile",
          entityId: ENTITY_ID,
          attachmentId: OFFLINE_FILE_ID,
          attachmentType: "attachment",
          title: "offline-note.txt",
          mimeType: "text/plain",
          sizeBytes: 6,
        },
        outgoingFileIds: [OFFLINE_FILE_ID],
      }),
      [
        {
          fileId: OFFLINE_FILE_ID,
          blob: new Blob(["second"], { type: "text/plain" }),
          mimeType: "text/plain",
          sizeBytes: 6,
        },
      ]
    );
    expect(second).toEqual({ saved: false, reason: "file_exists" });
    expect(await rawGetAll(seeded.factory, "queue")).toHaveLength(1);
    expect(await rawGetAll(seeded.factory, "outgoingFiles")).toHaveLength(1);
    expect(
      await (
        await seeded.store.readOutgoingFile(seeded.scope, { generation: seeded.generation }, OFFLINE_FILE_ID)
      )?.blob.text()
    ).toBe("first");
  });

  test("resolves $bind placeholders from an accepted dependency and freezes the wire before first send", async () => {
    const resolution = examples.dependencyResolution;
    const dependencyResult = offlineWriteResultFixture(resolution.dependencyResult);
    const seeded = await seedPreparedCopy();
    const dependencyEntity = structuredClone(dependencyResult.records!.entities![0]!);
    const dependencySave = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      newOperation({
        commandId: resolution.dependencyCommandId,
        type: "entity.create",
        intent: { entityId: dependencyEntity.id },
        localEffect: { kind: "entity.create", entity: dependencyEntity },
      })
    );
    expect(dependencySave.saved).toBe(true);
    const dependencyClaim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      resolution.dependencyCommandId,
      "tab-a",
      1000,
      1000
    );
    expect(dependencyClaim.claimed).toBe(true);
    expect(
      await seeded.store.recordOutcome(
        seeded.scope,
        { generation: seeded.generation },
        resolution.dependencyCommandId,
        dependencyResult,
        dependencyClaim.lease!
      )
    ).toMatchObject({ recorded: true, accepted: true });

    const local = resolution.localOperation;
    const dependentSave = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      {
        operationVersion: OFFLINE_OPERATION_VERSION,
        commandId: local.commandId,
        batchId: local.batchId,
        scope: local.scope,
        membershipId: local.membershipId,
        instanceEpoch: local.instanceEpoch,
        type: local.type,
        intent: local.intent,
        dependsOn: local.dependsOn,
        resolvedWire: null,
        localEffect: local.localEffect,
        outgoingFileIds: local.outgoingFileIds,
      }
    );
    expect(dependentSave.saved).toBe(true);
    const frozen = await seeded.store.freezeOperationWire(
      seeded.scope,
      { generation: seeded.generation },
      local.commandId
    );
    expect(frozen.frozen).toBe(true);
    expect(frozen.operation?.resolvedWire).toEqual(resolution.resolvedWire);
    expect(
      await seeded.store.freezeOperationWire(seeded.scope, { generation: seeded.generation }, local.commandId)
    ).toMatchObject({ frozen: true, alreadyFrozen: true });

    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      local.commandId,
      "tab-a",
      1000,
      1000
    );
    expect(claim.claimed).toBe(true);
    expect(claim.operation?.resolvedWire).toEqual(resolution.resolvedWire);

    const autoCommandId = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e96";
    expect(
      (
        await seeded.store.saveOperation(
          seeded.scope,
          { generation: seeded.generation },
          {
            operationVersion: OFFLINE_OPERATION_VERSION,
            commandId: autoCommandId,
            batchId: local.batchId,
            scope: local.scope,
            membershipId: local.membershipId,
            instanceEpoch: local.instanceEpoch,
            type: local.type,
            intent: local.intent,
            dependsOn: local.dependsOn,
            resolvedWire: null,
            localEffect: local.localEffect,
            outgoingFileIds: local.outgoingFileIds,
          }
        )
      ).saved
    ).toBe(true);
    const autoClaim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      autoCommandId,
      "tab-a",
      1000,
      1000
    );
    expect(autoClaim.claimed).toBe(true);
    expect(autoClaim.operation?.resolvedWire).toEqual({
      ...resolution.resolvedWire,
      commandId: autoCommandId,
    });

    const unresolvedCommandId = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e95";
    const unresolvedSave = await seeded.store.saveOperation(
      seeded.scope,
      { generation: seeded.generation },
      {
        operationVersion: OFFLINE_OPERATION_VERSION,
        commandId: unresolvedCommandId,
        batchId: null,
        scope: seeded.scope,
        membershipId: local.membershipId,
        instanceEpoch: local.instanceEpoch,
        type: "entity.delete",
        intent: {
          entityId: local.intent.entityId,
          expectedVersion: {
            $bind: {
              commandId: resolution.dependencyCommandId,
              records: "entities",
              recordId: local.intent.entityId,
              field: "missingVersion",
            },
          },
        },
        dependsOn: [resolution.dependencyCommandId],
        resolvedWire: null,
        localEffect: local.localEffect,
        outgoingFileIds: [],
      }
    );
    expect(unresolvedSave.saved).toBe(true);
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        unresolvedCommandId,
        "tab-a",
        1000,
        1000
      )
    ).toMatchObject({
      claimed: false,
      reason: "dependency_unresolved",
      operation: {
        commandId: unresolvedCommandId,
        status: "conflict",
        lastError: { code: "dependency_unresolved" },
      },
    });
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        unresolvedCommandId,
        "tab-a",
        1000,
        1000
      )
    ).toEqual({ claimed: false, reason: "not_claimable" });
  });

  test("a retryable failure pauses the operation and keeps the persistent fence monotonic", async () => {
    const seeded = await seedPreparedCopy();
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    const claim = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-a",
      1000,
      1000
    );
    expect(claim.claimed).toBe(true);
    expect(claim.operation?.resolvedWire).not.toBeNull();
    const paused = await seeded.store.pauseOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      claim.lease!,
      { code: "server_unavailable", status: 503, retryAfter: "2" }
    );
    expect(paused).toMatchObject({
      paused: true,
      operation: {
        commandId: COMMAND_UPDATE_NAME,
        status: "paused",
        inflight: null,
        lastError: { code: "server_unavailable", status: 503, retryAfter: "2" },
      },
    });
    expect(await rawGetAll<StoredOfflineLease>(seeded.factory, "leases")).toEqual([
      expect.objectContaining({ key: COMMAND_UPDATE_NAME, ownerId: "tab-a", fence: 1, expiresAt: 0 }),
    ]);
    const retry = await seeded.store.claimOperation(
      seeded.scope,
      { generation: seeded.generation },
      COMMAND_UPDATE_NAME,
      "tab-b",
      1000,
      1100
    );
    expect(retry.claimed).toBe(true);
    expect(retry.lease).toMatchObject({ ownerId: "tab-b", fence: 2 });
    expect(retry.operation).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "pending",
      lastError: null,
      inflight: { ownerId: "tab-b", fence: 2 },
    });
  });

  test("incompatible or incomplete write metadata is rejected without replacing the visible copy or queue", async () => {
    const seeded = await seedPreparedCopy({
      files: [{ fileId: ORIGINAL_ID, body: "photo", kind: "original", mimeType: "image/jpeg" }],
    });
    await seeded.store.saveOperation(seeded.scope, { generation: seeded.generation }, newOperation());
    const read = await seeded.store.readCollection(seeded.scope);
    const token = {
      generation: read.generation!,
      revision: read.revision,
      sequence: read.sequence,
    };
    const unsupported = preparedSnapshot({ snapshotVersion: "snap_unsupported" });
    (unsupported.write as unknown as { contractVersion: number }).contractVersion = 2;
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-unsupported",
      unsupported as unknown as OfflineSnapshotV1,
      token,
      "2026-12-22T10:00:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-unsupported", token, "2026-12-22T10:00:00Z")
    ).toEqual({ applied: false, reason: "incompatible_snapshot" });

    const readAfter = await seeded.store.readCollection(seeded.scope);
    const tokenAfter = {
      generation: readAfter.generation!,
      revision: readAfter.revision,
      sequence: readAfter.sequence,
    };
    const incomplete = preparedSnapshot({ snapshotVersion: "snap_incomplete" });
    delete incomplete.entities[0]!.version;
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-incomplete",
      incomplete as unknown as OfflineSnapshotV1,
      tokenAfter,
      "2026-12-22T10:01:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-incomplete", tokenAfter, "2026-12-22T10:01:00Z")
    ).toEqual({ applied: false, reason: "incompatible_snapshot" });

    const view = await seeded.store.readLocalView(seeded.scope, { generation: seeded.generation });
    expect(view).toMatchObject({
      visible: true,
      writePrepared: false,
      compatibility: "incompatible_write",
      snapshotVersion: examples.snapshot.snapshotVersion,
    });
    expect(view.operations).toHaveLength(1);
    expect(view.operations[0]).toMatchObject({
      commandId: COMMAND_UPDATE_NAME,
      status: "paused",
      lastError: { code: "incompatible_server" },
    });
    expect(
      await seeded.store.saveOperation(
        seeded.scope,
        { generation: seeded.generation },
        newOperation({ commandId: COMMAND_UPDATE_NOTES })
      )
    ).toEqual({
      saved: false,
      reason: "incompatible_server",
    });
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NAME,
        "tab-a",
        1000,
        1000
      )
    ).toEqual({ claimed: false, reason: "incompatible_server" });
    expect(await seeded.store.readFile(seeded.scope, ORIGINAL_ID)).not.toBeNull();
    expect(await rawGetAll(seeded.factory, "staging")).toHaveLength(0);

    const compatible = preparedSnapshot({ snapshotVersion: "snap_compatible" });
    await seeded.store.stageSnapshot(
      seeded.scope,
      "stage-compatible",
      compatible as unknown as OfflineSnapshotV1,
      tokenAfter,
      "2026-12-22T10:02:00Z"
    );
    expect(
      await seeded.store.publishStagedSnapshot(seeded.scope, "stage-compatible", tokenAfter, "2026-12-22T10:02:00Z")
    ).toEqual({ applied: true });
    const resumed = await seeded.store.readLocalView(seeded.scope, { generation: seeded.generation });
    expect(resumed).toMatchObject({
      visible: true,
      writePrepared: true,
      compatibility: null,
      snapshotVersion: "snap_compatible",
    });
    expect(resumed.operations).toHaveLength(1);
    expect(resumed.operations[0]?.status).toBe("pending");
    expect(
      await seeded.store.claimOperation(
        seeded.scope,
        { generation: seeded.generation },
        COMMAND_UPDATE_NAME,
        "tab-a",
        1000,
        1000
      )
    ).toMatchObject({ claimed: true });
  });

  test("local duplication fallback copies only confirmed metadata into fresh placeholder IDs", () => {
    const snapshot = preparedSnapshot();
    const localPendingId = "abababab-abab-4bab-8bab-abababababab";
    const newEntityId = "cdcdcdcd-cdcd-4dcd-8dcd-cdcdcdcdcdcd";
    const overlays: StoredOfflineOverlay[] = [
      {
        instanceId: INSTANCE_ID,
        principalId: USER_A,
        collectionId: COLLECTION_A,
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
        operationVersion: OFFLINE_OPERATION_VERSION,
        scope: scope(),
        sequence: 1,
        membershipId: FIXTURE_WRITE.membershipId,
        instanceEpoch: FIXTURE_WRITE.instanceEpoch,
        effect: {
          kind: "attachment.createFile",
          entityId: ENTITY_ID,
          attachmentId: localPendingId,
          attachmentType: "attachment",
          title: "local.txt",
          mimeType: "text/plain",
          sizeBytes: 5,
        },
      },
      {
        instanceId: INSTANCE_ID,
        principalId: USER_A,
        collectionId: COLLECTION_A,
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e93",
        operationVersion: OFFLINE_OPERATION_VERSION,
        scope: scope(),
        sequence: 2,
        membershipId: FIXTURE_WRITE.membershipId,
        instanceEpoch: FIXTURE_WRITE.instanceEpoch,
        effect: {
          kind: "maintenance.create",
          maintenanceEntry: {
            id: "efefefef-efef-4efe-8efe-efefefefefef",
            entityId: ENTITY_ID,
            completedDate: null,
            scheduledDate: "2027-03-01",
            name: "Local pending check",
            description: "",
            cost: "0",
          },
        },
      },
      {
        instanceId: INSTANCE_ID,
        principalId: USER_A,
        collectionId: COLLECTION_A,
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e92",
        operationVersion: OFFLINE_OPERATION_VERSION,
        scope: scope(),
        sequence: 3,
        membershipId: FIXTURE_WRITE.membershipId,
        instanceEpoch: FIXTURE_WRITE.instanceEpoch,
        effect: {
          kind: "entity.update",
          entityId: ENTITY_ID,
          fields: {
            set: [
              {
                id: examples.ids.fieldVoltage!,
                type: "text",
                name: "Voltage",
                textValue: "99 V",
                numberValue: 0,
                booleanValue: false,
                timeValue: null,
              },
            ],
          },
        },
      },
      {
        instanceId: INSTANCE_ID,
        principalId: USER_A,
        collectionId: COLLECTION_A,
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e91",
        operationVersion: OFFLINE_OPERATION_VERSION,
        scope: scope(),
        sequence: 4,
        membershipId: FIXTURE_WRITE.membershipId,
        instanceEpoch: FIXTURE_WRITE.instanceEpoch,
        effect: {
          kind: "entity.duplicate",
          sourceId: ENTITY_ID,
          newEntityId,
          copyPrefix: "Copy of ",
          copyAttachments: true,
          copyMaintenance: true,
        },
      },
    ];
    const view = buildLocalSnapshot(snapshot as unknown as OfflineSnapshotV1, [], overlays);
    const source = view.entities.find(entity => entity.id === ENTITY_ID)!;
    const duplicate = view.entities.find(entity => entity.id === newEntityId)!;
    expect(source.fields[0]?.textValue).toBe("99 V");
    expect(duplicate.name).toBe("Copy of Cordless drill");
    expect(duplicate.assetId).toBe("");
    expect(duplicate.version).toBeUndefined();
    expect(duplicate.attachments).toHaveLength(2);
    expect(duplicate.attachments.some(attachment => attachment.id === localPendingId)).toBe(false);
    expect(
      duplicate.attachments.some(attachment => source.attachments.some(original => original.id === attachment.id))
    ).toBe(false);
    expect(duplicate.attachments.every(attachment => attachment.version === undefined)).toBe(true);
    const original = duplicate.attachments.find(attachment => attachment.kind === "original")!;
    const thumbnail = duplicate.attachments.find(attachment => attachment.kind === "thumbnail")!;
    expect(original.thumbnailId).toBe(thumbnail.id);
    expect(thumbnail.parentAttachmentId).toBe(original.id);
    expect(duplicate.fields[0]!.id).not.toBe(source.fields[0]!.id);
    expect(duplicate.fields[0]?.textValue).toBe("18 V");

    const localMaintenance = (view.maintenanceEntries ?? []).filter(entry => entry.entityId === ENTITY_ID);
    expect(localMaintenance.some(entry => entry.name === "Local pending check")).toBe(true);
    const copiedMaintenance = (view.maintenanceEntries ?? []).filter(entry => entry.entityId === newEntityId);
    expect(copiedMaintenance).toHaveLength(1);
    expect(copiedMaintenance[0]?.name).toBe("Check battery");
    expect(copiedMaintenance[0]?.version).toBeUndefined();
    expect(copiedMaintenance[0]!.id).not.toBe(examples.ids.maintenanceEntry);
    expect(copiedMaintenance.some(entry => entry.name === "Local pending check")).toBe(false);

    const secondView = buildLocalSnapshot(snapshot as unknown as OfflineSnapshotV1, [], overlays);
    expect(secondView.entities.find(entity => entity.id === newEntityId)?.attachments.map(entry => entry.id)).toEqual(
      duplicate.attachments.map(entry => entry.id)
    );
  });
});
