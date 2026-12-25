import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test } from "vitest";
import { jsonResponse } from "../../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import { loadOfflineWriteExamples, offlineWriteResultFixture } from "../../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient, type OfflineSyncClientOptions } from "./client";
import { createOfflineCollectionReader } from "./collection-reader";
import {
  NIL_UUID,
  buildEntityTypeCreateDraft,
  buildEntityTypeDeleteDraft,
  buildTagCreateDraft,
  buildTagDeleteDraft,
  buildTagUpdateDraft,
} from "./reference-forms";
import type { OfflineSnapshotV1 } from "./types";
import type { OfflineCommandEnvelope, OfflineCommandResult, OfflineOperationDraft } from "./write-queue";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ENTITY_ID = examples.ids.itemDrill!;
const TAG_TOOLS = examples.ids.tagTools!;
const TYPE_ITEM = examples.ids.typeItem!;

const clients: OfflineSyncClient[] = [];

afterEach(() => {
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function emptyRemoved() {
  return {
    entities: [],
    tags: [],
    entityTypes: [],
    templates: [],
    maintenanceEntries: [],
    attachments: [],
  };
}

function resultFor(
  envelope: OfflineCommandEnvelope,
  status: "applied" | "conflict",
  stateRevision: number,
  overrides: Partial<OfflineCommandResult> = {}
): OfflineCommandResult {
  const base: OfflineCommandResult = {
    contractVersion: 1,
    commandId: envelope.commandId,
    batchId: null,
    status,
    stateRevision,
    instanceEpoch: envelope.instanceEpoch,
    membershipId: envelope.membershipId,
    acceptedAt: "2026-12-21T12:05:10Z",
    replayWindowEndsAt: "2027-01-20T12:05:10Z",
    records: {
      entities: [],
      tags: [],
      entityTypes: [],
      templates: [],
      maintenanceEntries: [],
    },
    removed: emptyRemoved(),
  };
  return { ...base, ...overrides };
}

function tagRecordFromPayload(envelope: OfflineCommandEnvelope, version = "ver_tag_new") {
  const payload = envelope.payload;
  return {
    id: payload.tagId as string,
    version,
    parentId: typeof payload.parentId === "string" && payload.parentId ? payload.parentId : NIL_UUID,
    name: payload.name as string,
    description: payload.description as string,
    color: payload.color as string,
    icon: payload.icon as string,
  };
}

function makeClient(
  factory: IDBFactory,
  overrides: Partial<OfflineSyncClientOptions> = {},
  parts: {
    snapshots?: TestOfflineSnapshotSource;
    commands?: TestOfflineCommandSource;
  } = {}
) {
  const snapshots = parts.snapshots ?? new TestOfflineSnapshotSource();
  const commands = parts.commands ?? new TestOfflineCommandSource();
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source: snapshots,
    commandSource: commands,
    indexedDB: factory,
    autoSync: false,
    now: () => new Date("2026-12-21T12:00:00Z"),
    ...overrides,
  });
  clients.push(client);
  return { client, snapshots, commands };
}

async function prepareCollection(
  harness: ReturnType<typeof makeClient>,
  snapshot: OfflineSnapshotV1 = examples.snapshot,
  collectionId = COLLECTION_A
) {
  const prepared = structuredClone(snapshot);
  prepared.collectionId = collectionId;
  prepared.collection.id = collectionId;
  harness.snapshots.enqueue(jsonResponse(prepared));
  const outcome = await harness.client.saveCollection(collectionId);
  expect(outcome).toMatchObject({ kind: "confirmed", applied: true });
  await harness.client.waitForIdle();
}

async function waitUntil(predicate: () => boolean | Promise<boolean>, label = "condition"): Promise<void> {
  for (let attempt = 0; attempt < 300; attempt += 1) {
    if (await predicate()) {
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 1));
  }
  throw new Error(`timed out waiting for ${label}`);
}

