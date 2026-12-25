import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test } from "vitest";
import { deferred, jsonResponse } from "../../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import {
  loadOfflineWriteExamples,
  offlineWriteResultFixture,
  writePreparedSnapshotFixture,
} from "../../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient, type OfflineSyncClientOptions } from "./client";
import type { OfflineSnapshotV1 } from "./types";
import type {
  OfflineCommandResult,
  OfflineOperationDraft,
  OfflineOutgoingFileInput,
  OfflineWriteSnapshot,
  StoredOfflineOperation,
  StoredOfflineOutgoingFile,
} from "./write-queue";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ENTITY_ID = examples.ids.itemDrill!;
const NEW_ENTITY_ID = examples.ids.newEntityKeys!;
const MISSING_ENTITY_ID = "99999999-9999-4999-8999-999999999999";
const ATTACHMENT_ID = examples.ids.fileOfflineNote!;
const COMMAND_UPDATE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6101";
const COMMAND_CREATE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6102";
const COMMAND_FILE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6103";
const COMMAND_DELETE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6104";
const COMMAND_MOVE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6105";
const COMMAND_BULK = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6106";
const COMMAND_MISSING = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6107";

const clients: OfflineSyncClient[] = [];

afterEach(() => {
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function snapshotFor(
  overrides: { membershipId?: string; stateRevision?: number; snapshotVersion?: string; entityName?: string } = {}
): OfflineWriteSnapshot {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.snapshotVersion = overrides.snapshotVersion ?? "snap_v1";
  if (overrides.stateRevision !== undefined) {
    snapshot.write = { ...snapshot.write!, stateRevision: overrides.stateRevision };
  }
  if (overrides.membershipId !== undefined) {
    snapshot.write = { ...snapshot.write!, membershipId: overrides.membershipId };
  }
  if (overrides.entityName !== undefined) {
    snapshot.entities.find(entity => entity.id === ENTITY_ID)!.name = overrides.entityName;
  }
  return snapshot;
}

function updateDraft(commandId: string, name = "Local drill"): OfflineOperationDraft {
  return {
    commandId,
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { name }, expected: { name: "Cordless drill" } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { name } },
  };
}

function createDraft(commandId: string): OfflineOperationDraft {
  const fixture = examples.commands.entityCreate as unknown as { payload: Record<string, unknown> };
  const snapshot = writePreparedSnapshotFixture();
  const localEntity = {
    ...snapshot.entities.find(entity => entity.id === ENTITY_ID)!,
    id: NEW_ENTITY_ID,
    name: "Hex keys",
    assetId: "",
  };
  delete localEntity.version;
  return {
    commandId,
    type: "entity.create",
    intent: structuredClone(fixture.payload),
    localEffect: { kind: "entity.create", entity: localEntity },
  };
}

function attachmentDraft(commandId: string): OfflineOperationDraft {
  const fixture = examples.commands.attachmentCreateFile as unknown as {
    command: { payload: Record<string, unknown> };
  };
  return {
    commandId,
    type: "attachment.createFile",
    intent: structuredClone(fixture.command.payload),
    localEffect: {
      kind: "attachment.createFile",
      entityId: ENTITY_ID,
      attachmentId: ATTACHMENT_ID,
      attachmentType: "attachment",
      title: "offline-note.txt",
      primary: false,
      mimeType: "text/plain",
      sizeBytes: 5,
    },
    outgoingFileIds: [ATTACHMENT_ID],
  };
}

function attachmentFile(): OfflineOutgoingFileInput {
  return {
    fileId: ATTACHMENT_ID,
    blob: new Blob(["hello"]),
    mimeType: "text/plain",
    sizeBytes: 5,
    kind: "original",
    title: "offline-note.txt",
  };
}

function deleteDraft(commandId: string): OfflineOperationDraft {
  const deletedId = examples.ids.locationAttic!;
  return {
    commandId,
    type: "entity.delete",
    intent: { entityId: deletedId, expectedVersion: "ver_old" },
    localEffect: { kind: "entity.delete", entityId: deletedId },
  };
}

function moveDraft(commandId: string): OfflineOperationDraft {
  return {
    commandId,
    type: "entity.move",
    intent: {
      entityId: ENTITY_ID,
      set: { parentId: null },
      expected: {
        parentId: examples.ids.locationAttic,
        locationId: null,
        entityTypeId: examples.ids.typeItem,
        syncChildEntityLocations: false,
      },
    },
    localEffect: { kind: "entity.move", entityId: ENTITY_ID, set: { parentId: null } },
  };
}

function bulkDraft(commandId: string): OfflineOperationDraft {
  return {
    commandId,
    batchId: "batch-1",
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { notes: "Bulk note" }, expected: { notes: "Battery is in the case" } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes: "Bulk note" } },
  };
}

