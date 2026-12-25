import { describe, expect, test } from "vitest";
import { loadOfflineWriteExamples } from "../../test/support/offline-write-fixtures";
import { createLocalReferenceAdapter } from "./local-references";
import { createLocalReferenceTestAdapter } from "../../test/support/offline-local-reference-adapter";
import { buildLocalSnapshot } from "./overlay";
import { createOfflineCollectionReader } from "./collection-reader";
import {
  buildCreateEntityFromTemplateDraft,
  buildTemplateCreateDraft,
  buildTemplateDeleteDraft,
  buildTemplateUpdateDraft,
  normalizeOfflineTimestamp,
  type TemplateWriteContext,
  type TemplateWriteInput,
} from "./template-writes";
import type { OfflineWriteSnapshot, OfflineWriteTemplate } from "./write-queue";

const examples = loadOfflineWriteExamples();
const snapshot = examples.snapshot as OfflineWriteSnapshot;
const TEMPLATE = snapshot.templates![0]!;
const LOCATION = examples.ids.locationAttic!;
const TAG = examples.ids.tagTools!;
const ITEM_TYPE = examples.ids.typeItem!;
const LOCAL_TAG_ID = "abababab-abab-4bab-8bab-abababababab";
const LOCAL_TYPE_ID = "acacacac-acac-4cac-8cac-acacacacacac";
const LOCAL_TAG_COMMAND = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e91";
const LOCAL_TYPE_COMMAND = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e92";

function inputFromTemplate(
  template: OfflineWriteTemplate,
  overrides: Partial<TemplateWriteInput> = {}
): TemplateWriteInput {
  return {
    name: template.name,
    description: template.description,
    notes: template.notes,
    defaultQuantity: template.defaultQuantity,
    defaultInsured: template.defaultInsured,
    defaultName: template.defaultName,
    defaultDescription: template.defaultDescription,
    defaultManufacturer: template.defaultManufacturer,
    defaultModelNumber: template.defaultModelNumber,
    defaultLifetimeWarranty: template.defaultLifetimeWarranty,
    defaultWarrantyDetails: template.defaultWarrantyDetails,
    defaultLocationId: template.defaultLocationId,
    defaultTagIds: [...template.defaultTagIds],
    includeWarrantyFields: template.includeWarrantyFields,
    includePurchaseFields: template.includePurchaseFields,
    includeSoldFields: template.includeSoldFields,
    fields: template.fields.map(field => ({
      id: field.id,
      type: field.type,
      name: field.name,
      textValue: field.textValue,
      numberValue: field.numberValue,
      booleanValue: field.booleanValue,
      timeValue: field.timeValue,
    })),
    ...overrides,
  };
}

function context(overrides: Partial<TemplateWriteContext> = {}): TemplateWriteContext {
  return { snapshot: structuredClone(snapshot), operations: [], ...overrides };
}

function pendingOperation(overrides: Record<string, unknown>) {
  return {
    operationVersion: 1,
    commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e70",
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: examples.ids.principalId!,
      collectionId: examples.ids.collectionId!,
    },
    membershipId: snapshot.write!.membershipId,
    instanceEpoch: snapshot.write!.instanceEpoch,
    type: "tag.create",
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: "tag.create" },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    instanceId: "https://atlas.example.com",
    principalId: examples.ids.principalId!,
    collectionId: examples.ids.collectionId!,
    sequence: 1,
    ...overrides,
  } as never;
}