function serverResponder(collectionId: string, envelope: OfflineCommandEnvelope): Response {
  if (envelope.type === "tag.create") {
    return jsonResponse(
      resultFor(envelope, "applied", 43, {
        records: {
          tags: [tagRecordFromPayload(envelope)],
          entities: [],
          entityTypes: [],
          templates: [],
          maintenanceEntries: [],
        },
      })
    );
  }
  if (envelope.type === "tag.update") {
    const fixture = offlineWriteResultFixture("tagUpdateAppliedForReplay");
    fixture.commandId = envelope.commandId;
    fixture.stateRevision = 44;
    return jsonResponse(fixture);
  }
  if (envelope.type === "tag.delete") {
    const tagId = envelope.payload.tagId as string;
    return jsonResponse(
      resultFor(envelope, "applied", 45, {
        removed: { ...emptyRemoved(), tags: [tagId] },
      })
    );
  }
  if (envelope.type === "entityType.create") {
    const payload = envelope.payload;
    return jsonResponse(
      resultFor(envelope, "applied", 44, {
        records: {
          entities: [],
          tags: [],
          entityTypes: [
            {
              id: payload.entityTypeId as string,
              version: "ver_type_new",
              name: payload.name as string,
              description: "",
              isLocation: Boolean(payload.isLocation),
              icon: payload.icon as string,
              defaultTemplateId: (payload.defaultTemplateId as string | null) ?? null,
            },
          ],
          templates: [],
          maintenanceEntries: [],
        },
      })
    );
  }
  if (envelope.type === "entityType.delete") {
    const fixture = offlineWriteResultFixture("entityTypeDeleteInUseConflict");
    fixture.commandId = envelope.commandId;
    return jsonResponse(fixture, 409);
  }
  if (envelope.type === "entity.update") {
    const payload = envelope.payload;
    const addedTags = ((payload.tags as { add?: string[] } | undefined)?.add ?? []) as string[];
    const entity = structuredClone(examples.snapshot.entities.find(item => item.id === ENTITY_ID)!);
    entity.tagIds = [...new Set([...entity.tagIds, ...addedTags])];
    entity.version = "ver_entity_updated";
    return jsonResponse(
      resultFor(envelope, "applied", 44, {
        records: {
          entities: [entity],
          tags: [],
          entityTypes: [],
          templates: [],
          maintenanceEntries: [],
        },
      })
    );
  }
  return jsonResponse({ error: "unexpected command", code: "invalid_request" }, 409);
}

function enqueueServer(commands: TestOfflineCommandSource, times = 12): void {
  for (let index = 0; index < times; index += 1) {
    commands.enqueue((collectionId, envelope) => serverResponder(collectionId, envelope));
  }
}

