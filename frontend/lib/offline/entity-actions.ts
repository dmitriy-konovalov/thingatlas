import { createUuid } from "../api/idempotency";
import {
  buildEntityMoveDraft,
  buildEntityUpdateDraft,
  collectEntityDependencyCommandIds,
  offlineOperationEntityId,
  type OfflineEntityDraftOptions,
  type OfflineEntityMoveValues,
  type OfflineEntityUpdateValues,
} from "./entity-forms";
import type {
  OfflineLocalEffect,
  OfflineOperationDraft,
  OfflineWriteEntity,
  OfflineWriteSnapshot,
  StoredOfflineOperation,
} from "./write-queue";

export interface EntityActionContext {
  snapshot: OfflineWriteSnapshot;
  operations: readonly StoredOfflineOperation[];
}

export interface EntityVersionBind {
  commandId: string;
  records: "entities";
  recordId: string;
  field: "version";
}

export interface PendingEntityDependencies {
  dependsOn: string[];
  versionBind: EntityVersionBind | null;
}

const ENTITY_VERSION_RECORD_TYPES = new Set([
  "entity.create",
  "entity.createFromTemplate",
  "entity.duplicate",
  "entity.update",
  "entity.move",
]);

function uniqueStrings(values: readonly (string | null | undefined)[]): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const value of values) {
    if (typeof value !== "string" || value.length === 0 || seen.has(value)) {
      continue;
    }
    seen.add(value);
    result.push(value);
  }
  return result;
}

function bindValue(bind: EntityVersionBind): Record<string, unknown> {
  return {
    $bind: {
      commandId: bind.commandId,
      records: bind.records,
      recordId: bind.recordId,
      field: bind.field,
    },
  };
}

function sortedOperations(operations: readonly StoredOfflineOperation[]): StoredOfflineOperation[] {
  return [...operations].sort(
    (left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId)
  );
}

/**
 * Pending entity commands that must be accepted before a command comparing the
 * whole record (delete/duplicate) or waiting for the record to exist can run.
 * Independent field edits do not block addressed moves or field updates; those
 * collect only overlapping edits through collectEntityDependencyCommandIds.
 */
export function pendingEntityDependencies(context: EntityActionContext, entityId: string): PendingEntityDependencies {
  const dependsOn: string[] = [];
  let latestVersionOperation: StoredOfflineOperation | null = null;
  for (const operation of sortedOperations(context.operations)) {
    if (operation.status === "accepted") {
      continue;
    }
    if (operation.type === "entity.delete") {
      continue;
    }
    if (offlineOperationEntityId(operation) !== entityId) {
      continue;
    }
    if (!dependsOn.includes(operation.commandId)) {
      dependsOn.push(operation.commandId);
    }
    if (ENTITY_VERSION_RECORD_TYPES.has(operation.type)) {
      latestVersionOperation = operation;
    }
  }
  return {
    dependsOn,
    versionBind: latestVersionOperation
      ? {
          commandId: latestVersionOperation.commandId,
          records: "entities",
          recordId: entityId,
          field: "version",
        }
      : null,
  };
}

function findEntity(context: EntityActionContext, entityId: string): OfflineWriteEntity | null {
  return context.snapshot.entities.find(entity => entity.id === entityId) ?? null;
}

export interface EntityActionDraftOptions extends OfflineEntityDraftOptions {
  batchId?: string | null;
  /** Emit at least one addressed comparison for a bulk no-op record so the server can return unchanged. */
  allowUnchanged?: boolean;
}

/**
 * Addressed card update (scalars, tags, custom fields) with dependencies only
 * for overlapping pending edits, local tag/type/entity creations and required
 * field values.
 */
