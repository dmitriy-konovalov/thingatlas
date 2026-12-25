import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import {
  buildEntityBatchDrafts,
  buildEntityDeleteDraft,
  buildEntityDuplicateDraft,
  buildEntityMoveActionDraft,
  buildEntityUpdateActionDraft,
} from "./entity-actions";
import { applyLocalEffect, buildLocalSnapshot } from "./overlay";
import type { OfflineLocalEffect, OfflineWriteSnapshot, StoredOfflineOperation } from "./write-queue";

const baseSnapshot = writePreparedSnapshotFixture();
const DRILL_ID = "44444444-4444-4444-8444-444444444444";
const LOCATION_ID = "88888888-8888-4888-8888-888888888888";
const ITEM_TYPE_ID = "33333333-3333-4333-8333-333333333333";
const TAG_ID = "22222222-2222-4222-8222-222222222222";

function operation(overrides: Partial<StoredOfflineOperation>): StoredOfflineOperation {
  return {
    instanceId: "https://atlas.example.com",
    principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    collectionId: baseSnapshot.collectionId,
    sequence: 1,
    operationVersion: 1,
    commandId: "cmd-1",
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      collectionId: baseSnapshot.collectionId,
    },
    membershipId: baseSnapshot.write!.membershipId,
    instanceEpoch: baseSnapshot.write!.instanceEpoch,
    type: "entity.create",
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: "entity.create" },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    ...overrides,
  };
}

function snapshotWithItems(count: number): OfflineWriteSnapshot {
  const snapshot = structuredClone(baseSnapshot);
  const template = snapshot.entities.find(entity => entity.id === DRILL_ID)!;
  for (let index = 0; index < count; index += 1) {
    const id = `30000000-0000-4000-8000-${String(index + 1).padStart(12, "0")}`;
    snapshot.entities.push({
      ...structuredClone(template),
      id,
      name: `Item ${index + 1}`,
      assetId: `100-${String(index + 1).padStart(3, "0")}`,
      version: `ver_item_${index + 1}`,
      attachments: [],
      fields: [],
    });
  }
  return snapshot;
}