function missingDraft(commandId: string): OfflineOperationDraft {
  return {
    commandId,
    type: "entity.update",
    intent: {
      entityId: MISSING_ENTITY_ID,
      scalars: { set: { name: "Gone" }, expected: { name: "Old" } },
    },
    localEffect: { kind: "entity.update", entityId: MISSING_ENTITY_ID, set: { name: "Gone" } },
  };
}

function makeClient(factory: IDBFactory, overrides: Partial<OfflineSyncClientOptions> = {}) {
  const snapshots = new TestOfflineSnapshotSource();
  const commands = new TestOfflineCommandSource();
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source: snapshots,
    commandSource: commands,
    indexedDB: factory,
    now: () => new Date("2026-12-21T12:00:00Z"),
    autoSync: false,
    ...overrides,
  });
  clients.push(client);
  return { client, snapshots, commands };
}

async function prepare(client: OfflineSyncClient, snapshots: TestOfflineSnapshotSource) {
  snapshots.enqueue(jsonResponse(snapshotFor()));
  const outcome = await client.saveCollection(COLLECTION_A);
  expect(outcome).toMatchObject({ kind: "confirmed", applied: true });
}

async function rawGetAll<T>(factory: IDBFactory, storeName: string): Promise<T[]> {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const request = factory.open("thingatlas-offline");
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
  try {
    if (!db.objectStoreNames.contains(storeName)) return [];
    return await new Promise<T[]>((resolve, reject) => {
      const tx = db.transaction(storeName, "readonly");
      const request = tx.objectStore(storeName).getAll();
      request.onsuccess = () => resolve(request.result as T[]);
      request.onerror = () => reject(request.error);
    });
  } finally {
    db.close();
  }
}

function conflictResult(commandId: string): OfflineCommandResult {
  const entity = writePreparedSnapshotFixture().entities.find(entry => entry.id === ENTITY_ID)!;
  return {
    ...offlineWriteResultFixture("entityUpdateNameConflict"),
    commandId,
    current: {
      entities: [{ ...entity, name: "Cordless drill 18 V", version: "ver_server_18" }],
    },
  };
}

function appliedUpdate(commandId: string, name: string): OfflineCommandResult {
  const result = offlineWriteResultFixture("entityUpdateNameApplied");
  result.commandId = commandId;
  result.records!.entities![0] = { ...result.records!.entities![0]!, name, version: "ver_applied" };
  return result;
}