export function buildEntityUpdateActionDraft(
  entityId: string,
  context: EntityActionContext,
  values: OfflineEntityUpdateValues,
  options: EntityActionDraftOptions = {}
): OfflineOperationDraft | null {
  const base = findEntity(context, entityId);
  if (!base) {
    return null;
  }
  const draft = buildEntityUpdateDraft(entityId, base, values, options);
  if (!draft) {
    return null;
  }
  const localEffect = draft.localEffect;
  const dependsOn = collectEntityDependencyCommandIds(context.operations, {
    entityId,
    tagIds: [...(localEffect.tags?.add ?? []), ...(localEffect.tags?.remove ?? [])],
    effect: localEffect,
  });
  return {
    ...draft,
    batchId: options.batchId ?? null,
    dependsOn: uniqueStrings([...(options.dependsOn ?? []), ...dependsOn]),
  };
}

export interface EntityMoveActionValues extends OfflineEntityMoveValues {
  syncChildEntityLocations?: boolean;
}

function directChildrenWithLocationOverrides(context: EntityActionContext, entityId: string): OfflineWriteEntity[] {
  return context.snapshot.entities.filter(child => child.parentId === entityId && child.locationId !== null);
}

/**
 * Placement/type move command. When the effective sync flag is set, every
 * direct child holding a location override is frozen with its version in the
 * explicit children list, and locally created children bind their version from
 * the accepted creation result.
 */
export function buildEntityMoveActionDraft(
  entityId: string,
  context: EntityActionContext,
  values: EntityMoveActionValues,
  options: EntityActionDraftOptions = {}
): OfflineOperationDraft | null {
  const base = findEntity(context, entityId);
  if (!base) {
    return null;
  }
  let draft = buildEntityMoveDraft(entityId, base, values, options);
  if (!draft) {
    if (!options.allowUnchanged) {
      return null;
    }
    const current = {
      parentId: base.parentId ?? null,
      locationId: base.locationId ?? null,
      entityTypeId: base.entityTypeId ?? null,
      syncChildEntityLocations: Boolean(base.syncChildEntityLocations),
    };
    const next = {
      parentId: values.parentId === undefined ? current.parentId : values.parentId,
      locationId: values.locationId === undefined ? current.locationId : values.locationId,
      entityTypeId: values.entityTypeId === undefined ? current.entityTypeId : values.entityTypeId,
      syncChildEntityLocations:
        values.syncChildEntityLocations === undefined
          ? current.syncChildEntityLocations
          : values.syncChildEntityLocations,
    };
    const unchangedSet: Record<string, unknown> = {};
    for (const key of ["parentId", "locationId", "entityTypeId", "syncChildEntityLocations"] as const) {
      if (values[key] !== undefined) {
        unchangedSet[key] = next[key];
      }
    }
    if (Object.keys(unchangedSet).length === 0) {
      return null;
    }
    draft = {
      commandId: options.commandId ?? (options.createId ?? createUuid)(),
      batchId: options.batchId ?? null,
      type: "entity.move",
      intent: { entityId, set: unchangedSet, expected: current },
      localEffect: { kind: "entity.move", entityId, set: unchangedSet },
      dependsOn: uniqueStrings([...(options.dependsOn ?? [])]),
      resolvedWire: null,
      outgoingFileIds: [],
    };
  }
  const effectiveSync =
    values.syncChildEntityLocations === undefined
      ? Boolean(base.syncChildEntityLocations)
      : Boolean(values.syncChildEntityLocations);
  const extraDependencies: string[] = [];
  const children: Array<{ id: string; version: unknown }> = [];
  if (effectiveSync) {
    for (const child of directChildrenWithLocationOverrides(context, entityId)) {
      const childDependencies = pendingEntityDependencies(context, child.id);
      let version: unknown;
      if (childDependencies.versionBind) {
        version = bindValue(childDependencies.versionBind);
      } else if (typeof child.version === "string" && child.version.length > 0) {
        version = child.version;
      } else {
        return null;
      }
      extraDependencies.push(...childDependencies.dependsOn);
      children.push({ id: child.id, version });
    }
  }
  const placementSet = draft.localEffect.set ?? {};
  const dependsOn = collectEntityDependencyCommandIds(context.operations, {
    entityId,
    parentId: typeof placementSet.parentId === "string" ? placementSet.parentId : null,
    locationId: typeof placementSet.locationId === "string" ? placementSet.locationId : null,
    entityTypeId: typeof placementSet.entityTypeId === "string" ? placementSet.entityTypeId : null,
    effect: draft.localEffect,
  });
  const intent: Record<string, unknown> = { ...draft.intent };
  if (children.length > 0) {
    intent.children = children;
  }
  const localEffect: OfflineLocalEffect = { ...draft.localEffect };
  if (children.length > 0) {
    localEffect.children = children.map(child => ({ id: child.id, version: child.version }));
  }
  return {
    ...draft,
    batchId: options.batchId ?? null,
    intent,
    localEffect,
    dependsOn: uniqueStrings([...(options.dependsOn ?? []), ...extraDependencies, ...dependsOn]),
  };
}