describe("tag and entity type offline writes", () => {
  test("persist locally across restart, power local search/filter and send reference before dependent item", async () => {
    const factory = new IDBFactory();
    const seeder = makeClient(factory);
    await seeder.client.open();
    await prepareCollection(seeder);

    const tagId = "29000000-0000-4000-8000-000000000001";
    const tagCommandId = "29000000-0000-4000-8000-000000000010";
    const typeId = "29000000-0000-4000-8000-000000000002";
    const typeCommandId = "29000000-0000-4000-8000-000000000020";
    const itemCommandId = "29000000-0000-4000-8000-000000000030";

    const tagDraft = buildTagCreateDraft({
      tagId,
      commandId: tagCommandId,
      name: "Roof",
      description: "Roof gear",
      color: "#123456",
      icon: "home",
      parentId: NIL_UUID,
    });
    expect((await seeder.client.saveOperation(COLLECTION_A, tagDraft)).saved).toBe(true);

    const typeDraft = buildEntityTypeCreateDraft({
      entityTypeId: typeId,
      commandId: typeCommandId,
      name: "Gadget",
      isLocation: false,
      icon: "wrench",
      defaultTemplateId: null,
    });
    expect((await seeder.client.saveOperation(COLLECTION_A, typeDraft)).saved).toBe(true);

    const itemDraft: OfflineOperationDraft = {
      commandId: itemCommandId,
      type: "entity.update",
      intent: {
        entityId: ENTITY_ID,
        tags: { add: [tagId], remove: [] },
      },
      localEffect: {
        kind: "entity.update",
        entityId: ENTITY_ID,
        tags: { add: [tagId], remove: [] },
      },
      dependsOn: [tagCommandId],
    };
    expect((await seeder.client.saveOperation(COLLECTION_A, itemDraft)).saved).toBe(true);

    const firstView = await seeder.client.getLocalView(COLLECTION_A);
    expect(firstView?.snapshot?.tags.find(tag => tag.id === tagId)).toMatchObject({ name: "Roof" });
    expect(firstView?.snapshot?.entityTypes.find(type => type.id === typeId)).toMatchObject({ name: "Gadget" });
    expect(firstView?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.tagIds).toContain(tagId);
    expect(seeder.commands.calls).toHaveLength(0);

    // Simulate an app restart: a new client reads the same IndexedDB without
    // downloading a snapshot again. Local tag/type and overlay effects persist.
    seeder.client.close();
    const restarted = makeClient(factory);
    await restarted.client.open();
    restarted.client.setActiveCollection(COLLECTION_A);
    const restartedView = await restarted.client.getLocalView(COLLECTION_A);
    expect(restartedView?.snapshot?.tags.find(tag => tag.id === tagId)).toMatchObject({ name: "Roof" });
    expect(restartedView?.snapshot?.entityTypes.find(type => type.id === typeId)).toMatchObject({ name: "Gadget" });
    expect(restartedView?.operations.map(operation => operation.status)).toEqual(["pending", "pending", "pending"]);

    // Search and filters see the local tag/type changes immediately.
    const reader = createOfflineCollectionReader(restartedView!.snapshot as unknown as OfflineSnapshotV1);
    expect(reader.getTags().some(tag => tag.id === tagId && tag.name === "Roof")).toBe(true);
    expect(reader.getEntityTypes().some(type => type.id === typeId && type.name === "Gadget")).toBe(true);
    expect(reader.listEntities({ q: "Roof" }).items.map(item => item.id)).toContain(ENTITY_ID);
    expect(reader.listEntities({ tags: [tagId] }).items.map(item => item.id)).toContain(ENTITY_ID);
    expect(reader.listEntities({ entityTypeIds: [typeId] }).total).toBe(0);

    // Reconnect: the reference creation is accepted before the dependent item.
    enqueueServer(restarted.commands);
    await restarted.client.flushWrites(COLLECTION_A);
    await waitUntil(async () => {
      const view = await restarted.client.getLocalView(COLLECTION_A);
      return view?.operations.every(operation => operation.status === "accepted") ?? false;
    }, "all operations accepted");
    const sentTypes = restarted.commands.calls.map(call => call.envelope.type);
    expect(sentTypes).toContain("tag.create");
    expect(sentTypes).toContain("entityType.create");
    expect(sentTypes).toContain("entity.update");
    const tagIndex = restarted.commands.calls.findIndex(call => call.envelope.commandId === tagCommandId);
    const entityIndex = restarted.commands.calls.findIndex(call => call.envelope.commandId === itemCommandId);
    expect(tagIndex).toBeGreaterThanOrEqual(0);
    expect(entityIndex).toBeGreaterThan(tagIndex);
    expect(restarted.commands.calls[entityIndex]!.envelope.payload.tags).toEqual({ add: [tagId], remove: [] });

    const finalView = await restarted.client.getLocalView(COLLECTION_A);
    expect(finalView?.snapshot?.tags.find(tag => tag.id === tagId)?.name).toBe("Roof");
    expect(finalView?.snapshot?.entityTypes.find(type => type.id === typeId)?.name).toBe("Gadget");
    expect(finalView?.operations.every(operation => operation.status === "accepted")).toBe(true);
  });

  test("queues update and delete with version bind and keeps type delete conflict local", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory);
    const commands = harness.commands;
    await harness.client.open();
    await prepareCollection(harness);

    const updateCommandId = "2a000000-0000-4000-8000-000000000001";
    const updateDraft = buildTagUpdateDraft({
      tagId: TAG_TOOLS,
      commandId: updateCommandId,
      current: {
        id: TAG_TOOLS,
        parentId: NIL_UUID,
        name: "Tools",
        description: "",
        color: "",
        icon: "",
      },
      values: { description: "Hand tools" },
    });
    expect(updateDraft).not.toBeNull();
    expect((await harness.client.saveOperation(COLLECTION_A, updateDraft!)).saved).toBe(true);

    const childTagId = "2a000000-0000-4000-8000-000000000004";
    const childDraft = buildTagCreateDraft(
      {
        tagId: childTagId,
        commandId: "2a000000-0000-4000-8000-000000000005",
        name: "Child tag",
        description: "",
        color: "",
        icon: "",
        parentId: TAG_TOOLS,
      },
      (await harness.client.getLocalView(COLLECTION_A))!.operations
    );
    expect((await harness.client.saveOperation(COLLECTION_A, childDraft)).saved).toBe(true);

    const deleteCommandId = "2a000000-0000-4000-8000-000000000002";
    const currentTag = (await harness.client.getLocalView(COLLECTION_A))!.snapshot!.tags.find(
      tag => tag.id === TAG_TOOLS
    )!;
    const deleteDraft = buildTagDeleteDraft({
      tagId: TAG_TOOLS,
      commandId: deleteCommandId,
      current: {
        id: currentTag.id,
        parentId: currentTag.parentId,
        name: currentTag.name,
        description: currentTag.description,
        color: currentTag.color,
        icon: currentTag.icon,
        version: currentTag.version,
      },
      operations: (await harness.client.getLocalView(COLLECTION_A))!.operations,
    });
    expect(deleteDraft).not.toBeNull();
    expect((await harness.client.saveOperation(COLLECTION_A, deleteDraft!)).saved).toBe(true);

    const typeDeleteCommandId = "2a000000-0000-4000-8000-000000000003";
    const type = (await harness.client.getLocalView(COLLECTION_A))!.snapshot!.entityTypes.find(
      entry => entry.id === TYPE_ITEM
    )!;
    const typeDelete = buildEntityTypeDeleteDraft({
      entityTypeId: TYPE_ITEM,
      commandId: typeDeleteCommandId,
      current: {
        id: type.id,
        name: type.name,
        description: type.description,
        isLocation: type.isLocation,
        icon: type.icon,
        defaultTemplateId: type.defaultTemplateId,
        version: type.version,
      },
    });
    expect(typeDelete).not.toBeNull();
    expect((await harness.client.saveOperation(COLLECTION_A, typeDelete!)).saved).toBe(true);

    const localView = await harness.client.getLocalView(COLLECTION_A);
    expect(localView?.snapshot?.tags.some(tag => tag.id === TAG_TOOLS)).toBe(false);
    expect(localView?.snapshot?.tags.find(tag => tag.id === childTagId)?.parentId).toBe(NIL_UUID);
    expect(localView?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.tagIds).not.toContain(TAG_TOOLS);
    // The type delete is still visible locally until the server resolves it.
    expect(localView?.snapshot?.entityTypes.some(entry => entry.id === TYPE_ITEM)).toBe(false);

    enqueueServer(commands);
    await harness.client.flushWrites(COLLECTION_A);
    await waitUntil(async () => {
      const view = await harness.client.getLocalView(COLLECTION_A);
      if (!view) return false;
      const tagDelete = view.operations.find(operation => operation.commandId === deleteCommandId);
      const typeDeleteOp = view.operations.find(operation => operation.commandId === typeDeleteCommandId);
      return tagDelete?.status === "accepted" && typeDeleteOp?.status === "conflict";
    }, "tag delete accepted and type delete conflict");

    // The tag update is accepted before the delete; the delete resolved its
    // $bind expectedVersion from the accepted update record.
    const updateCall = commands.calls.find(call => call.envelope.commandId === updateCommandId);
    const deleteCall = commands.calls.find(call => call.envelope.commandId === deleteCommandId);
    expect(updateCall).toBeTruthy();
    expect(deleteCall).toBeTruthy();
    expect(deleteCall!.envelope.payload.expectedVersion).toBe("ver_01JQ8Z8D1B2C3D4E5F6G7H8J9K");
    expect(commands.calls.indexOf(deleteCall!)).toBeGreaterThan(commands.calls.indexOf(updateCall!));

    const resolvedView = await harness.client.getLocalView(COLLECTION_A);
    expect(resolvedView?.snapshot?.tags.some(tag => tag.id === TAG_TOOLS)).toBe(false);
    // A conflict keeps the local effect visible until the user resolves it.
    expect(resolvedView?.snapshot?.entityTypes.some(entry => entry.id === TYPE_ITEM)).toBe(false);
    expect(resolvedView?.operations.find(operation => operation.commandId === typeDeleteCommandId)?.status).toBe(
      "conflict"
    );
  });
});
