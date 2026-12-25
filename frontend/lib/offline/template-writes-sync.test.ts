import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test } from "vitest";
import { jsonResponse } from "../../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import { loadOfflineWriteExamples } from "../../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient } from "./client";
import {
  buildCreateEntityFromTemplateDraft,
  buildTemplateCreateDraft,
  type TemplateWriteInput,
} from "./template-writes";
import type { OfflineCommandResult } from "./write-queue";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const LOCATION = examples.ids.locationAttic!;
const TAG = examples.ids.tagTools!;
const ITEM_TYPE = examples.ids.typeItem!;
const NEW_TEMPLATE_ID = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7101";
const NEW_ENTITY_ID = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7102";

const clients: OfflineSyncClient[] = [];
afterEach(() => {
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function templateInput(): TemplateWriteInput {
  return {
    name: "Offline template",
    description: "Made offline",
    notes: "",
    defaultQuantity: 2,
    defaultInsured: false,
    defaultName: "Offline item",
    defaultDescription: "Item from offline template",
    defaultManufacturer: "Maker",
    defaultModelNumber: "M-2",
    defaultLifetimeWarranty: false,
    defaultWarrantyDetails: "",
    defaultLocationId: LOCATION,
    defaultTagIds: [TAG],
    includeWarrantyFields: false,
    includePurchaseFields: false,
    includeSoldFields: false,
    fields: [{ id: null, type: "text", name: "Voltage", textValue: "18 V" }],
  };
}

function acceptedTemplate(templateId: string) {
  return {
    id: templateId,
    version: "ver_new_template",
    name: "Offline template",
    description: "Made offline",
    notes: "",
    defaultQuantity: 2,
    defaultInsured: false,
    defaultName: "Offline item",
    defaultDescription: "Item from offline template",
    defaultManufacturer: "Maker",
    defaultModelNumber: "M-2",
    defaultLifetimeWarranty: false,
    defaultWarrantyDetails: "",
    defaultLocationId: LOCATION,
    defaultTagIds: [TAG],
    includeWarrantyFields: false,
    includePurchaseFields: false,
    includeSoldFields: false,
    fields: [
      {
        id: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7103",
        type: "text",
        name: "Voltage",
        textValue: "18 V",
        numberValue: 0,
        booleanValue: false,
        timeValue: null,
      },
    ],
  };
}

function acceptedResult(
  commandId: string,
  stateRevision: number,
  records: OfflineCommandResult["records"]
): OfflineCommandResult {
  return {
    contractVersion: 1,
    commandId,
    batchId: null,
    status: "applied",
    stateRevision,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
    acceptedAt: "2026-12-21T12:05:00Z",
    replayWindowEndsAt: "2027-01-20T12:05:00Z",
    records,
    removed: { entities: [], tags: [], entityTypes: [], templates: [], maintenanceEntries: [], attachments: [] },
  };
}

describe("offline template sync from the open PWA", () => {
  test("sends template creation before the dependent created item and resolves its basis version", async () => {
    const factory = new IDBFactory();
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
    });
    clients.push(client);
    await client.open();
    snapshots.enqueue(jsonResponse(examples.snapshot));
    expect(await client.saveCollection(COLLECTION_A)).toMatchObject({ kind: "confirmed", applied: true });

    const view = await client.getLocalView(COLLECTION_A);
    expect(view?.writePrepared).toBe(true);
    const templateDraft = buildTemplateCreateDraft(
      templateInput(),
      { snapshot: view!.snapshot!, operations: view!.operations },
      { commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7201", templateId: NEW_TEMPLATE_ID }
    );
    expect(templateDraft.ok).toBe(true);
    if (!templateDraft.ok) return;
    expect((await client.saveOperation(COLLECTION_A, templateDraft.draft)).saved).toBe(true);

    const afterTemplate = await client.getLocalView(COLLECTION_A);
    expect(afterTemplate?.snapshot?.templates?.some(template => template.id === NEW_TEMPLATE_ID)).toBe(true);
    const entityDraft = buildCreateEntityFromTemplateDraft(
      NEW_TEMPLATE_ID,
      {
        name: "Offline item",
        description: "Item from offline template",
        quantity: 2,
        parentId: LOCATION,
        locationId: null,
        entityTypeId: ITEM_TYPE,
        tagIds: [TAG],
      },
      { snapshot: afterTemplate!.snapshot!, operations: afterTemplate!.operations },
      { commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7202", entityId: NEW_ENTITY_ID }
    );
    expect(entityDraft.ok).toBe(true);
    if (!entityDraft.ok) return;
    expect(entityDraft.dependsOn).toEqual([templateDraft.draft.commandId]);
    expect((await client.saveOperation(COLLECTION_A, entityDraft.draft)).saved).toBe(true);

    const templateCommandId = templateDraft.draft.commandId;
    const itemCommandId = entityDraft.draft.commandId;
    commands.enqueue((_collectionId, envelope) => {
      expect(envelope.commandId).toBe(templateCommandId);
      return jsonResponse(
        acceptedResult(templateCommandId, 43, {
          entities: [],
          tags: [],
          entityTypes: [],
          templates: [acceptedTemplate(NEW_TEMPLATE_ID) as never],
          maintenanceEntries: [],
        })
      );
    });
    commands.enqueue((_collectionId, envelope) => {
      expect(envelope.commandId).toBe(itemCommandId);
      expect(envelope.payload.templateVersion).toBe("ver_new_template");
      expect((envelope.payload.templateBasis as Record<string, unknown>).version).toBe("ver_new_template");
      expect(envelope.payload.templateBasis).toMatchObject({ id: NEW_TEMPLATE_ID, name: "Offline template" });
      expect(envelope.payload.values).toMatchObject({
        name: "Offline item",
        parentId: LOCATION,
        entityTypeId: ITEM_TYPE,
        tagIds: [TAG],
      });
      expect(JSON.stringify(envelope)).not.toContain("$bind");
      return jsonResponse(
        acceptedResult(itemCommandId, 44, {
          entities: [
            {
              id: NEW_ENTITY_ID,
              version: "ver_new_item",
              assetId: "000-009",
              name: "Offline item",
              description: "Item from offline template",
              notes: "",
              quantity: 2,
              insured: false,
              archived: false,
              createdAt: "2026-12-21T12:05:00Z",
              updatedAt: "2026-12-21T12:05:00Z",
              parentId: LOCATION,
              locationId: null,
              entityTypeId: ITEM_TYPE,
              tagIds: [TAG],
              serialNumber: "",
              modelNumber: "M-2",
              manufacturer: "Maker",
              purchaseDate: null,
              purchaseFrom: "",
              purchasePrice: 0,
              soldDate: null,
              soldTo: "",
              soldPrice: 0,
              soldNotes: "",
              lifetimeWarranty: false,
              warrantyExpires: null,
              warrantyDetails: "",
              fields: [
                {
                  id: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7104",
                  type: "text",
                  name: "Voltage",
                  textValue: "18 V",
                  numberValue: 0,
                  booleanValue: false,
                  timeValue: null,
                },
              ],
              attachments: [],
            },
          ],
          tags: [],
          entityTypes: [],
          templates: [acceptedTemplate(NEW_TEMPLATE_ID) as never],
          maintenanceEntries: [],
        })
      );
    });
    await client.flushWrites(COLLECTION_A);
    await client.waitForIdle();
    expect(commands.calls.map(call => call.envelope.commandId)).toEqual([templateCommandId, itemCommandId]);

    const synced = await client.getLocalView(COLLECTION_A);
    expect(synced?.snapshot?.templates?.find(template => template.id === NEW_TEMPLATE_ID)?.version).toBe(
      "ver_new_template"
    );
    expect(synced?.snapshot?.entities.find(entity => entity.id === NEW_ENTITY_ID)?.assetId).toBe("000-009");
    expect(synced?.counts.totalOutstanding).toBe(0);

    // Restarting the PWA keeps the confirmed result visible even while the
    // confirmed base snapshot is still the older server snapshot.
    client.close();
    const restarted = createOfflineSyncClient({
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      source: new TestOfflineSnapshotSource(),
      commandSource: new TestOfflineCommandSource(),
      indexedDB: factory,
      now: () => new Date("2026-12-21T12:10:00Z"),
      autoSync: false,
    });
    clients.push(restarted);
    await restarted.open();
    const restartView = await restarted.getLocalView(COLLECTION_A);
    expect(restartView?.snapshot?.templates?.find(template => template.id === NEW_TEMPLATE_ID)?.version).toBe(
      "ver_new_template"
    );
    expect(restartView?.snapshot?.entities.find(entity => entity.id === NEW_ENTITY_ID)?.name).toBe("Offline item");
  });
});