export interface EntityDeleteActionOptions extends OfflineEntityDraftOptions {
  batchId?: string | null;
}

export function buildEntityDeleteDraft(
  entityId: string,
  context: EntityActionContext,
  options: EntityDeleteActionOptions = {}
): OfflineOperationDraft | null {
  const base = findEntity(context, entityId);
  if (!base) {
    return null;
  }
  const dependencies = pendingEntityDependencies(context, entityId);
  const expectedVersion = dependencies.versionBind
    ? bindValue(dependencies.versionBind)
    : typeof base.version === "string" && base.version.length > 0
      ? base.version
      : null;
  if (!expectedVersion) {
    return null;
  }
  const commandId = options.commandId ?? (options.createId ?? createUuid)();
  return {
    commandId,
    batchId: options.batchId ?? null,
    type: "entity.delete",
    intent: {
      entityId,
      expectedVersion,
    },
    localEffect: {
      kind: "entity.delete",
      entityId,
      name: base.name,
    },
    dependsOn: uniqueStrings([...(options.dependsOn ?? []), ...dependencies.dependsOn]),
    resolvedWire: null,
    outgoingFileIds: [],
  };
}

export interface EntityDuplicateValues {
  newEntityId?: string;
  copyPrefix?: string;
  copyAttachments?: boolean;
  copyMaintenance?: boolean;
  copyCustomFields?: boolean;
}

export interface EntityDuplicateActionOptions extends OfflineEntityDraftOptions {
  batchId?: string | null;
}

export function buildEntityDuplicateDraft(
  sourceId: string,
  context: EntityActionContext,
  values: EntityDuplicateValues = {},
  options: EntityDuplicateActionOptions = {}
): OfflineOperationDraft | null {
  const source = findEntity(context, sourceId);
  if (!source) {
    return null;
  }
  const dependencies = pendingEntityDependencies(context, sourceId);
  const expectedVersion = dependencies.versionBind
    ? bindValue(dependencies.versionBind)
    : typeof source.version === "string" && source.version.length > 0
      ? source.version
      : null;
  if (!expectedVersion) {
    return null;
  }
  const createId = options.createId ?? createUuid;
  const newEntityId = values.newEntityId ?? options.commandId ?? createId();
  const copyPrefix = values.copyPrefix === undefined ? "Copy of " : values.copyPrefix;
  const copyAttachments = Boolean(values.copyAttachments);
  const copyMaintenance = Boolean(values.copyMaintenance);
  const copyCustomFields = Boolean(values.copyCustomFields);
  return {
    commandId: options.commandId ?? createId(),
    batchId: options.batchId ?? null,
    type: "entity.duplicate",
    intent: {
      sourceId,
      expectedVersion,
      newEntityId,
      copyPrefix,
      copyAttachments,
      copyMaintenance,
      copyCustomFields,
    },
    localEffect: {
      kind: "entity.duplicate",
      sourceId,
      newEntityId,
      copyPrefix,
      copyAttachments,
      copyMaintenance,
      copyCustomFields,
    },
    dependsOn: uniqueStrings([...(options.dependsOn ?? []), ...dependencies.dependsOn]),
    resolvedWire: null,
    outgoingFileIds: [],
  };
}