describe("offline entity actions (#253)", () => {
  test("builds an entity.duplicate draft with chosen options and prefix", () => {
    const newEntityId = "13131313-1313-4131-8131-131313131313";
    const draft = buildEntityDuplicateDraft(
      DRILL_ID,
      { snapshot: baseSnapshot, operations: [] },
      {
        newEntityId,
        copyPrefix: "Дубликат: ",
        copyAttachments: true,
        copyMaintenance: false,
        copyCustomFields: true,
      },
      { commandId: "cmd-duplicate" }
    );
    expect(draft?.type).toBe("entity.duplicate");
    expect(draft?.intent).toEqual({
      sourceId: DRILL_ID,
      expectedVersion: "ver_01JQ8Z7A4B2C3D4E5F6G7H8J9K",
      newEntityId,
      copyPrefix: "Дубликат: ",
      copyAttachments: true,
      copyMaintenance: false,
      copyCustomFields: true,
    });
    expect(draft?.localEffect).toMatchObject({
      kind: "entity.duplicate",
      sourceId: DRILL_ID,
      newEntityId,
      copyPrefix: "Дубликат: ",
      copyAttachments: true,
      copyMaintenance: false,
      copyCustomFields: true,
    });
    expect(draft?.dependsOn).toEqual([]);
  });

  test("keeps an explicitly chosen empty duplicate prefix", () => {
    const draft = buildEntityDuplicateDraft(
      DRILL_ID,
      { snapshot: baseSnapshot, operations: [] },
      { newEntityId: "13131313-1313-4131-8131-131313131313", copyPrefix: "", copyAttachments: false },
      { commandId: "cmd-duplicate-empty-prefix" }
    );
    expect(draft?.intent.copyPrefix).toBe("");
    expect(draft?.localEffect.copyPrefix).toBe("");
  });

  test("duplicates a locally created entity only after the creation result provides its version", () => {
    const localId = "12121212-1212-4121-8121-121212121212";
    const snapshot = structuredClone(baseSnapshot);
    const drill = snapshot.entities.find(entity => entity.id === DRILL_ID)!;
    const local = structuredClone(drill);
    local.id = localId;
    local.name = "Local box";
    local.assetId = "";
    delete local.version;
    snapshot.entities.push(local);
    const createOperation = operation({
      commandId: "cmd-create",
      sequence: 1,
      localEffect: { kind: "entity.create", entity: local },
    });

    const draft = buildEntityDuplicateDraft(
      localId,
      { snapshot, operations: [createOperation] },
      { newEntityId: "13131313-1313-4131-8131-131313131313", copyAttachments: false },
      { commandId: "cmd-dup-local" }
    );
    expect(draft?.dependsOn).toEqual(["cmd-create"]);
    expect(draft?.intent.expectedVersion).toEqual({
      $bind: {
        commandId: "cmd-create",
        records: "entities",
        recordId: localId,
        field: "version",
      },
    });
  });

  test("delete and duplicate bind the expected version of an earlier pending edit on the same record", () => {
    const pendingUpdate = operation({
      commandId: "cmd-quantity",
      sequence: 3,
      type: "entity.update",
      localEffect: { kind: "entity.update", entityId: DRILL_ID, set: { quantity: 2 } },
    });
    const context = { snapshot: baseSnapshot, operations: [pendingUpdate] };
    const deleteDraft = buildEntityDeleteDraft(DRILL_ID, context, { commandId: "cmd-delete" });
    expect(deleteDraft?.dependsOn).toEqual(["cmd-quantity"]);
    expect(deleteDraft?.intent.expectedVersion).toEqual({
      $bind: {
        commandId: "cmd-quantity",
        records: "entities",
        recordId: DRILL_ID,
        field: "version",
      },
    });
    const duplicateDraft = buildEntityDuplicateDraft(
      DRILL_ID,
      context,
      { newEntityId: "13131313-1313-4131-8131-131313131313", copyAttachments: false },
      { commandId: "cmd-dup" }
    );
    expect(duplicateDraft?.dependsOn).toEqual(["cmd-quantity"]);
    expect(duplicateDraft?.intent.expectedVersion).toMatchObject({
      $bind: { commandId: "cmd-quantity", recordId: DRILL_ID, field: "version" },
    });
  });

  test("batch tags keeps one addressed command per selected record even when already matching", () => {
    const snapshot = snapshotWithItems(2);
    const ids = snapshot.entities.filter(entity => entity.id.startsWith("30000000-")).map(entity => entity.id);
    const built = buildEntityBatchDrafts(
      ids,
      { snapshot, operations: [] },
      { kind: "tags", add: [TAG_ID], remove: [] },
      { batchId: "batch-tags-noop" }
    );
    expect(built.drafts).toHaveLength(2);
    expect(built.skipped).toEqual([]);
    for (const draft of built.drafts) {
      expect(draft.intent).toMatchObject({ tags: { add: [TAG_ID], remove: [] } });
    }
  });

  test("builds an entity.delete draft from the current base and binds local creation versions", () => {
    const confirmed = buildEntityDeleteDraft(
      DRILL_ID,
      { snapshot: baseSnapshot, operations: [] },
      { commandId: "cmd-delete" }
    );
    expect(confirmed?.intent).toEqual({
      entityId: DRILL_ID,
      expectedVersion: "ver_01JQ8Z7A4B2C3D4E5F6G7H8J9K",
    });
    expect(confirmed?.localEffect).toMatchObject({ kind: "entity.delete", entityId: DRILL_ID });

    const localId = "12121212-1212-4121-8121-121212121212";
    const snapshot = structuredClone(baseSnapshot);
    const local = structuredClone(snapshot.entities.find(entity => entity.id === DRILL_ID)!);
    local.id = localId;
    local.assetId = "";
    delete local.version;
    snapshot.entities.push(local);
    const createOperation = operation({
      commandId: "cmd-create",
      sequence: 2,
      localEffect: { kind: "entity.create", entity: local },
    });
    const localDelete = buildEntityDeleteDraft(
      localId,
      { snapshot, operations: [createOperation] },
      { commandId: "cmd-delete-local" }
    );
    expect(localDelete?.dependsOn).toEqual(["cmd-create"]);
    expect(localDelete?.intent.expectedVersion).toMatchObject({ $bind: { commandId: "cmd-create" } });
  });

  test("move compares placement inputs and freezes explicit children when syncing locations", () => {
    const snapshot = structuredClone(baseSnapshot);
    const garageId = "34343434-3434-4434-8434-343434343434";
    const garage = structuredClone(snapshot.entities.find(entity => entity.id === LOCATION_ID)!);
    garage.id = garageId;
    garage.name = "Garage";
    garage.version = "ver_garage";
    snapshot.entities.push(garage);
    const child = structuredClone(snapshot.entities.find(entity => entity.id === DRILL_ID)!);
    child.id = "32323232-3232-4232-8232-323232323232";
    child.name = "Child in box";
    child.parentId = LOCATION_ID;
    child.locationId = "35353535-3535-4535-8535-353535353535";
    child.version = "ver_child";
    snapshot.entities.push(child);
    const location = snapshot.entities.find(entity => entity.id === LOCATION_ID)!;
    location.syncChildEntityLocations = true;

    const draft = buildEntityMoveActionDraft(
      LOCATION_ID,
      { snapshot, operations: [] },
      { parentId: garageId },
      { commandId: "cmd-move" }
    );
    expect(draft?.type).toBe("entity.move");
    expect(draft?.intent.set).toEqual({ parentId: garageId });
    expect(draft?.intent.expected).toEqual({
      parentId: null,
      locationId: null,
      entityTypeId: "99999999-9999-4999-8999-999999999999",
      syncChildEntityLocations: true,
    });
    expect(draft?.intent.children).toEqual([{ id: child.id, version: "ver_child" }]);
    expect(draft?.localEffect.children).toHaveLength(1);

    const local = buildLocalSnapshot(
      snapshot,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: "p",
          collectionId: snapshot.collectionId,
          commandId: "cmd-move",
          operationVersion: 1,
          scope: {
            instanceId: "https://atlas.example.com",
            principalId: "p",
            collectionId: snapshot.collectionId,
          },
          sequence: 1,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: draft!.localEffect,
        },
      ]
    );
    expect(local.entities.find(entity => entity.id === LOCATION_ID)?.parentId).toBe(garageId);
    expect(local.entities.find(entity => entity.id === child.id)?.locationId).toBeNull();
  });

  test("move binds a locally created child version from its accepted creation result", () => {
    const snapshot = structuredClone(baseSnapshot);
    const garageId = "34343434-3434-4434-8434-343434343434";
    const garage = structuredClone(snapshot.entities.find(entity => entity.id === LOCATION_ID)!);
    garage.id = garageId;
    garage.name = "Garage";
    garage.version = "ver_garage";
    snapshot.entities.push(garage);
    const child = structuredClone(snapshot.entities.find(entity => entity.id === DRILL_ID)!);
    const childId = "32323232-3232-4232-8232-323232323232";
    child.id = childId;
    child.parentId = LOCATION_ID;
    child.locationId = "35353535-3535-4535-8535-353535353535";
    child.assetId = "";
    delete child.version;
    snapshot.entities.push(child);
    snapshot.entities.find(entity => entity.id === LOCATION_ID)!.syncChildEntityLocations = true;
    const childCreate = operation({
      commandId: "cmd-child-create",
      sequence: 1,
      localEffect: { kind: "entity.create", entity: child },
    });
    const draft = buildEntityMoveActionDraft(
      LOCATION_ID,
      { snapshot, operations: [childCreate] },
      { parentId: garageId, syncChildEntityLocations: true },
      { commandId: "cmd-move" }
    );
    expect(draft?.dependsOn).toContain("cmd-child-create");
    expect(draft?.intent.children).toEqual([
      {
        id: childId,
        version: {
          $bind: {
            commandId: "cmd-child-create",
            records: "entities",
            recordId: childId,
            field: "version",
          },
        },
      },
    ]);
  });

  test("batch move freezes selected IDs and base expectations with one shared batchId", () => {
    const snapshot = snapshotWithItems(20);
    const ids = snapshot.entities.filter(entity => entity.id.startsWith("30000000-")).map(entity => entity.id);
    expect(ids).toHaveLength(20);
    const targetLocation = "34343434-3434-4434-8434-343434343434";
    snapshot.entities.push({
      ...structuredClone(snapshot.entities.find(entity => entity.id === LOCATION_ID)!),
      id: targetLocation,
      name: "Garage",
      version: "ver_garage",
    });
    const context = { snapshot, operations: [] };
    const built = buildEntityBatchDrafts(
      [...ids.slice(0, 19), ids[0]!, "99999999-9999-4999-8999-999999999999"],
      context,
      { kind: "move", values: { parentId: targetLocation } },
      { batchId: "batch-1" }
    );
    expect(built.drafts).toHaveLength(19);
    expect(built.skipped).toEqual(["99999999-9999-4999-8999-999999999999"]);
    expect(new Set(built.drafts.map(draft => draft.batchId))).toEqual(new Set(["batch-1"]));
    expect(built.drafts.map(draft => (draft.intent as { entityId: string }).entityId)).toEqual(ids.slice(0, 19));
    for (const [index, draft] of built.drafts.entries()) {
      expect(draft.type).toBe("entity.move");
      expect(draft.intent).toMatchObject({
        set: { parentId: targetLocation },
        expected: {
          parentId: LOCATION_ID,
          entityTypeId: ITEM_TYPE_ID,
          syncChildEntityLocations: false,
        },
      });
      expect((draft.intent as { expected: { parentId: string } }).expected.parentId).toBe(LOCATION_ID);
      expect((draft.localEffect as OfflineLocalEffect).entityId).toBe(ids[index]);
    }
    // Mutating the frozen snapshot after planning must not change built drafts.
    const firstExpected = structuredClone(built.drafts[0]!.intent);
    snapshot.entities.find(entity => entity.id === ids[0])!.parentId = "00000000-0000-4000-8000-000000000099";
    expect(built.drafts[0]!.intent).toEqual(firstExpected);
  });

  test("batch tags uses addressed add/remove operations and batch duplicate creates unique IDs", () => {
    const snapshot = snapshotWithItems(2);
    const ids = snapshot.entities.filter(entity => entity.id.startsWith("30000000-")).map(entity => entity.id);
    const extraTag = "45454545-4545-4454-8454-454545454545";
    snapshot.tags.push({
      id: extraTag,
      parentId: "00000000-0000-0000-0000-000000000000",
      name: "New tag",
      description: "",
      color: "",
      icon: "",
      version: "ver_tag",
    });
    const tags = buildEntityBatchDrafts(
      ids,
      { snapshot, operations: [] },
      { kind: "tags", add: [extraTag], remove: [TAG_ID] },
      { batchId: "batch-tags" }
    );
    expect(tags.drafts).toHaveLength(2);
    for (const draft of tags.drafts) {
      expect(draft.type).toBe("entity.update");
      expect(draft.intent).toMatchObject({
        tags: { add: [extraTag], remove: [TAG_ID] },
      });
    }
    const duplicates = buildEntityBatchDrafts(
      ids,
      { snapshot, operations: [] },
      { kind: "duplicate", values: {} },
      {
        batchId: "batch-dup",
        copyPrefix: "Copy: ",
        copyAttachments: false,
        copyMaintenance: false,
        copyCustomFields: true,
      }
    );
    const newIds = duplicates.drafts.map(draft => (draft.intent as { newEntityId: string }).newEntityId);
    expect(duplicates.drafts).toHaveLength(2);
    expect(new Set(newIds).size).toBe(2);
    expect(duplicates.drafts.every(draft => draft.batchId === "batch-dup")).toBe(true);
  });

  test("update action collects only overlapping local edit dependencies", () => {
    const snapshot = snapshotWithItems(1);
    const id = snapshot.entities.find(entity => entity.id.startsWith("30000000-"))!.id;
    const pendingName = operation({
      commandId: "cmd-name",
      sequence: 1,
      type: "entity.update",
      localEffect: { kind: "entity.update", entityId: id, set: { name: "Changed" } },
    });
    const independent = buildEntityUpdateActionDraft(
      id,
      { snapshot, operations: [pendingName] },
      { scalars: { quantity: 5 } },
      { commandId: "cmd-quantity" }
    );
    expect(independent?.dependsOn).toEqual([]);
    const overlapping = buildEntityUpdateActionDraft(
      id,
      { snapshot, operations: [pendingName] },
      { scalars: { name: "Again" } },
      { commandId: "cmd-name-2" }
    );
    expect(overlapping?.dependsOn).toEqual(["cmd-name"]);
  });

  test("local move and delete overlays change the visible snapshot immediately", () => {
    const snapshot = snapshotWithItems(1);
    const id = snapshot.entities.find(entity => entity.id.startsWith("30000000-"))!.id;
    const move = buildEntityMoveActionDraft(
      id,
      { snapshot, operations: [] },
      { parentId: null },
      { commandId: "cmd-move-root" }
    );
    expect(move).not.toBeNull();
    const afterMove = buildLocalSnapshot(
      snapshot,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: "p",
          collectionId: snapshot.collectionId,
          commandId: "cmd-move-root",
          operationVersion: 1,
          scope: {
            instanceId: "https://atlas.example.com",
            principalId: "p",
            collectionId: snapshot.collectionId,
          },
          sequence: 1,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: move!.localEffect,
        },
      ]
    );
    expect(afterMove.entities.find(entity => entity.id === id)?.parentId).toBeNull();

    const afterDelete = buildLocalSnapshot(
      snapshot,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: "p",
          collectionId: snapshot.collectionId,
          commandId: "cmd-delete",
          operationVersion: 1,
          scope: {
            instanceId: "https://atlas.example.com",
            principalId: "p",
            collectionId: snapshot.collectionId,
          },
          sequence: 1,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: { kind: "entity.delete", entityId: DRILL_ID },
        },
      ]
    );
    expect(afterDelete.entities.some(entity => entity.id === DRILL_ID)).toBe(false);
    expect(
      applyLocalEffect(structuredClone(snapshot), { kind: "entity.delete", entityId: DRILL_ID }).entities
    ).toHaveLength(snapshot.entities.length - 1);
  });
});
