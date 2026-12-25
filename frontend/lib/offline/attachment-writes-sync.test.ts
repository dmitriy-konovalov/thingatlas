import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test } from "vitest";
import { deferred, errorResponse, jsonResponse } from "../../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient, type OfflineSyncClientOptions } from "./client";
import type {
  OfflineCommandResult,
  OfflineOperationDraft,
  OfflineOutgoingFileInput,
  OfflineWriteEntity,
  OfflineWriteSnapshot,
} from "./write-queue";
import {
  attachmentOutgoingFileInput,
  buildAttachmentCreateFileDraft,
  buildAttachmentCreateLinkDraft,
  sha256Hex,
} from "./attachment-writes";
import { buildEntityCreateDraft } from "./entity-forms";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ENTITY_ID = examples.ids.itemDrill!;
const FILE_ID = examples.ids.fileOfflineNote!;
const NEW_ENTITY_ID = examples.ids.newEntityKeys!;
const COMMAND_UPDATE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6201";
const COMMAND_ENTITY_CREATE = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6202";
const COMMAND_ATTACHMENT = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6203";
const COMMAND_LINK = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6204";
const COMMAND_REJECTED = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6205";

const clients: OfflineSyncClient[] = [];

afterEach(() => {
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function snapshotFor(snapshotVersion = "snap_v1", stateRevision = 42): OfflineWriteSnapshot {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.collectionId = COLLECTION_A;
  snapshot.collection.id = COLLECTION_A;
  snapshot.snapshotVersion = snapshotVersion;
  snapshot.write = { ...snapshot.write!, stateRevision };
  return snapshot;
}

function makeClient(
  factory: IDBFactory,
  overrides: Partial<OfflineSyncClientOptions> = {}
): {
  client: OfflineSyncClient;
  snapshots: TestOfflineSnapshotSource;
  commands: TestOfflineCommandSource;
} {
  const snapshots = new TestOfflineSnapshotSource();
  const commands = new TestOfflineCommandSource();
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source: snapshots,
    commandSource: commands,
    indexedDB: factory,
    now: () => new Date("2026-12-21T12:00:00Z"),
    ...overrides,
  });
  clients.push(client);
  return { client, snapshots, commands };
}

async function prepare(
  harness: ReturnType<typeof makeClient>,
  snapshot: OfflineWriteSnapshot = snapshotFor()
): Promise<void> {
  harness.snapshots.enqueue(jsonResponse(snapshot));
  const outcome = await harness.client.saveCollection(COLLECTION_A);
  expect(outcome).toMatchObject({ kind: "confirmed", applied: true });
  await harness.client.waitForIdle();
}

async function waitUntil(predicate: () => boolean | Promise<boolean>, label: string): Promise<void> {
  for (let attempt = 0; attempt < 300; attempt += 1) {
    if (await predicate()) {
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 0));
  }
  throw new Error(`timed out waiting for ${label}`);
}

function updatedEntityResult(
  base: OfflineWriteSnapshot,
  commandId: string,
  attachments: OfflineWriteEntity["attachments"],
  stateRevision = 43
): OfflineCommandResult {
  const entity = structuredClone(base.entities.find(entry => entry.id === ENTITY_ID)!);
  entity.attachments = attachments;
  entity.version = "ver_updated";
  return {
    contractVersion: 1,
    commandId,
    status: "applied",
    stateRevision,
    instanceEpoch: base.write!.instanceEpoch,
    membershipId: base.write!.membershipId,
    records: { entities: [entity], tags: [], entityTypes: [], templates: [], maintenanceEntries: [] },
    removed: { entities: [], tags: [], entityTypes: [], templates: [], maintenanceEntries: [], attachments: [] },
  };
}

function newEntityResult(
  base: OfflineWriteSnapshot,
  commandId: string,
  entity: OfflineWriteEntity,
  stateRevision = 43
): OfflineCommandResult {
  return {
    contractVersion: 1,
    commandId,
    status: "applied",
    stateRevision,
    instanceEpoch: base.write!.instanceEpoch,
    membershipId: base.write!.membershipId,
    records: { entities: [entity], tags: [], entityTypes: [], templates: [], maintenanceEntries: [] },
    removed: { entities: [], tags: [], entityTypes: [], templates: [], maintenanceEntries: [], attachments: [] },
  };
}