export type EntityBatchAction =
  | { kind: "delete" }
  | { kind: "move"; values: EntityMoveActionValues }
  | { kind: "tags"; add: readonly string[]; remove: readonly string[] }
  | { kind: "duplicate"; values: EntityDuplicateValues };

export interface EntityBatchBuildOptions {
  batchId: string;
  commandIdFactory?: () => string;
  entityIdFactory?: () => string;
  copyPrefix?: string;
  copyAttachments?: boolean;
  copyMaintenance?: boolean;
  copyCustomFields?: boolean;
}

export interface EntityBatchBuildResult {
  drafts: OfflineOperationDraft[];
  skipped: string[];
}

/** Command type shared by one bulk action kind. */
export function entityBatchCommandType(action: EntityBatchAction): string {
  switch (action.kind) {
    case "delete":
      return "entity.delete";
    case "move":
      return "entity.move";
    case "tags":
      return "entity.update";
    case "duplicate":
      return "entity.duplicate";
  }
}

/**
 * Freeze the selected entity IDs and their current base records into one
 * independent command per selected record with a shared batchId. Records added
 * or selected after this call are never included.
 */
export function buildEntityBatchDrafts(
  selectedIds: readonly string[],
  context: EntityActionContext,
  action: EntityBatchAction,
  options: EntityBatchBuildOptions
): EntityBatchBuildResult {
  const createId = options.commandIdFactory ?? createUuid;
  const drafts: OfflineOperationDraft[] = [];
  const skipped: string[] = [];
  const frozenIds = uniqueStrings(selectedIds);
  const frozenContext: EntityActionContext = {
    snapshot: context.snapshot,
    operations: context.operations,
  };
  for (const entityId of frozenIds) {
    const base = findEntity(frozenContext, entityId);
    if (!base) {
      skipped.push(entityId);
      continue;
    }
    let draft: OfflineOperationDraft | null;
    if (action.kind === "delete") {
      draft = buildEntityDeleteDraft(entityId, frozenContext, {
        commandId: createId(),
        batchId: options.batchId,
      });
    } else if (action.kind === "move") {
      draft = buildEntityMoveActionDraft(entityId, frozenContext, action.values, {
        commandId: createId(),
        batchId: options.batchId,
        allowUnchanged: true,
      });
    } else if (action.kind === "tags") {
      const add = uniqueStrings(action.add);
      const remove = uniqueStrings(action.remove).filter(tagId => !add.includes(tagId));
      if (add.length === 0 && remove.length === 0) {
        draft = null;
      } else {
        const dependsOn = collectEntityDependencyCommandIds(frozenContext.operations, {
          entityId,
          tagIds: [...add, ...remove],
        });
        draft = {
          commandId: createId(),
          batchId: options.batchId,
          type: "entity.update",
          intent: {
            entityId,
            tags: { add, remove },
          },
          localEffect: {
            kind: "entity.update",
            entityId,
            tags: { add, remove },
          },
          dependsOn,
          resolvedWire: null,
          outgoingFileIds: [],
        };
      }
    } else {
      draft = buildEntityDuplicateDraft(
        entityId,
        frozenContext,
        {
          newEntityId: (options.entityIdFactory ?? createId)(),
          copyPrefix: options.copyPrefix,
          copyAttachments: options.copyAttachments,
          copyMaintenance: options.copyMaintenance,
          copyCustomFields: options.copyCustomFields,
        },
        { commandId: createId(), batchId: options.batchId }
      );
    }
    if (!draft) {
      skipped.push(entityId);
      continue;
    }
    drafts.push(draft);
  }
  return { drafts, skipped };
}
