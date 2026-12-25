import { describe, expect, test } from "vitest";
import type { StoredOfflineOperation } from "./write-queue";
import {
  NIL_UUID,
  buildEntityTypeCreateDraft,
  buildEntityTypeDeleteDraft,
  buildEntityTypeUpdateDraft,
  buildTagCreateDraft,
  buildTagDeleteDraft,
  buildTagUpdateDraft,
} from "./reference-forms";

function operation(overrides: Partial<StoredOfflineOperation>): StoredOfflineOperation {
  return {
    operationVersion: 1,
    commandId: "cmd-1",
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "user-1",
      collectionId: "collection-1",
    },
    membershipId: "mem-1",
    instanceEpoch: "epoch-1",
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
    principalId: "user-1",
    collectionId: "collection-1",
    sequence: 1,
    ...overrides,
  };
}

describe("reference offline write drafts", () => {
  test("builds tag create and entity type create payloads with local effects", () => {
    const tag = buildTagCreateDraft({
      tagId: "tag-new",
      commandId: "cmd-tag",
      name: "Roof",
      description: "Top",
      color: "#123456",
      icon: "home",
      parentId: NIL_UUID,
    });
    expect(tag).toMatchObject({
      commandId: "cmd-tag",
      type: "tag.create",
      intent: {
        tagId: "tag-new",
        name: "Roof",
        description: "Top",
        color: "#123456",
        icon: "home",
        parentId: null,
      },
      localEffect: {
        kind: "tag.create",
        tagId: "tag-new",
        tag: { id: "tag-new", parentId: NIL_UUID, name: "Roof" },
      },
    });

    const type = buildEntityTypeCreateDraft({
      entityTypeId: "type-new",
      commandId: "cmd-type",
      name: "Gadget",
      isLocation: false,
      icon: "wrench",
      defaultTemplateId: "",
    });
    expect(type).toMatchObject({
      type: "entityType.create",
      intent: {
        entityTypeId: "type-new",
        name: "Gadget",
        isLocation: false,
        icon: "wrench",
        defaultTemplateId: null,
      },
      localEffect: {
        kind: "entityType.create",
        entityTypeId: "type-new",
        entityType: {
          id: "type-new",
          description: "",
          isLocation: false,
          defaultTemplateId: null,
        },
      },
    });
  });

  test("updates only changed addressed fields and waits for earlier same-record commands", () => {
    const operations = [
      operation({
        commandId: "cmd-create",
        type: "tag.create",
        intent: { tagId: "tag-1" },
        localEffect: {
          kind: "tag.create",
          tagId: "tag-1",
          tag: { id: "tag-1" } as never,
        },
        sequence: 1,
      }),
      operation({
        commandId: "cmd-update",
        type: "tag.update",
        intent: { tagId: "tag-1" },
        localEffect: { kind: "tag.update", tagId: "tag-1", set: { name: "A" } },
        sequence: 2,
      }),
      operation({
        commandId: "cmd-accepted",
        type: "tag.update",
        intent: { tagId: "tag-1" },
        localEffect: { kind: "tag.update", tagId: "tag-1" },
        status: "accepted",
        sequence: 3,
      }),
    ];
    const draft = buildTagUpdateDraft(
      {
        tagId: "tag-1",
        commandId: "cmd-next",
        current: {
          id: "tag-1",
          parentId: NIL_UUID,
          name: "A",
          description: "",
          color: "",
          icon: "",
        },
        values: {
          name: "A",
          description: "New description",
          color: "",
          icon: "",
        },
      },
      operations
    );
    expect(draft).toMatchObject({
      commandId: "cmd-next",
      type: "tag.update",
      intent: {
        tagId: "tag-1",
        set: { description: "New description" },
        expected: { description: "" },
      },
      localEffect: {
        kind: "tag.update",
        tagId: "tag-1",
        set: { description: "New description" },
      },
      dependsOn: ["cmd-create", "cmd-update"],
    });
    expect(
      buildTagUpdateDraft(
        {
          tagId: "tag-1",
          commandId: "cmd-none",
          current: {
            id: "tag-1",
            parentId: NIL_UUID,
            name: "A",
            description: "",
            color: "",
            icon: "",
          },
          values: { name: "A", description: "", color: "", icon: "" },
        },
        []
      )
    ).toBeNull();
  });

  test("binds delete expectedVersion to the latest pending tag/type create or update result", () => {
    const tagOperations = [
      operation({
        commandId: "cmd-create",
        type: "tag.create",
        intent: { tagId: "tag-1" },
        localEffect: { kind: "tag.create", tagId: "tag-1" },
        sequence: 1,
      }),
      operation({
        commandId: "cmd-update",
        type: "tag.update",
        intent: { tagId: "tag-1" },
        localEffect: { kind: "tag.update", tagId: "tag-1", set: { name: "A" } },
        sequence: 2,
      }),
    ];
    const draft = buildTagDeleteDraft({
      tagId: "tag-1",
      commandId: "cmd-delete",
      current: { id: "tag-1", name: "A", description: "", color: "", icon: "" },
      operations: tagOperations,
    });
    expect(draft.dependsOn).toEqual(["cmd-create", "cmd-update"]);
    expect(draft.intent).toEqual({
      tagId: "tag-1",
      expectedVersion: {
        $bind: {
          commandId: "cmd-update",
          records: "tags",
          recordId: "tag-1",
          field: "version",
        },
      },
    });
    expect(draft.localEffect).toMatchObject({
      kind: "tag.delete",
      tagId: "tag-1",
    });

    const typeDelete = buildEntityTypeDeleteDraft({
      entityTypeId: "type-1",
      commandId: "cmd-type-delete",
      current: {
        id: "type-1",
        name: "Gadget",
        isLocation: false,
        icon: "",
        defaultTemplateId: null,
        version: "ver_current",
      },
      operations: [],
    });
    expect(typeDelete.intent).toEqual({
      entityTypeId: "type-1",
      expectedVersion: "ver_current",
    });
    expect(typeDelete.dependsOn).toEqual([]);
  });

  test("builds entity type addressed updates and clears default template", () => {
    const draft = buildEntityTypeUpdateDraft(
      {
        entityTypeId: "type-1",
        commandId: "cmd-type-update",
        current: {
          id: "type-1",
          name: "Gadget",
          isLocation: false,
          icon: "wrench",
          defaultTemplateId: "template-1",
        },
        values: {
          name: "Gadget",
          isLocation: true,
          icon: "wrench",
          defaultTemplateId: null,
        },
      },
      []
    );
    expect(draft).toMatchObject({
      type: "entityType.update",
      intent: {
        entityTypeId: "type-1",
        set: { isLocation: true, defaultTemplateId: null },
        expected: { isLocation: false, defaultTemplateId: "template-1" },
      },
      localEffect: {
        kind: "entityType.update",
        entityTypeId: "type-1",
        set: { isLocation: true, defaultTemplateId: null },
      },
    });
  });
});
