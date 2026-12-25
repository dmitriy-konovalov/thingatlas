import { isJsonRecord, type OfflineWriteSnapshot, type StoredOfflineOperation } from "./write-queue";

export type LocalReferenceKind = "entity" | "tag" | "entityType" | "template";

export type LocalReferenceMissingCode = "location_missing" | "tag_missing" | "entity_type_missing" | "template_missing";

export interface LocalReferenceRequest {
  kind: LocalReferenceKind;
  id: string;
  /** Template references need the version produced by a pending template write. */
  needsVersion?: boolean;
}

export interface LocalReferenceContext {
  snapshot: OfflineWriteSnapshot;
  operations: readonly StoredOfflineOperation[];
}

export interface LocalReferenceResolution {
  exists: boolean;
  dependencyCommandId: string | null;
  versionBind: {
    commandId: string;
    records: "templates";
    recordId: string;
    field: "version";
  } | null;
  missingCode?: LocalReferenceMissingCode;
}

/**
 * Resolves references from templates and template-created entities against the
 * local snapshot and pending queue. The adapter seam lets the local tag/type
 * work in #248 supply its own view before those commands are merged, and lets
 * tests stage local tag/type dependencies with a test adapter.
 */
export interface TemplateLocalReferenceAdapter {
  resolve(context: LocalReferenceContext, request: LocalReferenceRequest): LocalReferenceResolution;
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

function firstString(...values: unknown[]): string {
  for (const value of values) {
    if (nonEmptyString(value)) {
      return value;
    }
  }
  return "";
}

function operationTargetId(operation: StoredOfflineOperation, kind: LocalReferenceKind): string | null {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  if (kind === "entity") {
    const id =
      firstString(effect.entity?.id, effect.entityId, effect.newEntityId, intent.entityId, intent.newEntityId) ||
      (operation.type === "entity.duplicate" ? firstString(intent.sourceId) : "");
    return id || null;
  }
  if (kind === "tag") {
    const id = firstString(effect.tag?.id, effect.tagId, intent.tagId);
    return id || null;
  }
  if (kind === "entityType") {
    const id = firstString(effect.entityType?.id, effect.entityTypeId, intent.entityTypeId);
    return id || null;
  }
  const id = firstString(effect.template?.id, effect.templateId, intent.templateId);
  return id || null;
}

function latestPendingOperation(
  operations: readonly StoredOfflineOperation[],
  predicate: (operation: StoredOfflineOperation) => boolean
): StoredOfflineOperation | null {
  let latest: StoredOfflineOperation | null = null;
  for (const operation of operations) {
    if (operation.status === "accepted" || !predicate(operation)) {
      continue;
    }
    if (!latest || operation.sequence > latest.sequence) {
      latest = operation;
    }
  }
  return latest;
}

function existsInSnapshot(snapshot: OfflineWriteSnapshot, kind: LocalReferenceKind, id: string): boolean {
  switch (kind) {
    case "entity":
      return snapshot.entities.some(entity => entity.id === id);
    case "tag":
      return snapshot.tags.some(tag => tag.id === id);
    case "entityType":
      return snapshot.entityTypes.some(type => type.id === id);
    case "template":
      return (snapshot.templates ?? []).some(template => template.id === id);
  }
}

const MISSING_CODES: Record<LocalReferenceKind, LocalReferenceMissingCode> = {
  entity: "location_missing",
  tag: "tag_missing",
  entityType: "entity_type_missing",
  template: "template_missing",
};

/** Resolve against the real local view produced by the queue and overlays. */
export function createLocalReferenceAdapter(): TemplateLocalReferenceAdapter {
  return {
    resolve(context, request) {
      const exists = existsInSnapshot(context.snapshot, request.kind, request.id);
      if (!exists) {
        return {
          exists: false,
          dependencyCommandId: null,
          versionBind: null,
          missingCode: MISSING_CODES[request.kind],
        };
      }
      let pending: StoredOfflineOperation | null;
      if (request.kind === "template") {
        pending = latestPendingOperation(
          context.operations,
          operation =>
            (operation.type === "template.create" || operation.type === "template.update") &&
            operationTargetId(operation, "template") === request.id
        );
      } else if (request.kind === "entity") {
        pending = latestPendingOperation(
          context.operations,
          operation =>
            (operation.type === "entity.create" || operation.type === "entity.duplicate") &&
            operationTargetId(operation, "entity") === request.id
        );
      } else if (request.kind === "tag") {
        pending = latestPendingOperation(
          context.operations,
          operation => operation.type === "tag.create" && operationTargetId(operation, "tag") === request.id
        );
      } else {
        pending = latestPendingOperation(
          context.operations,
          operation =>
            operation.type === "entityType.create" && operationTargetId(operation, "entityType") === request.id
        );
      }
      if (!pending) {
        return { exists: true, dependencyCommandId: null, versionBind: null };
      }
      const versionBind =
        request.kind === "template" && request.needsVersion
          ? {
              commandId: pending.commandId,
              records: "templates" as const,
              recordId: request.id,
              field: "version" as const,
            }
          : null;
      return {
        exists: true,
        dependencyCommandId: pending.commandId,
        versionBind,
      };
    },
  };
}

/** True when an entity in the local snapshot has a location entity type. */
export function snapshotEntityIsLocation(snapshot: OfflineWriteSnapshot, entityId: string): boolean | null {
  const entity = snapshot.entities.find(entry => entry.id === entityId);
  if (!entity) {
    return null;
  }
  const type = snapshot.entityTypes.find(entry => entry.id === entity.entityTypeId);
  return type ? type.isLocation : null;
}