describe("offline conflict resolution actions", () => {
  test("accepting the server state removes the local effect and writes authoritative conflict records", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);
    expect((await harness.client.saveOperation(COLLECTION_A, updateDraft(COMMAND_UPDATE, "Local drill"))).saved).toBe(
      true
    );

    harness.commands.enqueue(jsonResponse(conflictResult(COMMAND_UPDATE), 409));
    await harness.client.flushWrites(COLLECTION_A);
    expect((await harness.client.getLocalView(COLLECTION_A))?.operations[0]?.status).toBe("conflict");
    expect(
      (await harness.client.getLocalView(COLLECTION_A))?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)
        ?.name
    ).toBe("Local drill");

    const accepted = await harness.client.acceptServerState(COLLECTION_A, COMMAND_UPDATE);
    expect(accepted).toMatchObject({ applied: true, snapshotChanged: true, needsRefresh: false });
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations).toHaveLength(0);
    expect(view?.overlays).toHaveLength(0);
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(view?.confirmedSnapshot?.entities.find(entity => entity.id === ENTITY_ID)?.version).toBe("ver_server_18");
    expect(await harness.client.getQueueSummary()).toMatchObject({ totalOutstanding: 0, accepted: 0 });
    const copies = await rawGetAll<{ snapshot: OfflineSnapshotV1 }>(factory, "copies");
    expect(copies[0]!.snapshot.write?.stateRevision).toBe(43);
    expect(await rawGetAll(factory, "confirmedResults")).toHaveLength(1);

    // A later stale snapshot with a lower stateRevision must not roll back accepted server values.
    harness.snapshots.enqueue(jsonResponse(snapshotFor({ snapshotVersion: "snap_stale", stateRevision: 42 })));
    expect(await harness.client.refreshCollection(COLLECTION_A)).toMatchObject({ kind: "confirmed", applied: true });
    const staleView = await harness.client.getLocalView(COLLECTION_A);
    expect(staleView?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
  });

  test("counts unsubmitted operations in hidden copies for purge confirmations", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);
    await harness.client.saveOperation(COLLECTION_A, updateDraft(COMMAND_UPDATE, "Hidden edit"));
    harness.snapshots.enqueue(jsonResponse(examples.httpErrors.collectionSuspended, 403));
    expect(await harness.client.refreshCollection(COLLECTION_A)).toMatchObject({ kind: "temporary_refusal" });
    expect((await harness.client.getState(COLLECTION_A)).visibility).toBe("hidden");
    expect((await harness.client.getQueueSummary())?.totalOutstanding).toBe(0);
    expect(await harness.client.getUnsubmittedCount()).toBe(1);
    expect(await harness.client.getUnsubmittedCount(COLLECTION_A)).toBe(1);
    expect(await harness.client.getUnsubmittedCount("bbbbbbbb-bbbb-4bbb-9bbb-bbbbbbbbbbbb")).toBe(0);
  });

  test("resubmitting a conflict creates a new command from current server expectations", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);
    await harness.client.saveOperation(COLLECTION_A, updateDraft(COMMAND_UPDATE, "Local drill"));
    harness.commands.enqueue(jsonResponse(conflictResult(COMMAND_UPDATE), 409));
    await harness.client.flushWrites(COLLECTION_A);

    const resubmitted = await harness.client.resubmitOperation(COLLECTION_A, COMMAND_UPDATE, {
      name: "Fixed drill",
    });
    expect(resubmitted.saved).toBe(true);
    const newCommandId = resubmitted.operation!.commandId;
    expect(newCommandId).not.toBe(COMMAND_UPDATE);
    expect(resubmitted.operation).toMatchObject({
      type: "entity.update",
      status: "pending",
      dependsOn: [],
      intent: {
        entityId: ENTITY_ID,
        scalars: { set: { name: "Fixed drill" }, expected: { name: "Cordless drill 18 V" } },
      },
    });

    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.map(operation => operation.commandId)).toEqual([newCommandId]);
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Fixed drill");

    harness.commands.enqueue(jsonResponse(appliedUpdate(newCommandId, "Fixed drill")));
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope).toMatchObject({
      commandId: newCommandId,
      payload: {
        entityId: ENTITY_ID,
        scalars: { set: { name: "Fixed drill" }, expected: { name: "Cordless drill 18 V" } },
      },
    });
    expect(
      (await harness.client.getLocalView(COLLECTION_A))?.operations.find(
        operation => operation.commandId === newCommandId
      )?.status
    ).toBe("accepted");
  });
});

