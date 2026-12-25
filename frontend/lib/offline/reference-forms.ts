import type { OfflineCommandEnvelope, OfflineOperationDraft, StoredOfflineOperation } from "./write-queue";

export const NIL_UUID = "00000000-0000-0000-0000-000000000000";

export interface TagRecordInput {
  id: string;
  parentId?: string | null;
  name: string;
  description: string;
  color: string;
  icon: string;
  version?: string;
}

export interface TagWriteValues {
  name: string;
  description: string;
  color: string;
  icon: string;
  parentId?: string | null;
}

export interface EntityTypeRecordInput {
  id: string;
  name: string;
  description?: string;
  isLocation: boolean;
  icon: string;
  defaultTemplateId?: string | null;
  version?: string;
}

export interface EntityTypeWriteValues {
  name: string;
  isLocation: boolean;
  icon: string;
  defaultTemplateId?: string | null;
}

export interface PendingRecordDependencies {
  dependsOn: string[];
  /** Latest pending create/update command whose result returns the record version. */
  versionBindCommandId: string | null;
}

export function normalizeReferenceParentId(parentId: string | null | undefined): string {
  if (typeof parentId !== "string" || parentId.length === 0 || parentId === NIL_UUID) {
    return NIL_UUID;
  }
  return parentId;
}

export function normalizeTemplateId(templateId: string | null | undefined): string | null {
  if (typeof templateId !== "string" || templateId.length === 0 || templateId === NIL_UUID) {
    return null;
  }
  return templateId;
}

function operationTargetsTag(operation: StoredOfflineOperation, tagId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return (
    effect.tag?.id === tagId ||
    effect.tagId === tagId ||
    intent.tagId === tagId ||
    (operation.type === "tag.create" && effect.tagId === undefined && effect.tag?.id === tagId)
  );
}

function operationTargetsEntityType(operation: StoredOfflineOperation, typeId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return effect.entityType?.id === typeId || effect.entityTypeId === typeId || intent.entityTypeId === typeId;
}

/**
 * Order a tag edit/delete after earlier non-accepted commands on the same tag.
 * The server compares field expectations and versions against current rows, so
 * later local edits must wait for the earlier command result.
 */
export function pendingTagDependencies(
  operations: readonly StoredOfflineOperation[],
  tagId: string
): PendingRecordDependencies {
  const ordered = [...operations]
    .filter(operation => operation.status !== "accepted" && operationTargetsTag(operation, tagId))
    .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
  const dependsOn: string[] = [];
  let versionBindCommandId: string | null = null;
  for (const operation of ordered) {
    if (!dependsOn.includes(operation.commandId)) {
      dependsOn.push(operation.commandId);
    }
    if (operation.type === "tag.create" || operation.type === "tag.update") {
      versionBindCommandId = operation.commandId;
    }
  }
  return { dependsOn, versionBindCommandId };
}

export function pendingEntityTypeDependencies(
  operations: readonly StoredOfflineOperation[],
  entityTypeId: string
): PendingRecordDependencies {
  const ordered = [...operations]
    .filter(operation => operation.status !== "accepted" && operationTargetsEntityType(operation, entityTypeId))
    .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
  const dependsOn: string[] = [];
  let versionBindCommandId: string | null = null;
  for (const operation of ordered) {
    if (!dependsOn.includes(operation.commandId)) {
      dependsOn.push(operation.commandId);
    }
    if (operation.type === "entityType.create" || operation.type === "entityType.update") {
      versionBindCommandId = operation.commandId;
    }
  }
  return { dependsOn, versionBindCommandId };
}

function versionBind(
  records: "tags" | "entityTypes",
  commandId: string,
  recordId: string
): OfflineCommandEnvelope["payload"] {
  return {
    $bind: {
      commandId,
      records,
      recordId,
      field: "version",
    },
  };
}

export function buildTagCreateDraft(
  input: TagWriteValues & { tagId: string; commandId: string }
): OfflineOperationDraft {
  const parentId = normalizeReferenceParentId(input.parentId);
  const intent: Record<string, unknown> = {
    tagId: input.tagId,
    name: input.name,
    description: input.description,
    color: input.color,
    icon: input.icon,
    parentId: parentId === NIL_UUID ? null : parentId,
  };
  return {
    commandId: input.commandId,
    type: "tag.create",
    intent,
    localEffect: {
      kind: "tag.create",
      tagId: input.tagId,
      tag: {
        id: input.tagId,
        parentId,
        name: input.name,
        description: input.description,
        color: input.color,
        icon: input.icon,
      },
    },
  };
}

export function buildTagUpdateDraft(
  input: {
    tagId: string;
    commandId: string;
    current: TagRecordInput;
    values: Partial<TagWriteValues>;
  },
  operations: readonly StoredOfflineOperation[] = []
): OfflineOperationDraft | null {
  const set: Record<string, unknown> = {};
  const expected: Record<string, unknown> = {};
  if (input.values.name !== undefined && input.values.name !== input.current.name) {
    set.name = input.values.name;
    expected.name = input.current.name;
  }
  if (input.values.description !== undefined && input.values.description !== input.current.description) {
    set.description = input.values.description;
    expected.description = input.current.description;
  }
  if (input.values.color !== undefined && input.values.color !== input.current.color) {
    set.color = input.values.color;
    expected.color = input.current.color;
  }
  if (input.values.icon !== undefined && input.values.icon !== input.current.icon) {
    set.icon = input.values.icon;
    expected.icon = input.current.icon;
  }
  if (input.values.parentId !== undefined) {
    const currentParent = normalizeReferenceParentId(input.current.parentId);
    const nextParent = normalizeReferenceParentId(input.values.parentId);
    if (nextParent !== currentParent) {
      set.parentId = nextParent;
      expected.parentId = currentParent;
    }
  }
  if (Object.keys(set).length === 0) {
    return null;
  }
  const dependencies = pendingTagDependencies(operations, input.tagId);
  return {
    commandId: input.commandId,
    type: "tag.update",
    intent: { tagId: input.tagId, set, expected },
    localEffect: { kind: "tag.update", tagId: input.tagId, set, expected },
    dependsOn: dependencies.dependsOn,
  };
}

