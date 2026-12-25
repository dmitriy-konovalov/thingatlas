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
  return effect.tag?.id === tagId || effect.tagId === tagId || intent.tagId === tagId;
}

function operationTargetsEntityType(operation: StoredOfflineOperation, typeId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return effect.entityType?.id === typeId || effect.entityTypeId === typeId || intent.entityTypeId === typeId;
}

function operationTargetsEntityId(operation: StoredOfflineOperation, entityId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return (
    effect.entity?.id === entityId ||
    effect.entityId === entityId ||
    effect.newEntityId === entityId ||
    intent.entityId === entityId ||
    intent.newEntityId === entityId
  );
}

function appendDependencies(target: string[], extra: readonly string[]): string[] {
  for (const commandId of extra) {
    if (commandId && !target.includes(commandId)) {
      target.push(commandId);
    }
  }
  return target;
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

function fieldBind(
  records: "tags" | "entityTypes",
  commandId: string,
  recordId: string,
  field: string,
  literal: unknown
): unknown {
  // $bind cannot resolve null fields (for example a cleared defaultTemplateId),
  // so nullable literals stay literal and are backed by the ordered dependency.
  if (literal === null || literal === undefined) {
    return literal;
  }
  return {
    $bind: {
      commandId,
      records,
      recordId,
      field,
    },
  };
}

export function buildTagCreateDraft(
  input: TagWriteValues & { tagId: string; commandId: string },
  operations: readonly StoredOfflineOperation[] = []
): OfflineOperationDraft {
  const parentId = normalizeReferenceParentId(input.parentId);
  const dependsOn =
    parentId === NIL_UUID
      ? []
      : pendingTagDependencies(operations, parentId).dependsOn.filter(commandId => commandId !== input.commandId);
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
    dependsOn,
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
  const dependsOn = dependencies.dependsOn.filter(commandId => commandId !== input.commandId);
  if (typeof set.parentId === "string") {
    const nextParent = normalizeReferenceParentId(set.parentId);
    if (nextParent !== NIL_UUID && nextParent !== normalizeReferenceParentId(input.current.parentId)) {
      appendDependencies(dependsOn, pendingTagDependencies(operations, nextParent).dependsOn);
    }
  }
  const intentExpected: Record<string, unknown> = { ...expected };
  if (dependencies.versionBindCommandId) {
    for (const field of Object.keys(set)) {
      intentExpected[field] = fieldBind("tags", dependencies.versionBindCommandId, input.tagId, field, expected[field]);
    }
  }
  return {
    commandId: input.commandId,
    type: "tag.update",
    intent: { tagId: input.tagId, set, expected: intentExpected },
    localEffect: { kind: "tag.update", tagId: input.tagId, set, expected },
    dependsOn,
  };
}

export function buildTagDeleteDraft(input: {
  tagId: string;
  commandId: string;
  current: TagRecordInput;
  operations?: readonly StoredOfflineOperation[];
}): OfflineOperationDraft | null {
  const operations = input.operations ?? [];
  const dependencies = pendingTagDependencies(operations, input.tagId);
  const expectedVersion =
    dependencies.versionBindCommandId !== null
      ? versionBind("tags", dependencies.versionBindCommandId, input.tagId)
      : input.current.version;
  if (expectedVersion === undefined || expectedVersion === "") {
    return null;
  }
  const dependsOn = dependencies.dependsOn.filter(commandId => commandId !== input.commandId);
  for (const operation of operations) {
    if (operation.status === "accepted" || operation.type !== "tag.create") {
      continue;
    }
    const intent = operation.intent as Record<string, unknown>;
    const parentId = normalizeReferenceParentId(
      (operation.localEffect.tag?.parentId as string | undefined) ??
        (typeof intent.parentId === "string" ? intent.parentId : undefined)
    );
    if (parentId === input.tagId) {
      appendDependencies(dependsOn, [operation.commandId]);
    }
  }
  for (const operation of operations) {
    if (operation.status === "accepted") {
      continue;
    }
    if (operation.type === "tag.update") {
      const effectParent = operation.localEffect.set?.parentId;
      const intent = operation.intent as Record<string, unknown>;
      const intentSet = intent.set as Record<string, unknown> | undefined;
      const nextParent = effectParent ?? intentSet?.parentId;
      if (typeof nextParent === "string" && normalizeReferenceParentId(nextParent) === input.tagId) {
        appendDependencies(dependsOn, [operation.commandId]);
      }
    }
    if (operation.type.startsWith("entity.")) {
      const effectAdd = operation.localEffect.tags?.add ?? [];
      const intent = operation.intent as Record<string, unknown>;
      const intentTags = intent.tags as { add?: unknown } | undefined;
      const intentAdd = Array.isArray(intentTags?.add) ? (intentTags!.add as string[]) : [];
      if (effectAdd.includes(input.tagId) || intentAdd.includes(input.tagId)) {
        appendDependencies(dependsOn, [operation.commandId]);
      }
    }
  }
  return {
    commandId: input.commandId,
    type: "tag.delete",
    intent: {
      tagId: input.tagId,
      expectedVersion,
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
    dependsOn,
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
  const intentExpected: Record<string, unknown> = { ...expected };
  if (dependencies.versionBindCommandId) {
    for (const field of Object.keys(set)) {
      intentExpected[field] = fieldBind(
        "entityTypes",
        dependencies.versionBindCommandId,
        input.entityTypeId,
        field,
        expected[field]
      );
    }
  }
  return {
    commandId: input.commandId,
    type: "entityType.update",
    intent: { entityTypeId: input.entityTypeId, set, expected: intentExpected },
    localEffect: { kind: "entityType.update", entityTypeId: input.entityTypeId, set, expected },
    dependsOn: dependencies.dependsOn.filter(commandId => commandId !== input.commandId),
  };
}

export function buildEntityTypeDeleteDraft(input: {
  entityTypeId: string;
  commandId: string;
  current: EntityTypeRecordInput;
  operations?: readonly StoredOfflineOperation[];
}): OfflineOperationDraft | null {
  const dependencies = pendingEntityTypeDependencies(input.operations ?? [], input.entityTypeId);
  const expectedVersion =
    dependencies.versionBindCommandId !== null
      ? versionBind("entityTypes", dependencies.versionBindCommandId, input.entityTypeId)
      : input.current.version;
  if (expectedVersion === undefined || expectedVersion === "") {
    return null;
  }
  return {
    commandId: input.commandId,
    type: "entityType.delete",
    intent: {
      entityTypeId: input.entityTypeId,
      expectedVersion,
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
    dependsOn: dependencies.dependsOn.filter(commandId => commandId !== input.commandId),
  };
}

export interface EntityTagPatchDraftInput {
  entityId: string;
  commandId: string;
  currentTagIds: readonly string[];
  addTagIds?: readonly string[];
  removeTagIds?: readonly string[];
  operations?: readonly StoredOfflineOperation[];
}

/**
 * Build an addressed entity.update for tag additions/removals. The whole tag
 * list is never sent, so another channel's independent tag change is kept.
 */
export function buildEntityTagPatchDraft(input: EntityTagPatchDraftInput): OfflineOperationDraft | null {
  const operations = input.operations ?? [];
  const current = new Set(input.currentTagIds);
  const remove = [...new Set(input.removeTagIds ?? [])].filter(tagId => current.has(tagId));
  const removeRequested = new Set(input.removeTagIds ?? []);
  const add = [...new Set(input.addTagIds ?? [])].filter(tagId => !current.has(tagId) && !removeRequested.has(tagId));
  if (add.length === 0 && remove.length === 0) {
    return null;
  }
  const dependsOn: string[] = [];
  for (const operation of operations) {
    if (operation.status !== "accepted" && operationTargetsEntityId(operation, input.entityId)) {
      appendDependencies(dependsOn, [operation.commandId]);
    }
  }
  for (const tagId of [...add, ...remove]) {
    appendDependencies(dependsOn, pendingTagDependencies(operations, tagId).dependsOn);
  }
  return {
    commandId: input.commandId,
    type: "entity.update",
    intent: {
      entityId: input.entityId,
      tags: { add, remove },
    },
    localEffect: {
      kind: "entity.update",
      entityId: input.entityId,
      tags: { add, remove },
    },
    dependsOn: dependsOn.filter(commandId => commandId !== input.commandId),
  };
}