describe("offline template write drafts", () => {
  test("creates a template with generated template and field IDs and valid local overlay", () => {
    const ctx = context();
    const result = buildTemplateCreateDraft(
      inputFromTemplate(TEMPLATE, {
        name: "New drill template",
        fields: [
          { id: null, type: "text", name: "Voltage", textValue: "18 V" },
          { id: "00000000-0000-0000-0000-000000000000", type: "number", name: "Cycles", numberValue: 4 },
        ],
      }),
      ctx,
      { commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e60", templateId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e61" }
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.dependsOn).toEqual([]);
    expect(result.recordId).toBe("0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e61");
    expect(result.draft.type).toBe("template.create");
    expect(result.draft.intent).toMatchObject({
      templateId: result.recordId,
      name: "New drill template",
      defaultLocationId: LOCATION,
      defaultTagIds: [TAG],
    });
    const fields = (result.draft.intent as { fields: Array<Record<string, unknown>> }).fields;
    expect(fields).toHaveLength(2);
    expect(fields[0]!.id).toMatch(/^[0-9a-f-]{36}$/);
    expect(fields[0]!.id).not.toBe(fields[1]!.id);
    expect(fields[1]).toMatchObject({ type: "number", name: "Cycles", numberValue: 4, timeValue: null });
    const localTemplate = result.draft.localEffect.template!;
    expect(localTemplate.version).toBeUndefined();
    expect(localTemplate.fields).toHaveLength(2);

    const localSnapshot = buildLocalSnapshot(
      snapshot as never,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: examples.ids.principalId!,
          collectionId: examples.ids.collectionId!,
          commandId: result.draft.commandId,
          operationVersion: 1,
          scope: result.draft as never,
          sequence: 1,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: result.draft.localEffect,
        },
      ]
    );
    expect(localSnapshot.templates?.some(template => template.id === result.recordId)).toBe(true);
  });

  test("normalizes time values to the server snapshot RFC 3339 form", () => {
    expect(normalizeOfflineTimestamp("2026-12-21T12:00:00.000Z")).toBe("2026-12-21T12:00:00Z");
    expect(normalizeOfflineTimestamp("2026-12-21T12:00:00.500Z")).toBe("2026-12-21T12:00:00.5Z");
    expect(normalizeOfflineTimestamp("0001-01-01T00:00:00Z")).toBeNull();
    expect(normalizeOfflineTimestamp(null)).toBeNull();
  });

  test("updates replace the full template aggregate and chain the template version through dependencies", () => {
    const ctx = context();
    const updateInput = inputFromTemplate(TEMPLATE, {
      name: "Updated drill",
      fields: [
        {
          id: TEMPLATE.fields[0]!.id,
          type: "text",
          name: "Voltage",
          textValue: "20 V",
        },
      ],
    });
    const update = buildTemplateUpdateDraft(TEMPLATE.id, updateInput, ctx, {
      commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e62",
    });
    expect(update.ok).toBe(true);
    if (!update.ok) return;
    expect(update.draft.type).toBe("template.update");
    expect(update.draft.intent).toMatchObject({
      templateId: TEMPLATE.id,
      expectedVersion: TEMPLATE.version,
      name: "Updated drill",
    });
    expect((update.draft.intent as { fields: Array<Record<string, unknown>> }).fields).toHaveLength(1);

    // A local create followed by update and delete chains dependencies.
    const create = buildTemplateCreateDraft(inputFromTemplate(TEMPLATE, { fields: [] }), ctx, {
      commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e63",
      templateId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e64",
    });
    expect(create.ok).toBe(true);
    if (!create.ok) return;
    const afterCreate: TemplateWriteContext = {
      snapshot: buildLocalSnapshot(
        snapshot as never,
        [],
        [
          {
            instanceId: "https://atlas.example.com",
            principalId: examples.ids.principalId!,
            collectionId: examples.ids.collectionId!,
            commandId: create.draft.commandId,
            operationVersion: 1,
            scope: {} as never,
            sequence: 1,
            membershipId: snapshot.write!.membershipId,
            instanceEpoch: snapshot.write!.instanceEpoch,
            effect: create.draft.localEffect,
          },
        ]
      ),
      operations: [
        pendingOperation({
          commandId: create.draft.commandId,
          sequence: 1,
          type: "template.create",
          intent: create.draft.intent,
          localEffect: create.draft.localEffect,
        }),
      ],
    };
    const updateNew = buildTemplateUpdateDraft(
      create.recordId,
      inputFromTemplate(TEMPLATE, { defaultTagIds: [], defaultLocationId: null, fields: [] }),
      afterCreate,
      { commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e65" }
    );
    expect(updateNew.ok).toBe(true);
    if (!updateNew.ok) return;
    expect(updateNew.dependsOn).toEqual([create.draft.commandId]);
    expect(updateNew.draft.intent).toMatchObject({
      expectedVersion: {
        $bind: {
          commandId: create.draft.commandId,
          records: "templates",
          recordId: create.recordId,
          field: "version",
        },
      },
    });
    const deleteNew = buildTemplateDeleteDraft(create.recordId, afterCreate, {
      commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e66",
    });
    expect(deleteNew.ok).toBe(true);
    if (!deleteNew.ok) return;
    expect(deleteNew.dependsOn).toEqual([create.draft.commandId]);
    expect(deleteNew.draft.intent.expectedVersion).toMatchObject({ $bind: { field: "version" } });
  });

  test("builds entity.createFromTemplate with template basis and copied fields", () => {
    const ctx = context();
    const result = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      {
        name: "Cordless drill spare",
        description: "18 V",
        quantity: 1,
        parentId: LOCATION,
        locationId: null,
        entityTypeId: ITEM_TYPE,
        tagIds: [TAG],
      },
      ctx,
      {
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e67",
        entityId: examples.ids.newEntityFromTemplate!,
      }
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.dependsOn).toEqual([]);
    expect(result.draft.type).toBe("entity.createFromTemplate");
    expect(result.draft.intent).toMatchObject({
      entityId: examples.ids.newEntityFromTemplate,
      templateId: TEMPLATE.id,
      templateVersion: TEMPLATE.version,
      templateBasis: TEMPLATE,
      values: {
        name: "Cordless drill spare",
        description: "18 V",
        quantity: 1,
        parentId: LOCATION,
        locationId: null,
        entityTypeId: ITEM_TYPE,
        tagIds: [TAG],
      },
    });
    const localEntity = result.draft.localEffect.entity!;
    expect(localEntity.id).toBe(examples.ids.newEntityFromTemplate);
    expect(localEntity.assetId).toBe("");
    expect(localEntity.name).toBe("Cordless drill spare");
    expect(localEntity.insured).toBe(TEMPLATE.defaultInsured);
    expect(localEntity.manufacturer).toBe(TEMPLATE.defaultManufacturer);
    expect(localEntity.modelNumber).toBe(TEMPLATE.defaultModelNumber);
    expect(localEntity.warrantyDetails).toBe(TEMPLATE.defaultWarrantyDetails);
    expect(localEntity.parentId).toBe(LOCATION);
    expect(localEntity.entityTypeId).toBe(ITEM_TYPE);
    expect(localEntity.tagIds).toEqual([TAG]);
    expect(localEntity.fields).toHaveLength(1);
    expect(localEntity.fields[0]!.name).toBe("Voltage");
    expect(localEntity.fields[0]!.textValue).toBe("18 V");
    expect(localEntity.fields[0]!.id).not.toBe(TEMPLATE.fields[0]!.id);
    expect((localEntity as { version?: string }).version).toBeUndefined();
  });

  test("createFromTemplate uses template version bindings after local template edits", () => {
    const ctx = context();
    const updateInput = inputFromTemplate(TEMPLATE, {
      name: "Locally edited template",
      fields: [{ ...TEMPLATE.fields[0]!, textValue: "24 V" }],
    });
    // The template version in the local snapshot is still the confirmed one;
    // the pending update dependency must provide the next server version.
    const update = buildTemplateUpdateDraft(TEMPLATE.id, updateInput, ctx, {
      commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e68",
    });
    expect(update.ok).toBe(true);
    if (!update.ok) return;
    const afterUpdate: TemplateWriteContext = {
      snapshot: buildLocalSnapshot(
        snapshot as never,
        [],
        [
          {
            instanceId: "https://atlas.example.com",
            principalId: examples.ids.principalId!,
            collectionId: examples.ids.collectionId!,
            commandId: update.draft.commandId,
            operationVersion: 1,
            scope: {} as never,
            sequence: 2,
            membershipId: snapshot.write!.membershipId,
            instanceEpoch: snapshot.write!.instanceEpoch,
            effect: update.draft.localEffect,
          },
        ]
      ),
      operations: [
        pendingOperation({
          commandId: update.draft.commandId,
          sequence: 2,
          type: "template.update",
          intent: update.draft.intent,
          localEffect: update.draft.localEffect,
        }),
      ],
    };
    const create = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      { name: "From edited template", parentId: LOCATION, entityTypeId: ITEM_TYPE, tagIds: [TAG] },
      afterUpdate,
      { commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e69" }
    );
    expect(create.ok).toBe(true);
    if (!create.ok) return;
    expect(create.dependsOn).toEqual([update.draft.commandId]);
    expect(create.draft.intent.templateVersion).toEqual({
      $bind: {
        commandId: update.draft.commandId,
        records: "templates",
        recordId: TEMPLATE.id,
        field: "version",
      },
    });
    expect((create.draft.intent.templateBasis as Record<string, unknown>).version).toEqual(
      create.draft.intent.templateVersion
    );
    expect((create.draft.intent.templateBasis as { fields: Array<{ textValue: string }> }).fields[0]!.textValue).toBe(
      "24 V"
    );
    expect((create.draft.localEffect.entity as { name: string }).name).toBe("From edited template");
  });

  test("reports missing location, tag, type and parent references explicitly", () => {
    const missing = "ffffffff-ffff-4fff-8fff-ffffffffffff";
    const create = buildTemplateCreateDraft(inputFromTemplate(TEMPLATE, { defaultTagIds: [missing] }), context());
    expect(create).toMatchObject({ ok: false, code: "tag_missing", recordId: missing });
    const location = buildTemplateCreateDraft(inputFromTemplate(TEMPLATE, { defaultLocationId: missing }), context());
    expect(location).toMatchObject({ ok: false, code: "location_missing", recordId: missing });
    const item = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      { name: "Missing", parentId: LOCATION, entityTypeId: missing, tagIds: [] },
      context()
    );
    expect(item).toMatchObject({ ok: false, code: "entity_type_missing", recordId: missing });
    const parent = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      { name: "Missing parent", parentId: missing, entityTypeId: ITEM_TYPE, tagIds: [] },
      context()
    );
    expect(parent).toMatchObject({ ok: false, code: "parent_missing", recordId: missing });
  });

  test("test adapter verifies local tag and type dependencies before #248 commands are merged", () => {
    const adapter = createLocalReferenceTestAdapter({
      localTags: { [LOCAL_TAG_ID]: LOCAL_TAG_COMMAND },
      localEntityTypes: { [LOCAL_TYPE_ID]: LOCAL_TYPE_COMMAND },
    });
    const ctx = context();
    const template = buildTemplateCreateDraft(
      inputFromTemplate(TEMPLATE, { name: "Local refs template", defaultTagIds: [TAG, LOCAL_TAG_ID] }),
      ctx,
      { adapter }
    );
    expect(template.ok).toBe(true);
    if (!template.ok) return;
    expect(template.dependsOn).toEqual([LOCAL_TAG_COMMAND]);
    expect(template.draft.intent.defaultTagIds).toEqual([TAG, LOCAL_TAG_ID]);

    const entity = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      {
        name: "Local refs item",
        parentId: LOCATION,
        entityTypeId: LOCAL_TYPE_ID,
        tagIds: [TAG, LOCAL_TAG_ID],
      },
      ctx,
      { adapter }
    );
    expect(entity.ok).toBe(true);
    if (!entity.ok) return;
    expect(entity.dependsOn).toEqual([LOCAL_TYPE_COMMAND, LOCAL_TAG_COMMAND]);
    expect(entity.draft.intent.values).toMatchObject({
      entityTypeId: LOCAL_TYPE_ID,
      tagIds: [TAG, LOCAL_TAG_ID].sort(),
    });
    expect(entity.draft.localEffect.entity).toMatchObject({
      entityTypeId: LOCAL_TYPE_ID,
      tagIds: [TAG, LOCAL_TAG_ID].sort(),
    });
  });

  test("template and item drafts depend on a locally created location", () => {
    const localLocationID = "adadadad-adad-4dad-8dad-adadadadadad";
    const localLocationCommand = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e93";
    const ctx: TemplateWriteContext = {
      snapshot: structuredClone(snapshot),
      operations: [
        pendingOperation({
          commandId: localLocationCommand,
          sequence: 1,
          type: "entity.create",
          intent: { entityId: localLocationID },
          localEffect: {
            kind: "entity.create",
            entity: {
              id: localLocationID,
              assetId: "",
              name: "Local room",
              description: "",
              notes: "",
              quantity: 1,
              insured: false,
              archived: false,
              createdAt: "2026-12-21T12:00:00Z",
              updatedAt: "2026-12-21T12:00:00Z",
              parentId: null,
              locationId: null,
              entityTypeId: examples.ids.typeLocation!,
              tagIds: [],
              serialNumber: "",
              modelNumber: "",
              manufacturer: "",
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
              fields: [],
              attachments: [],
            },
          },
        }),
      ],
    };
    ctx.snapshot.entities.push({
      ...ctx.snapshot.entities[0]!,
      id: localLocationID,
      name: "Local room",
      entityTypeId: examples.ids.typeLocation!,
    });
    const template = buildTemplateCreateDraft(inputFromTemplate(TEMPLATE, { defaultLocationId: localLocationID }), ctx);
    expect(template.ok).toBe(true);
    if (!template.ok) return;
    expect(template.dependsOn).toEqual([localLocationCommand]);
    const item = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      { name: "Local room item", parentId: localLocationID, entityTypeId: ITEM_TYPE, tagIds: [] },
      ctx
    );
    expect(item.ok).toBe(true);
    if (!item.ok) return;
    expect(item.dependsOn).toEqual([localLocationCommand]);
  });

  test("default adapter sees local tag/type creation operations staged by the queue", () => {
    const ctx: TemplateWriteContext = {
      snapshot: structuredClone(snapshot),
      operations: [
        pendingOperation({
          commandId: LOCAL_TAG_COMMAND,
          sequence: 1,
          type: "tag.create",
          intent: { tagId: LOCAL_TAG_ID },
          localEffect: { kind: "tag.create", tag: { id: LOCAL_TAG_ID, name: "Local tag" } },
        }),
        pendingOperation({
          commandId: LOCAL_TYPE_COMMAND,
          sequence: 2,
          type: "entityType.create",
          intent: { entityTypeId: LOCAL_TYPE_ID },
          localEffect: { kind: "entityType.create", entityType: { id: LOCAL_TYPE_ID, name: "Local type" } },
        }),
      ],
    };
    ctx.snapshot.tags = [
      ...ctx.snapshot.tags,
      {
        id: LOCAL_TAG_ID,
        parentId: "00000000-0000-0000-0000-000000000000",
        name: "Local tag",
        description: "",
        color: "",
        icon: "",
      },
    ];
    ctx.snapshot.entityTypes = [
      ...ctx.snapshot.entityTypes,
      { id: LOCAL_TYPE_ID, name: "Local type", description: "", isLocation: false, icon: "", defaultTemplateId: null },
    ];
    const adapter = createLocalReferenceAdapter();
    const entity = buildCreateEntityFromTemplateDraft(
      TEMPLATE.id,
      { name: "Staged item", parentId: LOCATION, entityTypeId: LOCAL_TYPE_ID, tagIds: [LOCAL_TAG_ID] },
      ctx,
      { adapter }
    );
    expect(entity.ok).toBe(true);
    if (!entity.ok) return;
    expect(entity.dependsOn).toEqual([LOCAL_TYPE_COMMAND, LOCAL_TAG_COMMAND]);
  });

  test("removing template fields and deleting a local template are explicit local operations", () => {
    const ctx = context();
    const update = buildTemplateUpdateDraft(TEMPLATE.id, inputFromTemplate(TEMPLATE, { fields: [] }), ctx, {
      commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e71",
    });
    expect(update.ok).toBe(true);
    if (!update.ok) return;
    expect((update.draft.intent as { fields: unknown[] }).fields).toEqual([]);
    expect(update.draft.localEffect.template?.fields).toEqual([]);
    const updatedSnapshot = buildLocalSnapshot(
      snapshot as never,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: examples.ids.principalId!,
          collectionId: examples.ids.collectionId!,
          commandId: update.draft.commandId,
          operationVersion: 1,
          scope: {} as never,
          sequence: 1,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: update.draft.localEffect,
        },
      ]
    );
    const remove = buildTemplateDeleteDraft(
      TEMPLATE.id,
      { snapshot: updatedSnapshot, operations: [] },
      {
        commandId: "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e72",
      }
    );
    expect(remove.ok).toBe(true);
    if (!remove.ok) return;
    const deletedSnapshot = buildLocalSnapshot(
      updatedSnapshot as never,
      [],
      [
        {
          instanceId: "https://atlas.example.com",
          principalId: examples.ids.principalId!,
          collectionId: examples.ids.collectionId!,
          commandId: remove.draft.commandId,
          operationVersion: 1,
          scope: {} as never,
          sequence: 2,
          membershipId: snapshot.write!.membershipId,
          instanceEpoch: snapshot.write!.instanceEpoch,
          effect: remove.draft.localEffect,
        },
      ]
    );
    expect(deletedSnapshot.templates?.some(template => template.id === TEMPLATE.id)).toBe(false);
    expect(deletedSnapshot.entityTypes[0]!.defaultTemplateId).toBeNull();
  });

  test("collection reader exposes snapshot templates in the API shape", () => {
    const reader = createOfflineCollectionReader(snapshot as never);
    expect(reader.getTemplates().map(template => template.name)).toEqual(["Drill template"]);
    const template = reader.getTemplate(TEMPLATE.id);
    expect(template).toMatchObject({
      id: TEMPLATE.id,
      name: "Drill template",
      defaultLocation: { id: LOCATION, name: "Attic" },
      defaultTags: [{ id: TAG, name: "Tools" }],
    });
    expect(template?.fields[0]).toMatchObject({ name: "Voltage", textValue: "18 V" });
    expect(reader.getTemplate("ffffffff-ffff-4fff-8fff-ffffffffffff")).toBeNull();
  });
});
