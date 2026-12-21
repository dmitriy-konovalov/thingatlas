import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test, vi } from "vitest";
import {
  COLLECTION_A,
  INSTANCE_ID,
  ORIGINAL_ID,
  THUMBNAIL_ID,
  USER_A,
  USER_B,
  deferred,
  errorResponse,
  jsonResponse,
  makeSnapshot,
  waitForCalls,
} from "../../test/support/offline-fixtures";
import { TestOfflineFileSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import { createOfflineSyncClient, type OfflineSyncClient, type OfflineSyncClientOptions } from "./client";
import { OfflineStore } from "./store";
import type { OfflineSnapshotV1 } from "./types";

const clients: OfflineSyncClient[] = [];
const stores: OfflineStore[] = [];

afterEach(() => {
  vi.restoreAllMocks();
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
  fileSource: TestOfflineFileSource,
  overrides: Partial<OfflineSyncClientOptions> = {}
): OfflineSyncClient {
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source,
    fileSource,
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

function scope(collectionId: string, principalId = USER_A) {
  return { instanceId: INSTANCE_ID, principalId, collectionId };
}

function fileBytes(bytes: string, mimeType = "image/jpeg"): Response {
  return new Response(bytes, {
    status: 200,
    headers: {
      "Content-Type": mimeType,
      "Content-Length": String(new TextEncoder().encode(bytes).byteLength),
    },
  });
}

function interruptedBytes(bytes: string, mimeType = "image/jpeg"): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(new TextEncoder().encode(bytes));
      controller.error(new Error("connection lost"));
    },
  });
  return new Response(stream, { status: 200, headers: { "Content-Type": mimeType } });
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

function addManual(snapshot: OfflineSnapshotV1, id = "99999999-9999-4999-8999-999999999999") {
  snapshot.entities[0]!.attachments.push({
    id,
    kind: "original",
    type: "manual",
    primary: false,
    title: "manual.pdf",
    mimeType: "application/pdf",
    sizeBytes: 1000,
    externalLink: false,
    url: null,
  });
  return id;
}