export function buildTagDeleteDraft(input: {
  tagId: string;
  commandId: string;
  current: TagRecordInput;
  operations?: readonly StoredOfflineOperation[];
}): OfflineOperationDraft {
  const dependencies = pendingTagDependencies(input.operations ?? [], input.tagId);
  const expectedVersion =
    dependencies.versionBindCommandId !== null
      ? versionBind("tags", dependencies.versionBindCommandId, input.tagId)
      : input.current.version;
  return {
    commandId: input.commandId,
    type: "tag.delete",
    intent: {
      tagId: input.tagId,
      ...(expectedVersion !== undefined ? { expectedVersion } : {}),
    },
    localEffect: {
      kind: "tag.delete",
      tagId: input.tagId,
      tag: {
        id: input.tagId,
        parentId: normalizeReferenceParentId(input.current.parentId),
        name: input.current.name,
        description: input.current.description,
        color: input.current.color,
        icon: input.current.icon,
      },
    },
    dependsOn: dependencies.dependsOn,
  };
}

export function buildEntityTypeCreateDraft(
  input: EntityTypeWriteValues & { entityTypeId: string; commandId: string }
): OfflineOperationDraft {
  const defaultTemplateId = normalizeTemplateId(input.defaultTemplateId);
  return {
    commandId: input.commandId,
    type: "entityType.create",
    intent: {
      entityTypeId: input.entityTypeId,
      name: input.name,
      isLocation: input.isLocation,
      icon: input.icon,
      defaultTemplateId,
    },
    localEffect: {
      kind: "entityType.create",
      entityTypeId: input.entityTypeId,
      entityType: {
        id: input.entityTypeId,
        description: "",
        name: input.name,
        isLocation: input.isLocation,
        icon: input.icon,
        defaultTemplateId,
      },
    },
  };
}

export function buildEntityTypeUpdateDraft(
  input: {
    entityTypeId: string;
    commandId: string;
    current: EntityTypeRecordInput;
    values: Partial<EntityTypeWriteValues>;
  },
  operations: readonly StoredOfflineOperation[] = []
): OfflineOperationDraft | null {
  const set: Record<string, unknown> = {};
  const expected: Record<string, unknown> = {};
  if (input.values.name !== undefined && input.values.name !== input.current.name) {
    set.name = input.values.name;
    expected.name = input.current.name;
  }
  if (input.values.icon !== undefined && input.values.icon !== input.current.icon) {
    set.icon = input.values.icon;
    expected.icon = input.current.icon;
  }
  if (input.values.isLocation !== undefined && input.values.isLocation !== input.current.isLocation) {
    set.isLocation = input.values.isLocation;
    expected.isLocation = input.current.isLocation;
  }
  if (input.values.defaultTemplateId !== undefined) {
    const currentTemplate = normalizeTemplateId(input.current.defaultTemplateId);
    const nextTemplate = normalizeTemplateId(input.values.defaultTemplateId);
    if (nextTemplate !== currentTemplate) {
      set.defaultTemplateId = nextTemplate;
      expected.defaultTemplateId = currentTemplate;
    }
  }
  if (Object.keys(set).length === 0) {
    return null;
  }
  const dependencies = pendingEntityTypeDependencies(operations, input.entityTypeId);
  return {
    commandId: input.commandId,
    type: "entityType.update",
    intent: { entityTypeId: input.entityTypeId, set, expected },
    localEffect: {
      kind: "entityType.update",
      entityTypeId: input.entityTypeId,
      set,
      expected,
    },
    dependsOn: dependencies.dependsOn,
  };
}

export function buildEntityTypeDeleteDraft(input: {
  entityTypeId: string;
  commandId: string;
  current: EntityTypeRecordInput;
  operations?: readonly StoredOfflineOperation[];
}): OfflineOperationDraft {
  const dependencies = pendingEntityTypeDependencies(input.operations ?? [], input.entityTypeId);
  const expectedVersion =
    dependencies.versionBindCommandId !== null
      ? versionBind("entityTypes", dependencies.versionBindCommandId, input.entityTypeId)
      : input.current.version;
  return {
    commandId: input.commandId,
    type: "entityType.delete",
    intent: {
      entityTypeId: input.entityTypeId,
      ...(expectedVersion !== undefined ? { expectedVersion } : {}),
    },
    localEffect: {
      kind: "entityType.delete",
      entityTypeId: input.entityTypeId,
      entityType: {
        id: input.entityTypeId,
        description: input.current.description ?? "",
        name: input.current.name,
        isLocation: input.current.isLocation,
        icon: input.current.icon,
        defaultTemplateId: normalizeTemplateId(input.current.defaultTemplateId),
      },
    },
    dependsOn: dependencies.dependsOn,
  };
}