describe("offline membership transfer", () => {
  test("transfers only allowed old operations onto a fresh snapshot with new command IDs", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);

    const drafts: Array<OfflineOperationDraft> = [
      updateDraft(COMMAND_UPDATE, "Local drill"),
      createDraft(COMMAND_CREATE),
      attachmentDraft(COMMAND_FILE),
      deleteDraft(COMMAND_DELETE),
      moveDraft(COMMAND_MOVE),
      bulkDraft(COMMAND_BULK),
      missingDraft(COMMAND_MISSING),
    ];
    for (const draft of drafts) {
      const saved = await harness.client.saveOperation(
        COLLECTION_A,
        draft,
        draft.commandId === COMMAND_FILE ? [attachmentFile()] : []
      );
      expect(saved.saved, draft.commandId).toBe(true);
    }
    expect((await harness.client.getQueueSummary())?.totalOutstanding).toBe(7);

    const newSnapshot = snapshotFor({
      snapshotVersion: "snap_new_membership",
      stateRevision: 50,
      membershipId: "mem_new_membership",
      entityName: "Server drill",
    });
    harness.snapshots.enqueue(jsonResponse(newSnapshot));
    const refreshed = await harness.client.refreshCollection(COLLECTION_A);
    expect(refreshed).toMatchObject({ kind: "confirmed", applied: true });
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.every(operation => operation.status === "requires_review")).toBe(true);
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Local drill");

    // Accepting the server state of an old-membership operation is refused so its
    // conflict records cannot contaminate the fresh snapshot before transfer.
    expect(await harness.client.acceptServerState(COLLECTION_A, COMMAND_UPDATE)).toEqual({
      applied: false,
      reason: "write_basis_mismatch",
    });
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.some(operation => operation.commandId === COMMAND_UPDATE)).toBe(true);
    expect(view?.confirmedSnapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Server drill");

    // An uncertain old creation cannot be transferred without explicit reconciliation.
    const blocked = await harness.client.transferOperations(COLLECTION_A, [COMMAND_CREATE]);
    expect(blocked.transferred).toEqual([]);
    expect(blocked.failures).toEqual([{ commandId: COMMAND_CREATE, reason: "uncertain_creation" }]);

    const selected = [
      COMMAND_UPDATE,
      COMMAND_CREATE,
      COMMAND_FILE,
      COMMAND_DELETE,
      COMMAND_MOVE,
      COMMAND_BULK,
      COMMAND_MISSING,
    ];
    const result = await harness.client.transferOperations(COLLECTION_A, selected, [COMMAND_CREATE, COMMAND_FILE]);
    expect(result.transferred).toHaveLength(3);
    expect(result.failures).toEqual(
      expect.arrayContaining([
        { commandId: COMMAND_DELETE, reason: "unsupported_operation" },
        { commandId: COMMAND_MOVE, reason: "unsupported_operation" },
        { commandId: COMMAND_BULK, reason: "unsupported_operation" },
        { commandId: COMMAND_MISSING, reason: "target_missing" },
      ])
    );
    expect(result.transferred).not.toContain(COMMAND_UPDATE);
    expect(result.transferred).not.toContain(COMMAND_CREATE);
    expect(result.transferred).not.toContain(COMMAND_FILE);

    const allQueue = await rawGetAll<StoredOfflineOperation>(factory, "queue");
    const newOps = allQueue.filter(operation => operation.membershipId === "mem_new_membership");
    expect(newOps).toHaveLength(3);
    expect(newOps.map(operation => operation.commandId).sort()).toEqual([...result.transferred].sort());
    expect(newOps.every(operation => operation.status === "pending" && operation.batchId === null)).toBe(true);
    const transferredUpdate = newOps.find(operation => operation.type === "entity.update")!;
    expect(transferredUpdate.intent).toMatchObject({
      entityId: ENTITY_ID,
      scalars: { set: { name: "Local drill" }, expected: { name: "Server drill" } },
    });
    expect(transferredUpdate.localEffect.set).toEqual({ name: "Local drill" });
    const transferredCreate = newOps.find(operation => operation.type === "entity.create")!;
    expect(transferredCreate.intent).toMatchObject({ entityId: NEW_ENTITY_ID });
    const transferredFile = newOps.find(operation => operation.type === "attachment.createFile")!;
    expect(transferredFile.outgoingFileIds).toEqual([ATTACHMENT_ID]);

    const outgoing = await rawGetAll<StoredOfflineOutgoingFile>(factory, "outgoingFiles");
    expect(outgoing).toHaveLength(1);
    expect(outgoing[0]).toMatchObject({
      commandId: transferredFile.commandId,
      fileId: ATTACHMENT_ID,
      sizeBytes: 5,
    });
    expect(await outgoing[0]!.blob.text()).toBe("hello");

    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Local drill");
    expect(view?.snapshot?.entities.some(entity => entity.id === NEW_ENTITY_ID)).toBe(true);
    expect(view?.operations.map(operation => operation.commandId)).not.toContain(COMMAND_UPDATE);
    expect(view?.operations.map(operation => operation.commandId)).not.toContain(COMMAND_CREATE);
    expect(view?.operations.map(operation => operation.commandId)).not.toContain(COMMAND_FILE);
    expect(view?.operations.map(operation => operation.commandId)).toContain(COMMAND_DELETE);
  });

  test("transfer is refused when the fresh snapshot is not write-prepared or the queue is empty", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);
    expect(await harness.client.transferOperations(COLLECTION_A, [])).toEqual({ transferred: [], failures: [] });

    const readOnly = snapshotFor({ snapshotVersion: "snap_read_only", stateRevision: 50 });
    delete (readOnly as unknown as Record<string, unknown>).write;
    harness.snapshots.enqueue(jsonResponse(readOnly));
    await harness.client.refreshCollection(COLLECTION_A);
    const result = await harness.client.transferOperations(COLLECTION_A, [COMMAND_UPDATE]);
    expect(result.transferred).toEqual([]);
    expect(result.failures[0]).toMatchObject({ commandId: COMMAND_UPDATE, reason: "not_write_prepared" });
  });
});