describe("offline file sync", () => {
  test("saves thumbnails by default, reports actual progress and separates data from file readiness", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    files.enqueue(THUMBNAIL_ID, fileBytes("thumb-bytes"));

    expect(await client.saveCollection(COLLECTION_A)).toMatchObject({ kind: "confirmed", applied: true });
    await client.waitForIdle();

    expect(files.calls.map(call => call.fileId)).toEqual([THUMBNAIL_ID]);
    const state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      dataReady: true,
      filesReady: true,
      requiredFileCount: 1,
      committedFileCount: 1,
      downloadedBytes: 11,
      requiredBytes: 11,
      filesSyncing: false,
      fileSyncError: null,
      capturedAt: "2026-12-21T12:00:00Z",
      confirmedAt: "2026-12-21T12:00:00.000Z",
    });
    const thumbnail = await client.getFile(COLLECTION_A, THUMBNAIL_ID);
    expect(thumbnail?.blob).toBeInstanceOf(Blob);
    expect(await thumbnail?.blob.text()).toBe("thumb-bytes");
    expect(thumbnail?.sizeBytes).toBe(11);
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).toBeNull();
  });

  test("shows syncing and the file being downloaded while a transfer is in flight", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    const pending = deferred<Response>();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    files.enqueue(THUMBNAIL_ID, () => pending.promise);

    await client.saveCollection(COLLECTION_A);
    await waitForCalls(files, 1);
    let state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "syncing",
      dataReady: true,
      filesReady: false,
      filesSyncing: true,
      downloadingFileId: THUMBNAIL_ID,
      committedFileCount: 0,
    });

    pending.resolve(fileBytes("thumbnail"));
    await client.waitForIdle();
    state = await client.getState(COLLECTION_A);
    expect(state).toMatchObject({
      status: "online",
      filesReady: true,
      filesSyncing: false,
      downloadingFileId: null,
      committedFileCount: 1,
    });
  });

  test("does not download an original when a photo has no thumbnail and the type is not selected", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    source.enqueue(
      jsonResponse(makeSnapshot(COLLECTION_A, "snap_no_thumb", { includeOriginal: true, includeThumbnail: false }))
    );
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();

    expect(files.calls).toEqual([]);
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      dataReady: true,
      filesReady: true,
      requiredFileCount: 0,
      committedFileCount: 0,
    });
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).toBeNull();

    files.enqueue(ORIGINAL_ID, fileBytes("original-photo"));
    await client.setFileSelection(COLLECTION_A, { originalTypes: ["photo"], originalIds: [] });
    await client.waitForIdle();
    expect(files.calls.map(call => call.fileId)).toEqual([ORIGINAL_ID]);
    expect(await (await client.getFile(COLLECTION_A, ORIGINAL_ID))?.blob.text()).toBe("original-photo");
  });

  test("downloads originals by selected type and individual action, releasing only type-only files on disable", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    const snapshot = makeSnapshot(COLLECTION_A, "snap_v1");
    const manualId = addManual(snapshot);
    source.enqueue(jsonResponse(snapshot));
    files.enqueue(THUMBNAIL_ID, fileBytes("thumb"));
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();
    expect(files.calls.map(call => call.fileId)).toEqual([THUMBNAIL_ID]);

    files.enqueue(ORIGINAL_ID, fileBytes("photo-original"));
    files.enqueue(manualId, fileBytes("%PDF manual", "application/pdf"));
    await client.setFileSelection(COLLECTION_A, { originalTypes: ["photo", "manual"], originalIds: [] });
    await client.waitForIdle();
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).not.toBeNull();
    expect(await client.getFile(COLLECTION_A, manualId)).not.toBeNull();

    await client.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [ORIGINAL_ID] });
    await client.waitForIdle();
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).not.toBeNull();
    expect(await client.getFile(COLLECTION_A, manualId)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesReady: true,
      requiredFileCount: 2,
      committedFileCount: 2,
    });

    await client.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [] });
    await client.waitForIdle();
    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).toBeNull();
    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();
  });

  test("keeps external links as metadata only and never fetches them", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    const snapshot = makeSnapshot(COLLECTION_A, "snap_v1");
    const externalId = "12121212-1212-4121-8121-121212121212";
    snapshot.entities[0]!.attachments.push({
      id: externalId,
      kind: "original",
      type: "attachment",
      primary: false,
      title: "External manual",
      mimeType: "link/url",
      sizeBytes: 0,
      externalLink: true,
      url: "https://example.com/manual",
    });
    source.enqueue(jsonResponse(snapshot));
    files.enqueue(THUMBNAIL_ID, fileBytes("thumb"));
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();

    expect(files.calls.map(call => call.fileId)).toEqual([THUMBNAIL_ID]);
    expect(await client.getFile(COLLECTION_A, externalId)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({ filesReady: true, requiredFileCount: 1 });
  });

  test("keeps partial progress after an interrupted transfer and resumes missing files on reconnect", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();
    client.setActiveCollection(COLLECTION_A);

    const firstSnapshot = makeSnapshot(COLLECTION_A, "snap_v1");
    const { secondThumbnail } = addSecondEntity(firstSnapshot);
    source.enqueue(jsonResponse(firstSnapshot));
    files.enqueue(THUMBNAIL_ID, fileBytes("first-thumb"));
    files.enqueue(secondThumbnail, interruptedBytes("partial"));
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();

    expect(await (await client.getFile(COLLECTION_A, THUMBNAIL_ID))?.blob.text()).toBe("first-thumb");
    expect(await client.getFile(COLLECTION_A, secondThumbnail)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "offline",
      accessStatus: "unverified",
      readAvailable: true,
      dataReady: true,
      filesReady: false,
      requiredFileCount: 2,
      committedFileCount: 1,
      fileSyncError: "interrupted",
      failedFileIds: [secondThumbnail],
    });

    const secondSnapshot = makeSnapshot(COLLECTION_A, "snap_v2");
    addSecondEntity(secondSnapshot);
    source.enqueue(jsonResponse(secondSnapshot));
    files.enqueue(secondThumbnail, fileBytes("second-resumed"));
    await client.handleOnline();
    await client.waitForIdle();

    expect(await (await client.getFile(COLLECTION_A, secondThumbnail))?.blob.text()).toBe("second-resumed");
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      snapshotVersion: "snap_v2",
      filesReady: true,
      committedFileCount: 2,
      fileSyncError: null,
      failedFileIds: [],
    });
  });

  test("persists committed files and selection across restart and resumes missing files on launch", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const firstClient = makeClient(factory, source, files);
    await firstClient.open();
    firstClient.setActiveCollection(COLLECTION_A);

    const snapshot = makeSnapshot(COLLECTION_A, "snap_restart");
    const manualId = addManual(snapshot);
    const { secondThumbnail } = addSecondEntity(snapshot);
    source.enqueue(jsonResponse(snapshot));
    files.enqueue(THUMBNAIL_ID, fileBytes("first-thumb"));
    files.enqueue(secondThumbnail, interruptedBytes("partial"));
    await firstClient.saveCollection(COLLECTION_A);
    await firstClient.waitForIdle();
    files.enqueue(manualId, fileBytes("%PDF restart", "application/pdf"));
    await firstClient.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [manualId] });
    await firstClient.waitForIdle();
    expect(await firstClient.getState(COLLECTION_A)).toMatchObject({
      dataReady: true,
      filesReady: false,
      requiredFileCount: 3,
      committedFileCount: 2,
    });
    firstClient.close();

    const secondFiles = new TestOfflineFileSource();
    const secondClient = makeClient(factory, source, secondFiles);
    await secondClient.open();
    secondClient.setActiveCollection(COLLECTION_A);
    expect(await secondClient.getFileSelection(COLLECTION_A)).toEqual({
      originalTypes: [],
      originalIds: [manualId],
    });
    expect(await (await secondClient.getFile(COLLECTION_A, THUMBNAIL_ID))?.blob.text()).toBe("first-thumb");
    expect(await secondClient.getFile(COLLECTION_A, secondThumbnail)).toBeNull();

    const refreshed = makeSnapshot(COLLECTION_A, "snap_restart_2");
    addManual(refreshed, manualId);
    addSecondEntity(refreshed);
    source.enqueue(jsonResponse(refreshed));
    secondFiles.enqueue(secondThumbnail, fileBytes("second-thumb"));
    await secondClient.handleLaunch();
    await secondClient.waitForIdle();

    expect(await (await secondClient.getFile(COLLECTION_A, secondThumbnail))?.blob.text()).toBe("second-thumb");
    expect(await secondClient.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      snapshotVersion: "snap_restart_2",
      filesReady: true,
      requiredFileCount: 3,
      committedFileCount: 3,
      fileSyncError: null,
    });
  });

  test("treats storage quota exhaustion as partial readiness and resumes after space frees", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const store = await openProvidedStore(factory);
    const client = makeClient(factory, source, files, { store });
    await client.open();

    const snapshot = makeSnapshot(COLLECTION_A, "snap_v1");
    const { secondThumbnail } = addSecondEntity(snapshot);
    const originalCommit = store.commitFileSuccess.bind(store);
    // Quota failures also keep the copy readable while the status reflects
    // the still-confirmed server reachability.
    let failSecond = true;
    vi.spyOn(store, "commitFileSuccess").mockImplementation(async (sc, input, expected) => {
      if (failSecond && input.fileId === secondThumbnail) {
        failSecond = false;
        throw new DOMException("storage full", "QuotaExceededError");
      }
      return originalCommit(sc, input, expected);
    });

    source.enqueue(jsonResponse(snapshot));
    files.enqueue(THUMBNAIL_ID, fileBytes("first-thumb"));
    files.enqueue(secondThumbnail, fileBytes("second-thumb"));
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();

    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).not.toBeNull();
    expect(await client.getFile(COLLECTION_A, secondThumbnail)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      readAvailable: true,
      dataReady: true,
      filesReady: false,
      committedFileCount: 1,
      fileSyncError: "quota_exceeded",
      failedFileIds: [secondThumbnail],
    });

    files.enqueue(secondThumbnail, fileBytes("second-thumb"));
    expect(await client.syncFiles(COLLECTION_A)).toMatchObject({ kind: "completed", downloaded: 1 });
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesReady: true,
      committedFileCount: 2,
      fileSyncError: null,
    });
  });

  test("a completed file response restores a temporarily hidden copy with fresh confirmation time", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const store = await openProvidedStore(factory);
    let now = "2026-12-21T12:00:00Z";
    const client = makeClient(factory, source, files, { store, now: () => new Date(now) });
    await client.open();

    const pending = deferred<Response>();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    files.enqueue(THUMBNAIL_ID, () => pending.promise);
    await client.saveCollection(COLLECTION_A);
    await waitForCalls(files, 1);

    const read = await store.readCollection(scope(COLLECTION_A));
    const hidden = await store.applyTemporaryRefusal(
      scope(COLLECTION_A),
      "personal_data_consent_required",
      { generation: read.generation!, revision: read.revision, sequence: read.sequence },
      "2026-12-21T12:10:00Z"
    );
    expect(hidden.applied).toBe(true);
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      visibility: "hidden",
      readAvailable: false,
      accessStatus: "temporary_refusal",
    });

    now = "2026-12-21T12:30:00Z";
    pending.resolve(fileBytes("restored-thumb"));
    await client.waitForIdle();

    expect(await (await client.getFile(COLLECTION_A, THUMBNAIL_ID))?.blob.text()).toBe("restored-thumb");
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      visibility: "visible",
      hiddenReason: null,
      readAvailable: true,
      filesReady: true,
      accessStatus: "confirmed",
      confirmedAt: "2026-12-21T12:30:00.000Z",
    });
  });

  test("disabling a type blocks a late response from returning the released original", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    files.enqueue(THUMBNAIL_ID, fileBytes("thumb"));
    await client.saveCollection(COLLECTION_A);
    await client.waitForIdle();

    const pending = deferred<Response>();
    files.enqueue(ORIGINAL_ID, () => pending.promise);
    await client.setFileSelection(COLLECTION_A, { originalTypes: ["photo"], originalIds: [] });
    await waitForCalls(files, 2);
    await client.setFileSelection(COLLECTION_A, { originalTypes: [], originalIds: [] });
    pending.resolve(fileBytes("late-original"));
    await client.waitForIdle();

    expect(await client.getFile(COLLECTION_A, ORIGINAL_ID)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesReady: true,
      requiredFileCount: 1,
      committedFileCount: 1,
    });
  });

  test("removing a collection, signing out, changing user or losing access rejects late file responses", async () => {
    // Removing the collection while its file request is in flight.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const client = makeClient(factory, source, files);
      await client.open();
      const pending = deferred<Response>();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, () => pending.promise);
      await client.saveCollection(COLLECTION_A);
      await waitForCalls(files, 1);
      await client.removeCollection(COLLECTION_A);
      pending.resolve(fileBytes("late"));
      await client.waitForIdle();
      expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
      expect(await client.getState(COLLECTION_A)).toMatchObject({ saved: false, filesReady: false });
    }

    // Explicit sign-out clears the copy before the late response arrives.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const client = makeClient(factory, source, files);
      await client.open();
      const pending = deferred<Response>();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, () => pending.promise);
      await client.saveCollection(COLLECTION_A);
      await waitForCalls(files, 1);
      await client.logout();
      pending.resolve(fileBytes("late"));
      await client.waitForIdle();
      expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
    }

    // Another principal opening the store purges the previous user's data.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const clientA = makeClient(factory, source, files);
      await clientA.open();
      const pending = deferred<Response>();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, () => pending.promise);
      await clientA.saveCollection(COLLECTION_A);
      await waitForCalls(files, 1);

      const clientB = makeClient(factory, source, new TestOfflineFileSource(), { principalId: USER_B });
      await clientB.open();
      pending.resolve(fileBytes("late"));
      await clientA.waitForIdle();
      expect(await clientA.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
    }

    // A final refusal from the file route deletes the copy immediately.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const client = makeClient(factory, source, files);
      await client.open();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, errorResponse(403, "collection_access_lost"));
      await client.saveCollection(COLLECTION_A);
      await client.waitForIdle();
      expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
      expect(await client.getState(COLLECTION_A)).toMatchObject({
        saved: false,
        readAvailable: false,
        accessStatus: "final_refusal",
        filesReady: false,
      });
    }

    // A temporary refusal from the file route hides without deleting.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const client = makeClient(factory, source, files);
      await client.open();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, errorResponse(403, "collection_suspended"));
      await client.saveCollection(COLLECTION_A);
      await client.waitForIdle();
      expect(await client.getState(COLLECTION_A)).toMatchObject({
        saved: true,
        visibility: "hidden",
        hiddenReason: "collection_suspended",
        readAvailable: false,
        dataReady: true,
        filesReady: false,
      });
    }

    // A file-level 404 keeps the copy and reports the missing file.
    {
      const factory = new IDBFactory();
      const source = new TestOfflineSnapshotSource();
      const files = new TestOfflineFileSource();
      const client = makeClient(factory, source, files);
      await client.open();
      source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
      files.enqueue(THUMBNAIL_ID, errorResponse(404, "file_unavailable"));
      await client.saveCollection(COLLECTION_A);
      await client.waitForIdle();
      expect(await client.getState(COLLECTION_A)).toMatchObject({
        saved: true,
        visibility: "visible",
        readAvailable: true,
        dataReady: true,
        filesReady: false,
        fileSyncError: "file_unavailable",
      });
    }
  });

  test("cancelFileSync stops a late response from committing a cleaned file", async () => {
    const factory = new IDBFactory();
    const source = new TestOfflineSnapshotSource();
    const files = new TestOfflineFileSource();
    const client = makeClient(factory, source, files);
    await client.open();

    const pending = deferred<Response>();
    source.enqueue(jsonResponse(makeSnapshot(COLLECTION_A, "snap_v1")));
    files.enqueue(THUMBNAIL_ID, () => pending.promise);
    await client.saveCollection(COLLECTION_A);
    await waitForCalls(files, 1);

    client.cancelFileSync(COLLECTION_A);
    pending.resolve(fileBytes("late"));
    await client.waitForIdle();

    expect(await client.getFile(COLLECTION_A, THUMBNAIL_ID)).toBeNull();
    expect(await client.getState(COLLECTION_A)).toMatchObject({
      filesSyncing: false,
      filesReady: false,
    });
  });
});
