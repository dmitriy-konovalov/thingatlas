import { IDBFactory, IDBObjectStore } from "fake-indexeddb";
import { afterEach, describe, expect, test, vi } from "vitest";
import {
  COLLECTION_A,
  COLLECTION_B,
  INSTANCE_ID,
  ORIGINAL_ID,
  THUMBNAIL_ID,
  USER_A,
  USER_B,
  deferred,
  errorResponse,
  jsonResponse,
  makeSnapshot,
  makeSnapshotWithSecrets,
  truncatedResponse,
  waitForCalls,
} from "../../test/support/offline-fixtures";
import {
  createOfflineSyncClient,
  type OfflineDocumentTarget,
  type OfflineEventTarget,
  type OfflineSyncClientOptions,
  type OfflineSyncClient,
} from "./client";
import { TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import { OFFLINE_DATABASE_NAME, OfflineStore, type StoredOfflineCopy } from "./store";
import { OFFLINE_SCHEMA_VERSION, isWritePreparedSnapshot, type OfflineSnapshotV1 } from "./types";

const clients: OfflineSyncClient[] = [];
const stores: OfflineStore[] = [];

afterEach(() => {
  for (const client of clients.splice(0)) {
    client.close();
  }
  for (const store of stores.splice(0)) {
    store.close();
  }
});

function makeClient(
  factory: IDBFactory,
  source: TestOfflineSnapshotSource,
  overrides: Partial<OfflineSyncClientOptions> = {}
): OfflineSyncClient {
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source,
    indexedDB: factory,
    now: () => new Date("2026-12-21T12:00:00Z"),
    ...overrides,
  });
  clients.push(client);
  return client;
}

