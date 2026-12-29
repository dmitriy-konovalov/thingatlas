import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import {
  buildEntityCreateDraft,
  buildEntityMoveDraft,
  buildEntityUpdateDraft,
  collectEntityDependencyCommandIds,
  normalizeOfflineEntityFields,
  rebaseOfflineEntityFields,
  rebaseOfflineEntityPlacement,
  rebaseOfflineEntityScalars,
  rebaseOfflineEntityTags,
} from "./entity-forms";
import type { StoredOfflineOperation } from "./write-queue";

const snapshot = writePreparedSnapshotFixture();
const baseEntity = snapshot.entities.find(entity => entity.id === "44444444-4444-4444-8444-444444444444")!;
const writeBasis = snapshot.write!;

function operation(overrides: Partial<StoredOfflineOperation>): StoredOfflineOperation {
  return {
    instanceId: "https://atlas.example.com",
    principalId: writeBasis.membershipId,
    collectionId: snapshot.collectionId,
    sequence: 1,
    operationVersion: 1,
    commandId: "cmd-1",
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "principal-a",
      collectionId: snapshot.collectionId,
    },
    membershipId: writeBasis.membershipId,
    instanceEpoch: writeBasis.instanceEpoch,
    type: "entity.update",
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: "entity.update", entityId: baseEntity.id },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    ...overrides,
  };
}