async function attachmentDraftWithFile(
  commandId: string,
  entityId = ENTITY_ID,
  dependsOn: string[] = []
): Promise<{ draft: OfflineOperationDraft; outgoing: OfflineOutgoingFileInput }> {
  const blob = new Blob(["hello"], { type: "text/plain" });
  const sha256 = await sha256Hex(blob);
  const draft = buildAttachmentCreateFileDraft(
    {
      entityId,
      attachmentId: FILE_ID,
      attachmentType: "attachment",
      title: "offline-note.txt",
      primary: false,
      mimeType: "text/plain",
      sizeBytes: blob.size,
      sha256,
    },
    { commandId, dependsOn }
  );
  return { draft, outgoing: attachmentOutgoingFileInput(draft, blob, "text/plain") };
}

describe("offline local attachments", () => {
  test("local outgoing file is previewable offline, survives snapshot update, is promoted on acceptance and deleted on final refusal", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    const initial = snapshotFor();
    await prepare(harness, initial);

    const { draft, outgoing } = await attachmentDraftWithFile(COMMAND_ATTACHMENT);
    const saved = await harness.client.saveOperation(COLLECTION_A, draft, [outgoing]);
    expect(saved.saved).toBe(true);

    // Local preview works before the upload reaches the server.
    const localFile = await harness.client.getFile(COLLECTION_A, FILE_ID);
    expect(localFile?.outgoing).toBe(true);
    expect(await localFile?.blob.text()).toBe("hello");
    expect(await harness.client.listAvailableFileIds(COLLECTION_A)).toContain(FILE_ID);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.some(a => a.id === FILE_ID)
    ).toBe(true);

    // A newer snapshot must not delete the outgoing file still needed by the queue.
    const newer = snapshotFor("snap_v2", 45);
    harness.snapshots.enqueue(jsonResponse(newer));
    await harness.client.refreshCollection(COLLECTION_A);
    expect(await (await harness.client.getFile(COLLECTION_A, FILE_ID))?.blob.text()).toBe("hello");
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)?.status).toBe("pending");
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.some(a => a.id === FILE_ID)
    ).toBe(true);

    harness.commands.enqueue(
      jsonResponse(
        updatedEntityResult(
          newer,
          COMMAND_ATTACHMENT,
          [
            ...newer.entities.find(entry => entry.id === ENTITY_ID)!.attachments,
            {
              id: FILE_ID,
              version: "ver_file",
              kind: "original",
              type: "attachment",
              primary: false,
              title: "offline-note.txt",
              mimeType: "text/plain",
              sizeBytes: 5,
              externalLink: false,
              url: null,
            },
          ],
          46
        )
      )
    );
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls[0]?.file).not.toBeNull();
    expect(await harness.commands.calls[0]?.file?.text()).toBe("hello");

    // Accepted upload keeps the local bytes as a committed file and marks it confirmed.
    const promoted = await harness.client.getFile(COLLECTION_A, FILE_ID);
    expect(promoted).not.toBeNull();
    expect(promoted?.outgoing).toBeUndefined();
    expect(await promoted?.blob.text()).toBe("hello");
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)?.status).toBe("accepted");
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.find(a => a.id === FILE_ID)?.version
    ).toBe("ver_file");

    // A confirmed final access loss removes the attachment, its local effect and the local copy together.
    harness.commands.enqueue(errorResponse(403, "collection_access_lost"));
    const updateDraft: OfflineOperationDraft = {
      commandId: COMMAND_UPDATE,
      type: "entity.update",
      intent: {
        entityId: ENTITY_ID,
        scalars: { set: { notes: "local" }, expected: { notes: "Battery is in the case" } },
      },
      localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes: "local" } },
    };
    expect((await harness.client.saveOperation(COLLECTION_A, updateDraft)).saved).toBe(true);
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view).toMatchObject({ saved: false, visible: false, snapshot: null, operations: [], overlays: [] });
    expect(await harness.client.getFile(COLLECTION_A, FILE_ID)).toBeNull();
    expect(await harness.client.listAvailableFileIds(COLLECTION_A)).toEqual([]);
  });

  test("upload waits for the created entity but independent operations and collections still send", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    const snapshot = snapshotFor();
    await prepare(harness, snapshot);

    const localEntity = buildEntityCreateDraft(
      {
        entityId: NEW_ENTITY_ID,
        entityTypeId: examples.ids.typeItem!,
        parentId: examples.ids.locationAttic!,
        name: "Local box",
        description: "",
        notes: "",
        quantity: 1,
      },
      { commandId: COMMAND_ENTITY_CREATE }
    );
    expect((await harness.client.saveOperation(COLLECTION_A, localEntity)).saved).toBe(true);
    const { draft: fileDraft, outgoing } = await attachmentDraftWithFile(COMMAND_ATTACHMENT, NEW_ENTITY_ID, [
      COMMAND_ENTITY_CREATE,
    ]);
    expect((await harness.client.saveOperation(COLLECTION_A, fileDraft, [outgoing])).saved).toBe(true);

    const updateDraft: OfflineOperationDraft = {
      commandId: COMMAND_UPDATE,
      type: "entity.update",
      intent: {
        entityId: ENTITY_ID,
        scalars: { set: { notes: "independent" }, expected: { notes: "Battery is in the case" } },
      },
      localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes: "independent" } },
    };
    expect((await harness.client.saveOperation(COLLECTION_A, updateDraft)).saved).toBe(true);

    const entityCreateGate = deferred<Response>();
    let updateCalls = 0;
    let uploadCalls = 0;
    const responder = (_collectionId: string, envelope: { commandId: string }) => {
      if (envelope.commandId === COMMAND_ENTITY_CREATE) {
        return entityCreateGate.promise;
      }
      if (envelope.commandId === COMMAND_UPDATE) {
        updateCalls += 1;
        const result = updatedEntityResult(
          snapshot,
          COMMAND_UPDATE,
          snapshot.entities.find(e => e.id === ENTITY_ID)!.attachments,
          43
        );
        result.records!.entities![0]!.notes = "independent";
        return jsonResponse(result);
      }
      if (envelope.commandId === COMMAND_ATTACHMENT) {
        uploadCalls += 1;
        return jsonResponse({ unexpected: true }, 500);
      }
      throw new Error(`unexpected ${envelope.commandId}`);
    };
    for (let index = 0; index < 6; index += 1) {
      harness.commands.enqueue(responder);
    }

    const flush = harness.client.flushWrites(COLLECTION_A);
    await waitUntil(async () => {
      const view = await harness.client.getLocalView(COLLECTION_A);
      return view?.operations.find(op => op.commandId === COMMAND_UPDATE)?.status === "accepted";
    }, "independent update accepted while entity create hangs");
    expect(updateCalls).toBe(1);
    expect(uploadCalls).toBe(0);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)).toMatchObject({
      status: "paused",
      lastError: { code: "dependency_blocked", reason: COMMAND_ENTITY_CREATE },
    });

    // The outgoing file is still available locally while waiting.
    expect(await (await harness.client.getFile(COLLECTION_A, FILE_ID))?.blob.text()).toBe("hello");

    const serverEntity = structuredClone(
      snapshot.entities.find(entry => entry.id === ENTITY_ID)!
    ) as OfflineWriteEntity;
    serverEntity.id = NEW_ENTITY_ID;
    serverEntity.name = "Local box";
    serverEntity.version = "ver_new_entity";
    serverEntity.attachments = [];
    serverEntity.fields = [];
    serverEntity.tagIds = [];
    entityCreateGate.resolve(jsonResponse(newEntityResult(snapshot, COMMAND_ENTITY_CREATE, serverEntity, 44)));
    await flush;
    await waitUntil(async () => {
      const current = await harness.client.getLocalView(COLLECTION_A);
      return current?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)?.status !== "pending";
    }, "attachment attempt after entity confirmation");
    expect(uploadCalls).toBe(1);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)?.status).toBe("paused");
  });

  test("a lost upload response retries the same command ID and bytes and creates one accepted result", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false, retryBaseDelayMs: 60_000, retryMaxDelayMs: 60_000 });
    await harness.client.open();
    const snapshot = snapshotFor();
    await prepare(harness, snapshot);
    const { draft, outgoing } = await attachmentDraftWithFile(COMMAND_ATTACHMENT);
    expect((await harness.client.saveOperation(COLLECTION_A, draft, [outgoing])).saved).toBe(true);

    const applied = updatedEntityResult(
      snapshot,
      COMMAND_ATTACHMENT,
      [
        ...snapshot.entities.find(entry => entry.id === ENTITY_ID)!.attachments,
        {
          id: FILE_ID,
          version: "ver_file",
          kind: "original",
          type: "attachment",
          primary: false,
          title: "offline-note.txt",
          mimeType: "text/plain",
          sizeBytes: 5,
          externalLink: false,
          url: null,
        },
      ],
      43
    );
    harness.commands.enqueueNetworkError();
    harness.commands.enqueue(jsonResponse(applied));
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(1);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({ status: "paused", lastError: { code: "network_error" } });
    expect(await (await harness.client.getFile(COLLECTION_A, FILE_ID))?.blob.text()).toBe("hello");

    await harness.client.retryOperation(COLLECTION_A, COMMAND_ATTACHMENT);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope.commandId).toBe(COMMAND_ATTACHMENT);
    expect(JSON.stringify(harness.commands.calls[1]!.envelope)).toBe(
      JSON.stringify(harness.commands.calls[0]!.envelope)
    );
    expect(await harness.commands.calls[1]!.file?.text()).toBe("hello");
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.counts).toMatchObject({ accepted: 1, totalOutstanding: 0 });
  });

  test("a rejected 413 upload stays explicit with its outgoing file and can be discarded", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepare(harness);
    const { draft, outgoing } = await attachmentDraftWithFile(COMMAND_REJECTED);
    expect((await harness.client.saveOperation(COLLECTION_A, draft, [outgoing])).saved).toBe(true);
    harness.commands.enqueue(errorResponse(413, "invalid_request"));
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();

    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "conflict",
      lastError: { code: "invalid_request", reason: "upload_too_large" },
      result: { status: "rejected", code: "invalid_request", reason: "upload_too_large" },
    });
    expect(await (await harness.client.getFile(COLLECTION_A, FILE_ID))?.blob.text()).toBe("hello");
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.some(a => a.id === FILE_ID)
    ).toBe(true);

    expect(await harness.client.discardOperation(COLLECTION_A, COMMAND_REJECTED)).toEqual({ discarded: true });
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations).toEqual([]);
    expect(await harness.client.getFile(COLLECTION_A, FILE_ID)).toBeNull();
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.some(a => a.id === FILE_ID)
    ).toBe(false);
  });

  test("external link commands stay metadata only without outgoing files", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepare(harness);
    const draft = buildAttachmentCreateLinkDraft(
      {
        entityId: ENTITY_ID,
        attachmentId: FILE_ID,
        externalId: "https://example.com/manual.pdf",
        title: "Manual",
        attachmentType: "manual",
      },
      { commandId: COMMAND_LINK }
    );
    expect(draft.outgoingFileIds).toBeUndefined();
    expect((await harness.client.saveOperation(COLLECTION_A, draft)).saved).toBe(true);
    harness.commands.enqueue(
      jsonResponse(
        updatedEntityResult(
          snapshotFor(),
          COMMAND_LINK,
          [
            ...snapshotFor().entities.find(entry => entry.id === ENTITY_ID)!.attachments,
            {
              id: FILE_ID,
              version: "ver_link",
              kind: "original",
              type: "manual",
              primary: false,
              title: "Manual",
              mimeType: "link/url",
              sizeBytes: 0,
              externalLink: true,
              url: "https://example.com/manual.pdf",
            },
          ],
          43
        )
      )
    );
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls[0]!.file).toBeNull();
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(
      view?.snapshot?.entities.find(entry => entry.id === ENTITY_ID)?.attachments.find(a => a.id === FILE_ID)
        ?.externalLink
    ).toBe(true);
    expect(await harness.client.getFile(COLLECTION_A, FILE_ID)).toBeNull();
  });
});