async function openProvidedStore(factory: IDBFactory): Promise<OfflineStore> {
  const store = await OfflineStore.open({ indexedDB: factory });
  stores.push(store);
  return store;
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

function request<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function rawGetAll<T>(factory: IDBFactory, storeName: string): Promise<T[]> {
  return withRawDb(factory, async db => {
    const tx = db.transaction(storeName, "readonly");
    return request<T[]>(tx.objectStore(storeName).getAll());
  });
}

async function rawGet<T>(factory: IDBFactory, storeName: string, key: IDBValidKey): Promise<T | undefined> {
  return withRawDb(factory, async db => {
    const tx = db.transaction(storeName, "readonly");
    return request<T | undefined>(tx.objectStore(storeName).get(key));
  });
}

async function rawPut(factory: IDBFactory, storeName: string, value: unknown): Promise<void> {
  await withRawDb(factory, async db => {
    const tx = db.transaction(storeName, "readwrite");
    const done = new Promise<void>((resolve, reject) => {
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
    tx.objectStore(storeName).put(value);
    await done;
  });
}

function scope(collectionId: string, overrides: { instanceId?: string; principalId?: string } = {}) {
  return {
    instanceId: overrides.instanceId ?? INSTANCE_ID,
    principalId: overrides.principalId ?? USER_A,
    collectionId,
  };
}

function addSecondEntity(snapshot: OfflineSnapshotV1) {
  const first = snapshot.entities[0]!;
  const secondOriginal = "66666666-6666-4666-8666-666666666667";
  const secondThumbnail = "77777777-7777-4777-8777-777777777778";
  snapshot.entities.push({
    ...structuredClone(first),
    id: "55555555-5555-4555-8555-555555555556",
    name: "Sander",
    attachments: [
      {
        ...first.attachments[0]!,
        id: secondOriginal,
        title: "sander.jpg",
        thumbnailId: secondThumbnail,
      },
      {
        ...first.attachments[1]!,
        id: secondThumbnail,
        parentAttachmentId: secondOriginal,
      },
    ],
  });
  return { secondOriginal, secondThumbnail };
}

describe("offline snapshot storage and sync", () => {
  test("saves and atomically replaces the active snapshot only after a complete update", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    let now = "2026-12-21T12:00:00Z";
    const client = makeClient(factory, source, { now: () => new Date(now) });
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1", { name: "Home" })));
    const saved = await client.saveCollection(COLLECTION_A);
    expect(saved).toMatchObject({ kind: "confirmed", applied: true });

    let state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      saved: true,
      readAvailable: true,
      dataReady: true,
      visibility: "visible",
      accessStatus: "confirmed",
      snapshotVersion: "snap_v1",
      hiddenReason: null,
    });
    expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v1");

    const storedCopy = await rawGet<StoredOfflineCopy>(factory, "copies", [INSTANCE_ID, USER_A, COLLECTION_A]);
    expect(storedCopy?.schemaVersion).toBe(OFFLINE_SCHEMA_VERSION);
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);

    now = "2026-12-21T13:00:00Z";
    source.enqueue(
      jsonResponse(makeSnapshot(COLLECTION_A, "snap_v2", { name: "Updated", entityName: "Impact driver" }))
    );
    const refreshed = await client.refreshCollection(COLLECTION_A);
    expect(refreshed).toMatchObject({ kind: "confirmed", applied: true });

    const snapshot = await client.getVisibleSnapshot(COLLECTION_A);
    expect(snapshot?.snapshotVersion).toBe("snap_v2");
    expect(snapshot?.collection.name).toBe("Updated");
    expect(snapshot?.entities[0]?.name).toBe("Impact driver");
    state = await client.getState(COLLECTION_A);
    expect(state.snapshotVersion).toBe("snap_v2");
    expect(state.confirmedAt).toBe("2026-12-21T13:00:00.000Z");
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);
    expect(await rawGetAll(factory, "copies")).toHaveLength(1);
  });

  test("reads an older saved snapshot without legacyLabelOrigins or labelSettings using defaults", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(
      jsonResponse(makeSnapshot(COLLECTION_A, "snap_old", { legacyLabelOrigins: ["https://old.example"] }))
    );
    await client.saveCollection(COLLECTION_A);

    const stored = await rawGet<StoredOfflineCopy>(factory, "copies", [INSTANCE_ID, USER_A, COLLECTION_A]);
    expect(stored).toBeTruthy();
    const older = structuredClone(stored!) as unknown as { snapshot: { collection: Record<string, unknown> } };
    delete older.snapshot.collection.legacyLabelOrigins;
    delete older.snapshot.collection.labelSettings;
    await rawPut(factory, "copies", older);

    const snapshot = await client.getVisibleSnapshot(COLLECTION_A);
    expect(snapshot?.collection.legacyLabelOrigins).toEqual([]);
    expect(snapshot?.collection.labelSettings).toEqual({
      showDescription: false,
      showTags: false,
      showLocation: true,
    });
    expect(snapshot?.write).toBeUndefined();
    expect(isWritePreparedSnapshot(snapshot)).toBe(false);
    const state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({ readAvailable: true, dataReady: true });
  });

  test("normalizes the retired offline history source in an older saved snapshot", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    const snapshot = makeSnapshot(COLLECTION_A, "snap_legacy_history");
    snapshot.history = [
      {
        entityId: snapshot.entities[0]!.id,
        id: "event-legacy",
        revisionId: "revision-legacy",
        occurredAt: "2026-12-20T10:00:00Z",
        kind: "updated",
        source: "app",
        actor: { id: "user-1", name: "Alice", kind: "user" },
        payload: { changes: [{ key: "name", old: "Old", new: "New" }] },
      },
    ];
    snapshot.historyWindow = { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated: false };
    source.enqueue(jsonResponse(snapshot));
    await client.saveCollection(COLLECTION_A);

    const stored = await rawGet<StoredOfflineCopy>(factory, "copies", [INSTANCE_ID, USER_A, COLLECTION_A]);
    expect(stored).toBeTruthy();
    const older = structuredClone(stored!) as unknown as {
      snapshot: { history: Array<{ source: string }> };
    };
    older.snapshot.history[0]!.source = "offline";
    await rawPut(factory, "copies", older);

    const visible = await client.getVisibleSnapshot(COLLECTION_A);
    expect(visible?.history?.[0]?.source).toBe("app");
  });

  test("keeps the last complete copy when an update fails mid-way or storage rejects it", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    const failedResponses = [
      new Response("{broken", { status: 200 }),
      truncatedResponse(),
      jsonResponse({ ...makeSnapshot(COLLECTION_A, "snap_bad"), contractVersion: 2 }),
      jsonResponse({ ...makeSnapshot(COLLECTION_A, "snap_bad_write"), write: { contractVersion: 2 } }),
      jsonResponse(makeSnapshot(COLLECTION_B, "snap_wrong_collection")),
    ];
    for (const response of failedResponses) {
      source.enqueue(response);
      const outcome = await client.refreshCollection(COLLECTION_A);
      expect(outcome.kind).toBe("unknown");
      expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v1");
      const state = await client.getState(COLLECTION_A);
      expect(state).toMatchObject({
        status: "offline",
        saved: true,
        readAvailable: true,
        dataReady: true,
        visibility: "visible",
        snapshotVersion: "snap_v1",
        lastOutcome: "unknown",
      });
    }

    source.enqueueNetworkError();
    expect((await client.refreshCollection(COLLECTION_A)).kind).toBe("unknown");
    expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v1");

    const originalPut = IDBObjectStore.prototype.put;
    const putSpy = vi.spyOn(IDBObjectStore.prototype, "put").mockImplementation(function (
      this: IDBObjectStore,
      value: unknown,
      key?: IDBValidKey
    ) {
      if (this.name === "copies") {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      }
      return originalPut.call(this, value, key);
    });

    try {
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_quota")));
      const outcome = await client.refreshCollection(COLLECTION_A);
      expect(outcome).toMatchObject({ kind: "unknown", reason: "storage_error" });
    } finally {
      putSpy.mockRestore();
    }

    const originalStagePut = IDBObjectStore.prototype.put;
    const stageSpy = vi.spyOn(IDBObjectStore.prototype, "put").mockImplementation(function (
      this: IDBObjectStore,
      value: unknown,
      key?: IDBValidKey
    ) {
      if (this.name === "staging") {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      }
      return originalStagePut.call(this, value, key);
    });

    try {
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_stage_quota")));
      const outcome = await client.refreshCollection(COLLECTION_A);
      expect(outcome).toMatchObject({ kind: "unknown", reason: "storage_error" });
    } finally {
      stageSpy.mockRestore();
    }

    expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v1");
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);
    expect(await rawGetAll(factory, "copies")).toHaveLength(1);
    const state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({ readAvailable: true, visibility: "visible", status: "offline" });
  });

  test("drops a late success that races a newer refusal, then restores after a fresh success", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    const slow = deferred<Response>();
    source.enqueue(() => slow.promise);
    const firstRefresh = client.refreshCollection(COLLECTION_A);
    await waitForCalls(source, 2);

    source.enqueue(errorResponse(403, "collection_suspended"));
    const secondRefresh = client.refreshCollection(COLLECTION_A);
    expect(await secondRefresh).toMatchObject({
      kind: "temporary_refusal",
      code: "collection_suspended",
      applied: true,
    });

    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_late")));
    expect((await firstRefresh).kind).toBe("skipped");

    let state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "offline",
      saved: true,
      readAvailable: false,
      dataReady: true,
      visibility: "hidden",
      hiddenReason: "collection_suspended",
      snapshotVersion: "snap_v1",
    });
    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v3")));
    expect(await client.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "confirmed",
      applied: true,
    });
    state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      visibility: "visible",
      hiddenReason: null,
      snapshotVersion: "snap_v3",
    });
    expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v3");
  });

  test("a later refusal from another tab wins over an in-flight success in this tab", async () => {
    const factory = new IDBFactory();
    const sourceA = new TestOfflineSnapshotSource();
    const sourceB = new TestOfflineSnapshotSource();
    const clientA = makeClient(factory, sourceA);
    await clientA.open();
    const clientB = makeClient(factory, sourceB);
    await clientB.open();

    sourceA.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await clientA.saveCollection(COLLECTION_A);

    const slow = deferred<Response>();
    sourceA.enqueue(() => slow.promise);
    const refreshA = clientA.refreshCollection(COLLECTION_A);
    await waitForCalls(sourceA, 2);

    sourceB.enqueue(errorResponse(403, "collection_suspended"));
    expect(await clientB.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "temporary_refusal",
      applied: true,
    });

    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_late")));
    expect((await refreshA).kind).toBe("skipped");

    const snapshotA = await clientA.getVisibleSnapshot(COLLECTION_A);
    const snapshotB = await clientB.getVisibleSnapshot(COLLECTION_A);
    expect(snapshotA).toBeNull();
    expect(snapshotB).toBeNull();
    expect(await clientA.getState(COLLECTION_A)).toMatchObject({
      visibility: "hidden",
      hiddenReason: "collection_suspended",
      snapshotVersion: "snap_v1",
      dataReady: true,
    });
  });

  test("a late refusal from an older check cannot hide a newer confirmed success", async () => {
    const factory = new IDBFactory();
    const sourceA = new TestOfflineSnapshotSource();
    const sourceB = new TestOfflineSnapshotSource();
    const clientA = makeClient(factory, sourceA);
    await clientA.open();
    const clientB = makeClient(factory, sourceB);
    await clientB.open();

    sourceA.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await clientA.saveCollection(COLLECTION_A);

    const slowRefusal = deferred<Response>();
    sourceA.enqueue(() => slowRefusal.promise);
    const refuseA = clientA.refreshCollection(COLLECTION_A);
    await waitForCalls(sourceA, 2);

    // Tab B starts a newer check and publishes a fresh snapshot first.
    sourceB.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v2")));
    expect(await clientB.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "confirmed",
      applied: true,
    });

    slowRefusal.resolve(errorResponse(403, "collection_suspended"));
    expect(await refuseA).toMatchObject({ kind: "skipped", reason: "superseded" });
    expect((await clientA.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v2");
    expect((await clientB.getState(COLLECTION_A)).visibility).toBe("visible");
  });

  test("a final refusal deletes all local data and blocks an in-flight success", async () => {
    const factory = new IDBFactory();
    const sourceA = new TestOfflineSnapshotSource();
    const sourceB = new TestOfflineSnapshotSource();
    const clientA = makeClient(factory, sourceA);
    await clientA.open();
    const clientB = makeClient(factory, sourceB);
    await clientB.open();

    sourceA.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await clientA.saveCollection(COLLECTION_A);

    const slow = deferred<Response>();
    sourceA.enqueue(() => slow.promise);
    const refreshA = clientA.refreshCollection(COLLECTION_A);
    await waitForCalls(sourceA, 2);

    sourceB.enqueue(errorResponse(403, "collection_access_lost"));
    expect(await clientB.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "final_refusal",
      code: "collection_access_lost",
      applied: true,
    });

    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_late")));
    expect((await refreshA).kind).toBe("skipped");

    expect(await clientA.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await clientB.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await clientA.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      saved: false,
      readAvailable: false,
      dataReady: false,
      visibility: null,
    });
    expect(await clientB.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      saved: false,
      readAvailable: false,
      dataReady: false,
      visibility: null,
      accessStatus: "final_refusal",
    });
    expect(await rawGetAll(factory, "copies")).toHaveLength(0);
    expect(await rawGetAll(factory, "files")).toHaveLength(0);
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);

    // A later connection failure does not resurrect the deleted copy.
    sourceA.enqueueNetworkError();
    expect(await clientA.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "skipped",
      reason: "not_saved",
    });
    expect(await clientA.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      visibility: null,
      readAvailable: false,
      dataReady: false,
    });
  });

  test("temporary refusal hides without deleting, survives unknown outcomes, and a fresh success restores it", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const store = await openProvidedStore(factory);
    const client = makeClient(factory, source, { store });
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    await store.putCommittedFile(scope(COLLECTION_A), {
      fileId: THUMBNAIL_ID,
      blob: new Blob(["thumb"]),
      mimeType: "image/jpeg",
      sizeBytes: 5,
      kind: "thumbnail",
      parentAttachmentId: ORIGINAL_ID,
      committedAt: "2026-12-21T12:00:00Z",
    });
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      dataReady: true,
      filesReady: true,
      requiredFileCount: 1,
      committedFileCount: 1,
    });
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();

    source.enqueue(errorResponse(403, "personal_data_consent_required"));
    expect(await client.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "temporary_refusal",
      code: "personal_data_consent_required",
      applied: true,
    });

    let state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "offline",
      saved: true,
      readAvailable: false,
      dataReady: true,
      filesReady: true,
      visibility: "hidden",
      hiddenReason: "personal_data_consent_required",
      accessStatus: "temporary_refusal",
    });
    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
    expect(
      await store.putCommittedFile(scope(COLLECTION_A), {
        fileId: ORIGINAL_ID,
        blob: new Blob(["original"]),
        mimeType: "image/jpeg",
        sizeBytes: 8,
        kind: "original",
        committedAt: "2026-12-21T12:00:00Z",
      })
    ).toBe(false);
    expect(await rawGetAll(factory, "copies")).toHaveLength(1);
    expect(await rawGetAll(factory, "files")).toHaveLength(1);

    source.enqueueNetworkError();
    expect((await client.refreshCollection(COLLECTION_A)).kind).toBe("unknown");
    state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      visibility: "hidden",
      readAvailable: false,
      dataReady: true,
      hiddenReason: "personal_data_consent_required",
      accessStatus: "temporary_refusal",
    });

    source.enqueue(errorResponse(401, "session_unverified"));
    expect((await client.refreshCollection(COLLECTION_A)).kind).toBe("session_unverified");
    expect((await client.getState(COLLECTION_A)).visibility).toBe("hidden");

    source.enqueue(errorResponse(403, "collection_suspended"));
    await client.refreshCollection(COLLECTION_A);
    expect((await client.getState(COLLECTION_A)).hiddenReason).toBe("collection_suspended");

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v2")));
    expect(await client.refreshCollection(COLLECTION_A)).toMatchObject({
      kind: "confirmed",
      applied: true,
    });
    state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      visibility: "visible",
      hiddenReason: null,
      accessStatus: "confirmed",
      snapshotVersion: "snap_v2",
      dataReady: true,
      filesReady: true,
    });
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();
  });

  test("unknown, unverified and client-error outcomes keep the last confirmed visibility", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    const cases: Array<{ response: Response; kind: string; status?: number; retryAfter?: string }> = [
      { response: errorResponse(401, "session_unverified"), kind: "session_unverified" },
      {
        response: errorResponse(429, "rate_limited", { "Retry-After": "15" }),
        kind: "unknown",
        status: 429,
        retryAfter: "15",
      },
      { response: errorResponse(503, "snapshot_unavailable"), kind: "unknown", status: 503 },
      { response: errorResponse(422, "invalid_request"), kind: "invalid_request" },
      { response: new Response("not-json", { status: 200 }), kind: "unknown" },
    ];

    for (const item of cases) {
      source.enqueue(item.response);
      const outcome = await client.refreshCollection(COLLECTION_A);
      expect(outcome.kind).toBe(item.kind);
      if (item.status !== undefined) {
        expect(outcome).toMatchObject({ status: item.status });
      }
      if (item.retryAfter !== undefined) {
        expect(outcome).toMatchObject({ retryAfter: item.retryAfter });
      }

      expect((await client.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_v1");
      expect(await client.getState(COLLECTION_A)).toMatchObject({
        status: "offline",
        saved: true,
        readAvailable: true,
        visibility: "visible",
        snapshotVersion: "snap_v1",
        accessStatus: "unverified",
      });
    }
  });

  test("partitions copies by application instance, principal and collection, and purges a previous principal", async () => {
    const factory = new IDBFactory();
    const sourceA = new TestOfflineSnapshotSource();
    const clientA = makeClient(factory, sourceA);
    await clientA.open();

    sourceA.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_a_1", { name: "A home" })));
    await clientA.saveCollection(COLLECTION_A);
    sourceA.enqueue(jsonResponse(makeSnapshot(COLLECTION_B, "snap_b_1", { name: "B home" })));
    await clientA.saveCollection(COLLECTION_B);

    // Same principal and collection in another application instance is isolated.
    const sourceOtherInstance = new TestOfflineSnapshotSource();
    const otherInstance = makeClient(factory, sourceOtherInstance, { instanceId: "instance-2" });
    await otherInstance.open();
    sourceOtherInstance.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_other_instance")));
    await otherInstance.saveCollection(COLLECTION_A);
    expect((await otherInstance.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_other_instance");
    expect((await clientA.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_a_1");

    // Collection switch does not mix snapshots.
    expect((await clientA.getVisibleSnapshot(COLLECTION_B))?.snapshotVersion).toBe("snap_b_1");

    // Start a late update for user A, then switch to user B before it resolves.
    const slow = deferred<Response>();
    sourceA.enqueue(() => slow.promise);
    const lateRefresh = clientA.refreshCollection(COLLECTION_A);
    await waitForCalls(sourceA, 3);

    // A different principal purges the previous principal's copies before use.
    const sourceB = new TestOfflineSnapshotSource();
    const clientB = makeClient(factory, sourceB, { principalId: USER_B });
    await clientB.open();
    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_user_a_late")));
    expect((await lateRefresh).kind).toBe("skipped");

    expect(await clientB.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await clientB.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      principalActive: true,
      readAvailable: false,
    });
    expect(await clientA.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await clientA.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      principalActive: false,
      readAvailable: false,
    });

    const copiesAfterSwitch = await rawGetAll<StoredOfflineCopy>(factory, "copies");
    expect(copiesAfterSwitch.some(copy => copy.instanceId === INSTANCE_ID && copy.principalId === USER_A)).toBe(false);

    sourceB.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_user_b", { name: "B private" })));
    await clientB.saveCollection(COLLECTION_A);
    expect((await clientB.getVisibleSnapshot(COLLECTION_A))?.collection.name).toBe("B private");
    expect(await clientA.getVisibleSnapshot(COLLECTION_A)).toBeNull();

    // The other instance keeps its own copy across the principal switch in instance-1.
    expect((await otherInstance.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_other_instance");
  });

  test("removing a collection deletes only that copy and blocks a late update", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_a")));
    await client.saveCollection(COLLECTION_A);
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_B, "snap_b")));
    await client.saveCollection(COLLECTION_B);

    const slow = deferred<Response>();
    source.enqueue(() => slow.promise);
    const refreshA = client.refreshCollection(COLLECTION_A);
    await waitForCalls(source, 3);

    await client.removeCollection(COLLECTION_A);
    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_late")));
    expect((await refreshA).kind).toBe("skipped");

    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({ saved: false, readAvailable: false });
    expect((await client.getVisibleSnapshot(COLLECTION_B))?.snapshotVersion).toBe("snap_b");
  });

  test("explicit logout clears all current-user copies without touching the network", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const store = await openProvidedStore(factory);
    const client = makeClient(factory, source, { store });
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_a")));
    await client.saveCollection(COLLECTION_A);
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_B, "snap_b")));
    await client.saveCollection(COLLECTION_B);
    await store.putCommittedFile(scope(COLLECTION_A), {
      fileId: THUMBNAIL_ID,
      blob: new Blob(["thumb"]),
      mimeType: "image/jpeg",
      sizeBytes: 5,
      kind: "thumbnail",
      parentAttachmentId: ORIGINAL_ID,
      committedAt: "2026-12-21T12:00:00Z",
    });
    const callsBeforeLogout = source.calls.length;

    await client.logout();

    expect(source.calls).toHaveLength(callsBeforeLogout);
    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await client.getVisibleSnapshot(COLLECTION_B)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      readAvailable: false,
      dataReady: false,
      principalActive: false,
    });
    expect(await rawGetAll(factory, "copies")).toHaveLength(0);
    expect(await rawGetAll(factory, "files")).toHaveLength(0);
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);
  });

  test("logout during an in-flight update prevents the late response from reopening data", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    const slow = deferred<Response>();
    source.enqueue(() => slow.promise);
    const refresh = client.refreshCollection(COLLECTION_A);
    await waitForCalls(source, 2);

    await client.logout();
    slow.resolve(jsonResponse(makeSnapshot(COLLECTION_A, "snap_late")));
    expect((await refresh).kind).toBe("skipped");

    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      readAvailable: false,
      principalActive: false,
    });
    expect(await rawGetAll(factory, "copies")).toHaveLength(0);
  });

  test("a different client opening as the same user after logout starts clean", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const first = makeClient(factory, source);
    await first.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await first.saveCollection(COLLECTION_A);
    await first.logout();

    const second = makeClient(factory, new TestOfflineSnapshotSource());
    await second.open();
    expect(await second.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await second.getState(COLLECTION_A)).toMatchObject({ saved: false, dataReady: false });
  });

  test("cold start keeps an old copy readable without expiry and online events trigger real checks", async () => {
    const factory = new IDBFactory();
    const firstSource = new TestOfflineSnapshotSource();
    const first = makeClient(factory, firstSource, {
      now: () => new Date("2026-12-21T12:00:00Z"),
    });
    await first.open();
    firstSource.enqueue(
      jsonResponse(
        makeSnapshot(COLLECTION_A, "snap_old", {
          capturedAt: "2020-01-01T00:00:00Z",
          name: "Archived home",
        })
      )
    );
    await first.saveCollection(COLLECTION_A);

    // Leave a staging record behind to mimic an interrupted update/restart.
    await rawPut(factory, "staging", {
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      collectionId: COLLECTION_A,
      stagingId: "stale-update",
      kind: "snapshot",
      schemaVersion: OFFLINE_SCHEMA_VERSION,
      snapshot: makeSnapshot(COLLECTION_A, "snap_stale"),
      baseRevision: 1,
      generation: 1,
      createdAt: "2020-01-01T00:00:00Z",
    });
    first.close();

    const source = new TestOfflineSnapshotSource();
    const second = makeClient(factory, source, {
      now: () => new Date("2030-06-01T00:00:00Z"),
    });
    await second.open();
    expect(await rawGetAll(factory, "staging")).toHaveLength(0);

    // No artificial expiry and no live check yet: the copy is readable offline.
    let state = await second.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "offline",
      saved: true,
      readAvailable: true,
      dataReady: true,
      visibility: "visible",
      accessStatus: "confirmed",
      snapshotVersion: "snap_old",
    });
    expect((await second.getVisibleSnapshot(COLLECTION_A))?.collection.name).toBe("Archived home");

    second.setActiveCollection(COLLECTION_A);
    class MockWindow extends EventTarget {}
    class MockDocument extends EventTarget {
      visibilityState = "visible";
    }
    const win = new MockWindow();
    const doc = new MockDocument();
    const winTarget = win as unknown as OfflineEventTarget;
    const docTarget = doc as unknown as OfflineDocumentTarget;

    source.enqueueNetworkError();
    const stop = second.startLifecycle({ window: winTarget, document: docTarget });
    await second.waitForIdle();
    expect(source.calls).toHaveLength(1);
    state = await second.getState(COLLECTION_A);
    expect(state).toMatchObject({ status: "offline", readAvailable: true, snapshotVersion: "snap_old" });

    // The online event alone must not set the status to online; it runs a real check.
    const callsBeforeOnline = source.calls.length;
    source.enqueueNetworkError();
    win.dispatchEvent(new Event("online"));
    await second.waitForIdle();
    expect(source.calls).toHaveLength(callsBeforeOnline + 1);
    expect(await second.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      readAvailable: true,
      snapshotVersion: "snap_old",
    });

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_updated")));
    win.dispatchEvent(new Event("online"));
    await second.waitForIdle();
    expect(source.calls).toHaveLength(callsBeforeOnline + 2);
    state = await second.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      snapshotVersion: "snap_updated",
      readAvailable: true,
    });
    expect((await second.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_updated");

    // Returning to the app runs the foreground check; hidden visibility does not.
    doc.visibilityState = "hidden";
    const callsBeforeHidden = source.calls.length;
    doc.dispatchEvent(new Event("visibilitychange"));
    await second.waitForIdle();
    expect(source.calls).toHaveLength(callsBeforeHidden);

    doc.visibilityState = "visible";
    source.enqueueNetworkError();
    doc.dispatchEvent(new Event("visibilitychange"));
    await second.waitForIdle();
    expect(source.calls).toHaveLength(callsBeforeHidden + 1);
    expect((await second.getState(COLLECTION_A)).status).toBe("offline");
    expect((await second.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_updated");

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_pageshow")));
    win.dispatchEvent(new Event("pageshow"));
    await second.waitForIdle();
    expect((await second.getState(COLLECTION_A)).status).toBe("online");
    expect((await second.getVisibleSnapshot(COLLECTION_A))?.snapshotVersion).toBe("snap_pageshow");

    stop();
    const callsAfterStop = source.calls.length;
    win.dispatchEvent(new Event("online"));
    await second.waitForIdle();
    expect(source.calls).toHaveLength(callsAfterStop);
  });

  test("cancels an in-flight foreground check and reports offline when connectivity is lost", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);
    expect((await client.getState(COLLECTION_A)).status).toBe("online");

    let aborted = false;
    source.enqueue(
      (_collectionId, options) =>
        new Promise<Response>((_resolve, reject) => {
          options?.signal?.addEventListener("abort", () => {
            aborted = true;
            reject(new DOMException("Aborted", "AbortError"));
          });
        })
    );
    const pending = client.refreshCollection(COLLECTION_A);
    await waitForCalls(source, 2);
    expect((await client.getState(COLLECTION_A)).status).toBe("syncing");

    client.handleOffline();
    expect(await pending).toMatchObject({ kind: "skipped", reason: "superseded" });
    expect(aborted).toBe(true);
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      syncing: false,
      readAvailable: true,
      lastOutcome: "confirmed",
    });
  });

  test("skips foreground checks while the browser reports offline and catches up when online", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    client.setActiveCollection(COLLECTION_A);
    let online = false;
    class MockWindow extends EventTarget {}
    class MockDocument extends EventTarget {
      visibilityState = "visible";
    }
    const win = new MockWindow();
    const doc = new MockDocument();
    const stop = client.startLifecycle({
      window: win as unknown as OfflineEventTarget,
      document: doc as unknown as OfflineDocumentTarget,
      isOnline: () => online,
    });
    await client.waitForIdle();
    expect(source.calls).toHaveLength(1);
    expect(await client.getState(COLLECTION_A)).toMatchObject({ status: "offline", readAvailable: true });

    doc.dispatchEvent(new Event("visibilitychange"));
    win.dispatchEvent(new Event("pageshow"));
    await client.waitForIdle();
    expect(source.calls).toHaveLength(1);

    online = true;
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v2")));
    doc.dispatchEvent(new Event("visibilitychange"));
    await client.waitForIdle();
    expect(source.calls).toHaveLength(2);
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      snapshotVersion: "snap_v2",
    });
    stop();
  });

  test("times out a hanging foreground snapshot check as offline", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source, { snapshotTimeoutMs: 20 });
    await client.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    source.enqueue(
      (_collectionId, options) =>
        new Promise<Response>((_resolve, reject) => {
          options?.signal?.addEventListener("abort", () => {
            reject(new DOMException("Aborted", "AbortError"));
          });
        })
    );
    expect(await client.refreshCollection(COLLECTION_A)).toMatchObject({ kind: "unknown", reason: "timeout" });
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      syncing: false,
      readAvailable: true,
      snapshotVersion: "snap_v1",
    });
  });

  test("cleared browser storage means the copy is no longer ready", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    // A fresh IndexedDB factory stands for browser storage being cleared.
    const clearedFactory = new IDBFactory();
    const fresh = makeClient(clearedFactory, new TestOfflineSnapshotSource());
    await fresh.open();
    expect(await fresh.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await fresh.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      saved: false,
      readAvailable: false,
      dataReady: false,
      filesReady: false,
      visibility: null,
      snapshotVersion: null,
    });
  });

  test("never persists tokens next to the snapshot", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();
    const secret = "super-secret-session-token";
    source.enqueue(jsonResponse(makeSnapshotWithSecrets(COLLECTION_A, "snap_secret", secret)));

    expect(await client.saveCollection(COLLECTION_A)).toMatchObject({ kind: "confirmed", applied: true });
    const copies = await rawGetAll<StoredOfflineCopy>(factory, "copies");
    const serializedCopies = JSON.stringify(copies);
    expect(serializedCopies).not.toContain(secret);
    expect(serializedCopies).not.toContain("accessToken");
    expect(serializedCopies).not.toContain("sessionToken");
    expect(serializedCopies).not.toContain("downloadToken");
    expect(serializedCopies).not.toContain("password");
    const snapshot = await client.getVisibleSnapshot(COLLECTION_A);
    expect(JSON.stringify(snapshot)).not.toContain(secret);
  });

  test("local schema version mismatch is not shown as a ready copy", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const client = makeClient(factory, source);
    await client.open();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    const key: IDBValidKey = [INSTANCE_ID, USER_A, COLLECTION_A];
    const copy = await rawGet<StoredOfflineCopy>(factory, "copies", key);
    expect(copy).toBeDefined();
    await rawPut(factory, "copies", {
      ...copy,
      schemaVersion: OFFLINE_SCHEMA_VERSION + 1,
    });

    expect(await client.getVisibleSnapshot(COLLECTION_A)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      saved: false,
      readAvailable: false,
      dataReady: false,
      visibility: null,
    });
  });

  test("tracks data and file readiness separately and removes unreferenced files after a swap", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const store = await openProvidedStore(factory);
    const client = makeClient(factory, source, { store });
    await client.open();

    const firstSnapshot = makeSnapshot(COLLECTION_A, "snap_v1");
    const { secondThumbnail } = addSecondEntity(firstSnapshot);

    source.enqueue(jsonResponse(firstSnapshot));
    await client.saveCollection(COLLECTION_A);

    let state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      dataReady: true,
      filesReady: false,
      requiredFileCount: 2,
      committedFileCount: 0,
    });

    for (const fileId of [THUMBNAIL_ID, secondThumbnail]) {
      expect(
        await store.putCommittedFile(scope(COLLECTION_A), {
          fileId,
          blob: new Blob([`bytes-${fileId}`]),
          mimeType: "image/jpeg",
          sizeBytes: 10,
          kind: "thumbnail",
          parentAttachmentId: ORIGINAL_ID,
          committedAt: "2026-12-21T12:00:00Z",
        })
      ).toBe(true);
    }
    state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({ dataReady: true, filesReady: true, committedFileCount: 2 });

    const secondSnapshot = makeSnapshot(COLLECTION_A, "snap_v2");
    source.enqueue(jsonResponse(secondSnapshot));
    await client.refreshCollection(COLLECTION_A);

    expect(await store.readFile(scope(COLLECTION_A), secondThumbnail)).toBeNull();
    expect(await store.readFile(scope(COLLECTION_A), THUMBNAIL_ID)).not.toBeNull();
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      dataReady: true,
      filesReady: true,
      requiredFileCount: 1,
      committedFileCount: 1,
    });
  });

  test("updating file selection releases unselected originals and keeps individually selected ones", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const store = await openProvidedStore(factory);
    const client = makeClient(factory, source, { store });
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    await client.saveCollection(COLLECTION_A);

    expect(await client.setFileSelection(COLLECTION_A, { originalTypes: ["photo"], originalIds: [] })).toEqual([]);
    for (const input of [
      {
        fileId: THUMBNAIL_ID,
        mimeType: "image/jpeg",
        kind: "thumbnail" as const,
        parentAttachmentId: ORIGINAL_ID,
      },
      { fileId: ORIGINAL_ID, mimeType: "image/jpeg", kind: "original" as const },
    ]) {
      expect(
        await store.putCommittedFile(scope(COLLECTION_A), {
          ...input,
          blob: new Blob([input.fileId]),
          sizeBytes: 10,
          committedAt: "2026-12-21T12:00:00Z",
        })
      ).toBe(true);
    }
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesReady: true,
      requiredFileCount: 2,
      committedFileCount: 2,
    });

    // Disabling the type keeps the individually selected original.
    expect(await client.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [ORIGINAL_ID] })).toEqual([]);
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).not.toBeNull();
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();

    // Removing the individual selection releases the unselected original.
    expect(await client.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [] })).toEqual([ORIGINAL_ID]);
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).toBeNull();
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesReady: true,
      requiredFileCount: 1,
      committedFileCount: 1,
    });
  });
});