describe("entity form command builders", () => {
  test("builds a complete entity.create payload and immediate local record", () => {
    const draft = buildEntityCreateDraft(
      {
        entityId: "12121212-1212-4121-8121-121212121212",
        entityTypeId: "33333333-3333-4333-8333-333333333333",
        parentId: "88888888-8888-4888-8888-888888888888",
        locationId: null,
        name: "Hex keys",
        description: "Metric set",
        quantity: 1,
        tagIds: ["22222222-2222-4222-8222-222222222222"],
      },
      { commandId: "cmd-create", now: () => "2026-12-25T10:00:00Z" }
    );

    expect(draft.type).toBe("entity.create");
    expect(draft.commandId).toBe("cmd-create");
    expect(draft.intent).toMatchObject({
      entityId: "12121212-1212-4121-8121-121212121212",
      entityTypeId: "33333333-3333-4333-8333-333333333333",
      parentId: "88888888-8888-4888-8888-888888888888",
      locationId: null,
      name: "Hex keys",
      description: "Metric set",
      notes: "",
      quantity: 1,
      insured: false,
      archived: false,
      purchaseDate: null,
      purchasePrice: 0,
      soldDate: null,
      warrantyExpires: null,
      tagIds: ["22222222-2222-4222-8222-222222222222"],
      fields: [],
    });
    expect(draft.intent).not.toHaveProperty("assetId");
    expect(draft.localEffect.kind).toBe("entity.create");
    expect(draft.localEffect.entity).toMatchObject({
      id: "12121212-1212-4121-8121-121212121212",
      assetId: "",
      name: "Hex keys",
      description: "Metric set",
      createdAt: "2026-12-25T10:00:00Z",
      attachments: [],
    });
    expect(draft.localEffect.entity).not.toHaveProperty("version");
  });

  test("sends only addressed scalar changes and preserves untouched base values", () => {
    const draft = buildEntityUpdateDraft(
      baseEntity.id,
      baseEntity,
      {
        scalars: {
          name: "Cordless drill 18 V",
          description: baseEntity.description,
          quantity: baseEntity.quantity,
          notes: baseEntity.notes,
        },
        tagIds: baseEntity.tagIds,
        fields: baseEntity.fields,
      },
      { commandId: "cmd-update" }
    );

    expect(draft?.type).toBe("entity.update");
    expect(draft?.intent).toEqual({
      entityId: baseEntity.id,
      scalars: {
        set: { name: "Cordless drill 18 V" },
        expected: { name: "Cordless drill" },
      },
    });
    expect(draft?.localEffect).toEqual({
      kind: "entity.update",
      entityId: baseEntity.id,
      set: { name: "Cordless drill 18 V" },
    });
  });

  test("returns null when the form has no changes", () => {
    const draft = buildEntityUpdateDraft(baseEntity.id, baseEntity, {
      scalars: { ...baseEntity },
      tagIds: baseEntity.tagIds,
      fields: baseEntity.fields,
    });
    expect(draft).toBeNull();
  });

  test("normalizes empty dates to null and compares against the base date", () => {
    const draft = buildEntityUpdateDraft(baseEntity.id, baseEntity, {
      scalars: { purchaseDate: "" },
    });
    expect(draft).toBeNull();

    const setDraft = buildEntityUpdateDraft(baseEntity.id, baseEntity, {
      scalars: { purchaseDate: "2026-12-01" },
    });
    expect(setDraft?.intent).toEqual({
      entityId: baseEntity.id,
      scalars: {
        set: { purchaseDate: "2026-12-01" },
        expected: { purchaseDate: null },
      },
    });
  });

  test("uses addressed tag additions and removals instead of replacing the list", () => {
    const draft = buildEntityUpdateDraft(baseEntity.id, baseEntity, {
      tagIds: ["99999999-9999-4999-8999-999999999999"],
    });
    expect(draft?.intent).toEqual({
      entityId: baseEntity.id,
      tags: {
        add: ["99999999-9999-4999-8999-999999999999"],
        remove: ["22222222-2222-4222-8222-222222222222"],
      },
    });
    expect(draft?.localEffect).toEqual({
      kind: "entity.update",
      entityId: baseEntity.id,
      tags: {
        add: ["99999999-9999-4999-8999-999999999999"],
        remove: ["22222222-2222-4222-8222-222222222222"],
      },
    });
  });

  test("serializes custom field operations with exactly one typed value and expectations", () => {
    const existing = baseEntity.fields[0]!;
    const newId = "abababab-abab-4bab-8bab-abababababab";
    const draft = buildEntityUpdateDraft(
      baseEntity.id,
      baseEntity,
      {
        fields: [
          { ...existing, textValue: "20 V" },
          { id: newId, type: "number", name: "Count", numberValue: 4 },
        ],
      },
      { commandId: "cmd-fields" }
    );

    expect(draft?.intent).toEqual({
      entityId: baseEntity.id,
      fields: {
        set: [
          {
            id: existing.id,
            type: "text",
            name: "Voltage",
            textValue: "20 V",
            expected: {
              id: existing.id,
              type: "text",
              name: "Voltage",
              textValue: "18 V",
            },
          },
          {
            id: newId,
            type: "number",
            name: "Count",
            numberValue: 4,
          },
        ],
      },
    });
    expect(draft?.localEffect.fields?.set).toEqual([
      {
        id: existing.id,
        type: "text",
        name: "Voltage",
        textValue: "20 V",
        numberValue: 0,
        booleanValue: false,
        timeValue: null,
      },
      {
        id: newId,
        type: "number",
        name: "Count",
        textValue: "",
        numberValue: 4,
        booleanValue: false,
        timeValue: null,
      },
    ]);
  });

  test("removes deleted custom fields with the old field expectation", () => {
    const existing = baseEntity.fields[0]!;
    const draft = buildEntityUpdateDraft(baseEntity.id, baseEntity, {
      fields: [],
    });
    expect(draft?.intent).toEqual({
      entityId: baseEntity.id,
      fields: {
        remove: [
          {
            id: existing.id,
            type: "text",
            name: "Voltage",
            textValue: "18 V",
            expected: {
              id: existing.id,
              type: "text",
              name: "Voltage",
              textValue: "18 V",
            },
          },
        ],
      },
    });
    expect(draft?.localEffect.fields).toEqual({ remove: [existing.id] });
  });

  test("assigns client UUIDs only to new custom fields", () => {
    const existing = baseEntity.fields[0]!;
    const fields = normalizeOfflineEntityFields(
      [existing, { name: "New", type: "text", textValue: "v" }],
      () => "new-id"
    );
    expect(fields[0]!.id).toBe(existing.id);
    expect(fields[1]!.id).toBe("new-id");
  });

  test("builds an entity.move draft from changed placement inputs", () => {
    const draft = buildEntityMoveDraft(
      baseEntity.id,
      {
        parentId: baseEntity.parentId,
        locationId: baseEntity.locationId,
        entityTypeId: baseEntity.entityTypeId,
      },
      { parentId: "16161616-1616-4161-8161-161616161616" },
      { commandId: "cmd-move" }
    );
    expect(draft?.intent).toEqual({
      entityId: baseEntity.id,
      set: { parentId: "16161616-1616-4161-8161-161616161616" },
      expected: {
        parentId: "88888888-8888-4888-8888-888888888888",
        locationId: null,
        entityTypeId: "33333333-3333-4333-8333-333333333333",
        syncChildEntityLocations: false,
      },
    });
    expect(draft?.localEffect).toEqual({
      kind: "entity.move",
      entityId: baseEntity.id,
      set: { parentId: "16161616-1616-4161-8161-161616161616" },
    });
  });

  test("collects pending dependency command IDs for local creates without duplicating accepted ones", () => {
    const tagId = "22222222-2222-4222-8222-222222222222";
    const typeId = "99999999-9999-4999-8999-999999999999";
    const ops = [
      operation({
        commandId: "cmd-tag",
        type: "tag.create",
        localEffect: { kind: "tag.create", tag: { id: tagId } as never },
      }),
      operation({
        commandId: "cmd-type",
        type: "entityType.create",
        status: "accepted",
        localEffect: {
          kind: "entityType.create",
          entityType: { id: typeId } as never,
        },
      }),
      operation({
        commandId: "cmd-entity",
        type: "entity.create",
        localEffect: { kind: "entity.create", entityId: baseEntity.id },
      }),
      operation({
        commandId: "cmd-location",
        type: "entity.create",
        localEffect: {
          kind: "entity.create",
          entityId: "88888888-8888-4888-8888-888888888888",
          entity: { id: "88888888-8888-4888-8888-888888888888" } as never,
        },
      }),
      operation({
        commandId: "cmd-other",
        localEffect: { kind: "tag.create", tag: { id: "other-tag" } as never },
      }),
    ];
    expect(
      collectEntityDependencyCommandIds(ops, {
        entityId: baseEntity.id,
        parentId: "88888888-8888-4888-8888-888888888888",
        tagIds: [tagId],
        entityTypeId: typeId,
      })
    ).toEqual(["cmd-tag", "cmd-entity", "cmd-location"]);
  });

  test("serializes only overlapping edits on the same entity as dependencies", () => {
    const nameEdit = operation({
      commandId: "cmd-name",
      localEffect: { kind: "entity.update", entityId: baseEntity.id, set: { name: "Renamed" } },
    });
    const independent = operation({
      commandId: "cmd-description",
      localEffect: { kind: "entity.update", entityId: baseEntity.id, set: { description: "Updated" } },
    });
    const overlapping = operation({
      commandId: "cmd-name-again",
      localEffect: { kind: "entity.update", entityId: baseEntity.id, set: { name: "Renamed again" } },
    });

    expect(
      collectEntityDependencyCommandIds([nameEdit], {
        entityId: baseEntity.id,
        effect: independent.localEffect,
      })
    ).toEqual([]);
    expect(
      collectEntityDependencyCommandIds([nameEdit], {
        entityId: baseEntity.id,
        effect: overlapping.localEffect,
      })
    ).toEqual(["cmd-name"]);
  });

  test("rebases confirmed scalar values only onto untouched form fields", () => {
    const previous = { ...baseEntity, assetId: "" };
    const next = { ...baseEntity, assetId: "000-001", name: "Server renamed" };
    const untouchedForm = { ...previous, name: "User edited" };

    expect(rebaseOfflineEntityScalars(previous, next, untouchedForm)).toEqual({ assetId: "000-001" });
  });

  test("rebases confirmed placement only onto untouched controls", () => {
    const previous = {
      parentId: baseEntity.parentId,
      locationId: baseEntity.locationId,
      entityTypeId: baseEntity.entityTypeId,
      syncChildEntityLocations: Boolean(baseEntity.syncChildEntityLocations),
    };
    const next = {
      ...previous,
      parentId: "99999999-9999-4999-8999-999999999999",
      syncChildEntityLocations: true,
    };

    expect(rebaseOfflineEntityPlacement(previous, next, previous)).toEqual(next);
    expect(rebaseOfflineEntityPlacement(previous, next, { ...previous, parentId: null })).toBeNull();
    expect(rebaseOfflineEntityPlacement(previous, previous, previous)).toBeNull();
  });

  test("rebases tags and preserves independent user tag edits", () => {
    const previous = { tagIds: ["22222222-2222-4222-8222-222222222222"] };
    const next = {
      tagIds: ["22222222-2222-4222-8222-222222222222", "99999999-9999-4999-8999-999999999999"],
    };

    expect(rebaseOfflineEntityTags(previous, next, previous.tagIds)).toEqual(next.tagIds);
    expect(
      rebaseOfflineEntityTags(previous, next, [
        "22222222-2222-4222-8222-222222222222",
        "abababab-abab-4bab-8bab-abababababab",
      ])
    ).toEqual([...next.tagIds, "abababab-abab-4bab-8bab-abababababab"]);
  });

  test("rebases untouched custom fields without deleting authoritative additions", () => {
    const existing = baseEntity.fields[0]!;
    const confirmedNext = {
      id: existing.id,
      type: "text",
      name: "Voltage",
      textValue: "20 V",
      numberValue: 0,
      booleanValue: false,
      timeValue: null,
    };
    const authoritativeNew = {
      id: "cdcdcdcd-cdcd-4dcd-8dcd-cdcdcdcdcdcd",
      type: "number",
      name: "Count",
      textValue: "",
      numberValue: 3,
      booleanValue: false,
      timeValue: null,
    };
    const rebased = rebaseOfflineEntityFields(
      { fields: baseEntity.fields },
      { fields: [confirmedNext, authoritativeNew] },
      baseEntity.fields
    );
    expect(rebased).toEqual([confirmedNext, authoritativeNew]);

    const userEdited = { ...existing, textValue: "24 V" };
    const preserved = rebaseOfflineEntityFields(
      { fields: baseEntity.fields },
      { fields: [confirmedNext, authoritativeNew] },
      [userEdited]
    );
    expect(preserved).toEqual([userEdited, authoritativeNew]);
  });
});