describe("offline sign-out purge during queued work", () => {
  test("logout aborts an in-flight command, clears the queue and ignores the late response", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepare(harness.client, harness.snapshots);
    await harness.client.saveOperation(COLLECTION_A, updateDraft(COMMAND_UPDATE, "Local drill"));
    const response = deferred<Response>();
    let aborted = false;
    harness.commands.enqueue((_collectionId, _envelope, _file, options) => {
      options?.signal?.addEventListener("abort", () => {
        aborted = true;
      });
      return response.promise;
    });
    const flushing = harness.client.flushWrites(COLLECTION_A);
    for (let attempt = 0; attempt < 100 && harness.commands.calls.length === 0; attempt += 1) {
      await new Promise(resolve => setTimeout(resolve, 0));
    }
    expect(harness.commands.calls).toHaveLength(1);

    await harness.client.logout();
    expect(aborted).toBe(true);
    expect(await rawGetAll(factory, "copies")).toHaveLength(0);
    expect(await rawGetAll(factory, "queue")).toHaveLength(0);
    expect(await rawGetAll(factory, "overlays")).toHaveLength(0);

    response.resolve(jsonResponse(appliedUpdate(COMMAND_UPDATE, "Late server value")));
    await flushing;
    expect(await rawGetAll(factory, "queue")).toHaveLength(0);
    expect(await harness.client.getLocalView(COLLECTION_A)).toBeNull();
    expect(await harness.client.getQueueSummary()).toBeNull();
  });
});
