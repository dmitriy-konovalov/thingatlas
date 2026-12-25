import type { OfflineWritePauseReason } from "./types";
import {
  isJsonRecord,
  type OfflineCommandResult,
  type OfflineLocalEffect,
  type OfflineOperationDraft,
  type OfflineResultRecords,
  type OfflineWriteSnapshot,
  type StoredOfflineOperation,
} from "./write-queue";

export type OfflineQueueCategory = "sign_in" | "waiting" | "compare" | "decide";

export interface OfflineQueueCategoryCounts {
  signIn: number;
  waiting: number;
  compare: number;
  decide: number;
  total: number;
}

export function emptyQueueCategoryCounts(): OfflineQueueCategoryCounts {
  return { signIn: 0, waiting: 0, compare: 0, decide: 0, total: 0 };
}

/**
 * Classify one non-accepted operation into the four user-facing outcomes:
 * sign-in needed, waiting to send, comparison, or a decision.
 */
export function queueCategoryFor(
  operation: Pick<StoredOfflineOperation, "status" | "lastError">,
  writePausedReason: OfflineWritePauseReason = null
): OfflineQueueCategory | null {
  if (operation.status === "accepted") {
    return null;
  }
  if (operation.status === "conflict") {
    return "compare";
  }
  if (operation.status === "requires_review") {
    return "decide";
  }
  if (operation.lastError?.code === "session_unverified" || writePausedReason === "session_unverified") {
    return "sign_in";
  }
  return "waiting";
}

export function countQueueCategories(
  operations: readonly Pick<StoredOfflineOperation, "status" | "lastError">[],
  writePausedReason: OfflineWritePauseReason = null
): OfflineQueueCategoryCounts {
  const counts = emptyQueueCategoryCounts();
  for (const operation of operations) {
    const category = queueCategoryFor(operation, writePausedReason);
    if (!category) {
      continue;
    }
    counts.total += 1;
    if (category === "sign_in") counts.signIn += 1;
    else if (category === "compare") counts.compare += 1;
    else if (category === "decide") counts.decide += 1;
    else counts.waiting += 1;
  }
  return counts;
}

export interface OfflineOperationTarget {
  recordType: "entity" | "tag" | "entityType" | "template" | "maintenanceEntry" | "attachment";
  recordId: string;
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

export function operationTarget(operation: StoredOfflineOperation): OfflineOperationTarget | null {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  const type = operation.type;

  if (type.startsWith("entity.")) {
    const recordId = firstString(
      effect.entity?.id,
      effect.entityId,
      effect.newEntityId,
      intent.entityId,
      intent.newEntityId,
      intent.sourceId
    );
    return recordId ? { recordType: "entity", recordId } : null;
  }
  if (type.startsWith("tag.")) {
    const recordId = firstString(effect.tag?.id, effect.tagId, intent.tagId);
    return recordId ? { recordType: "tag", recordId } : null;
  }
  if (type.startsWith("entityType.")) {
    const recordId = firstString(effect.entityType?.id, effect.entityTypeId, intent.entityTypeId);
    return recordId ? { recordType: "entityType", recordId } : null;
  }
  if (type.startsWith("template.")) {
    const recordId = firstString(effect.template?.id, effect.templateId, intent.templateId);
    return recordId ? { recordType: "template", recordId } : null;
  }
  if (type.startsWith("maintenance.")) {
    const recordId = firstString(effect.maintenanceEntry?.id, effect.maintenanceId, intent.maintenanceId, intent.id);
    return recordId ? { recordType: "maintenanceEntry", recordId } : null;
  }
  if (type.startsWith("attachment.")) {
    const recordId = firstString(effect.attachment?.id, effect.attachmentId, intent.attachmentId);
    return recordId ? { recordType: "attachment", recordId } : null;
  }
  return null;
}

function resultEntityList(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  useResultCurrent: boolean
) {
  const current = useResultCurrent ? operation.result?.current : undefined;
  return current?.entities ?? snapshot?.entities ?? [];
}

function resultRecordList<T extends { id: string }>(
  current: OfflineResultRecords | undefined,
  key: string,
  fallback: T[] | undefined
): T[] {
  const records = current?.[key];
  return Array.isArray(records) ? (records as T[]) : (fallback ?? []);
}

export function findAuthoritativeRecord(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  useResultCurrent = true
): Record<string, unknown> | null {
  const target = operationTarget(operation);
  if (!target) {
    return null;
  }
  const current = useResultCurrent ? operation.result?.current : undefined;
  if (target.recordType === "attachment") {
    const entities = resultEntityList(operation, snapshot, useResultCurrent);
    for (const entity of entities) {
      const attachment = entity.attachments?.find(entry => entry.id === target.recordId);
      if (attachment) {
        return attachment as unknown as Record<string, unknown>;
      }
    }
    return null;
  }
  if (target.recordType === "entity") {
    return (
      (resultEntityList(operation, snapshot, useResultCurrent).find(
        entity => entity.id === target.recordId
      ) as unknown as Record<string, unknown>) ?? null
    );
  }
  const lists: Record<string, unknown> = {
    tag: resultRecordList(current, "tags", snapshot?.tags),
    entityType: resultRecordList(current, "entityTypes", snapshot?.entityTypes),
    template: resultRecordList(current, "templates", snapshot?.templates),
    maintenanceEntry: resultRecordList(current, "maintenanceEntries", snapshot?.maintenanceEntries),
  };
  const list = lists[target.recordType];
  if (!Array.isArray(list)) {
    return null;
  }
  return (list.find((entry: { id: string }) => entry.id === target.recordId) as Record<string, unknown>) ?? null;
}

export function operationRecordName(operation: StoredOfflineOperation, snapshot: OfflineWriteSnapshot | null): string {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  const candidate =
    effect.entity?.name ??
    effect.tag?.name ??
    effect.entityType?.name ??
    effect.template?.name ??
    effect.maintenanceEntry?.name ??
    effect.attachment?.title ??
    (nonEmptyString(intent.name) ? intent.name : undefined) ??
    (nonEmptyString(intent.title) ? intent.title : undefined);
  if (candidate) {
    return candidate;
  }
  const target = operationTarget(operation);
  if (!target) {
    return "";
  }
  const record = findAuthoritativeRecord(operation, snapshot, false);
  if (record) {
    for (const key of ["name", "title"]) {
      if (nonEmptyString(record[key])) {
        return record[key] as string;
      }
    }
    if (isJsonRecord(record.entity) && nonEmptyString(record.entity.name)) {
      return record.entity.name;
    }
  }
  if (operation.type.startsWith("entity.") && target.recordId) {
    const entity = snapshot?.entities.find(item => item.id === target.recordId);
    if (entity?.name) {
      return entity.name;
    }
  }
  if (operation.type.startsWith("maintenance.")) {
    const entry = snapshot?.maintenanceEntries?.find(item => item.id === target.recordId);
    if (entry?.name) {
      return entry.name;
    }
  }
  return target.recordId;
}

/**
 * Values the user changed locally: scalar patches for updates and the main
 * fields of local creates. Used both for comparison and for edit forms.
 */
export function operationLocalValues(operation: StoredOfflineOperation): Record<string, unknown> {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  if (isJsonRecord(effect.set) && Object.keys(effect.set).length > 0) {
    return structuredClone(effect.set);
  }
  if (isJsonRecord(intent.scalars) && isJsonRecord(intent.scalars.set)) {
    return structuredClone(intent.scalars.set);
  }
  if (isJsonRecord(intent.set)) {
    return structuredClone(intent.set);
  }
  if (effect.entity) {
    return scalarSnapshot(effect.entity as unknown as Record<string, unknown>, [
      "id",
      "version",
      "fields",
      "attachments",
      "tagIds",
    ]);
  }
  if (effect.tag) {
    return scalarSnapshot(effect.tag as unknown as Record<string, unknown>, ["id", "version"]);
  }
  if (effect.entityType) {
    return scalarSnapshot(effect.entityType as unknown as Record<string, unknown>, ["id", "version"]);
  }
  if (effect.template) {
    return scalarSnapshot(effect.template as unknown as Record<string, unknown>, ["id", "version", "fields"]);
  }
  if (effect.maintenanceEntry) {
    return scalarSnapshot(effect.maintenanceEntry as unknown as Record<string, unknown>, ["id", "version"]);
  }
  if (effect.attachment) {
    return scalarSnapshot(effect.attachment as unknown as Record<string, unknown>, ["id", "version"]);
  }
  return {};
}

function scalarSnapshot(source: Record<string, unknown>, excluded: string[]): Record<string, unknown> {
  const skipped = new Set(excluded);
  const result: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(source)) {
    if (!skipped.has(key) && (value === null || ["string", "number", "boolean"].includes(typeof value))) {
      result[key] = value;
    }
  }
  return result;
}

export interface OfflineCompareRow {
  field: string;
  local?: unknown;
  expected?: unknown;
  server?: unknown;
  currentVersion?: string | null;
}

export function operationCompareRows(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null
): OfflineCompareRow[] {
  const localValues = operationLocalValues(operation);
  const rows: OfflineCompareRow[] = [];
  const conflicts = operation.result?.conflicts ?? [];
  for (const conflict of conflicts) {
    rows.push({
      field: conflict.field,
      local: Object.hasOwn(localValues, conflict.field) ? localValues[conflict.field] : undefined,
      expected: conflict.expected,
      server: conflict.current,
      currentVersion: conflict.currentVersion ?? null,
    });
  }
  const currentRecord = findAuthoritativeRecord(operation, snapshot, true);
  for (const [field, local] of Object.entries(localValues)) {
    if (rows.some(row => row.field === field)) {
      continue;
    }
    if (!currentRecord && operation.type.endsWith(".create")) {
      continue;
    }
    rows.push({
      field,
      local,
      ...(currentRecord ? { server: currentRecord[field] } : {}),
      ...(typeof currentRecord?.version === "string" ? { currentVersion: currentRecord.version } : {}),
    });
  }
  return rows;
}

const DELETE_TYPES = new Set([
  "entity.delete",
  "tag.delete",
  "entityType.delete",
  "template.delete",
  "maintenance.delete",
  "attachment.delete",
]);

const MOVE_TYPES = new Set(["entity.move"]);

const CREATE_TYPES = new Set([
  "entity.create",
  "tag.create",
  "entityType.create",
  "template.create",
  "maintenance.create",
  "attachment.createFile",
  "attachment.createLink",
  "entity.createFromTemplate",
  "entity.duplicate",
]);

const UPDATE_TYPES = new Set([
  "entity.update",
  "tag.update",
  "entityType.update",
  "template.update",
  "maintenance.update",
  "attachment.update",
]);

export type OfflineTransferExclusion =
  "bulk" | "delete" | "move" | "unsupported" | "target_missing" | "record_exists" | "dependency_missing";

export interface OfflineTransferCandidate {
  operation: StoredOfflineOperation;
  eligible: boolean;
  /** A creation from the old queue whose outcome was never confirmed. */
  uncertainCreation: boolean;
  reason: OfflineTransferExclusion | null;
}

export type OfflineDraftBuildResult =
  | { ok: true; draft: OfflineOperationDraft }
  | { ok: false; reason: OfflineTransferExclusion | "unsupported_operation" };

export function isCreationOperationType(type: string): boolean {
  return CREATE_TYPES.has(type);
}

export function isOperationOnOldBasis(
  operation: Pick<StoredOfflineOperation, "membershipId" | "instanceEpoch">,
  basis: { membershipId: string; instanceEpoch: string } | null
): boolean {
  if (!basis) {
    return false;
  }
  return operation.membershipId !== basis.membershipId || operation.instanceEpoch !== basis.instanceEpoch;
}

export function isUncertainOldCreation(operation: StoredOfflineOperation): boolean {
  if (!isCreationOperationType(operation.type)) {
    return false;
  }
  if (operation.status === "requires_review") {
    return true;
  }
  const code = operation.lastError?.code;
  return (
    code === "outcome_unknown" ||
    code === "replay_window_closed" ||
    code === "epoch_closed" ||
    code === "receipt_closed" ||
    code === "command_id_conflict" ||
    code === "membership_changed" ||
    operation.result?.status === "outcome_unknown" ||
    operation.result?.status === "membership_changed" ||
    operation.result?.code === "command_id_conflict"
  );
}

function hasSnapshotRecord(snapshot: OfflineWriteSnapshot, recordType: string, recordId: string): boolean {
  if (recordType === "entity") return snapshot.entities.some(entity => entity.id === recordId);
  if (recordType === "tag") return snapshot.tags.some(tag => tag.id === recordId);
  if (recordType === "entityType") return snapshot.entityTypes.some(type => type.id === recordId);
  if (recordType === "template") return (snapshot.templates ?? []).some(template => template.id === recordId);
  if (recordType === "maintenanceEntry") {
    return (snapshot.maintenanceEntries ?? []).some(entry => entry.id === recordId);
  }
  if (recordType === "attachment") {
    return snapshot.entities.some(entity => entity.attachments.some(attachment => attachment.id === recordId));
  }
  return false;
}

function snapshotHasAttachment(snapshot: OfflineWriteSnapshot, attachmentId: string): boolean {
  return snapshot.entities.some(entity => entity.attachments.some(attachment => attachment.id === attachmentId));
}

function checkEntityCreateDependencies(intent: Record<string, unknown>, snapshot: OfflineWriteSnapshot): boolean {
  const entityTypeId = nonEmptyString(intent.entityTypeId) ? intent.entityTypeId : null;
  if (entityTypeId && !snapshot.entityTypes.some(type => type.id === entityTypeId)) {
    return false;
  }
  for (const key of ["parentId", "locationId"] as const) {
    const id = nonEmptyString(intent[key]) ? intent[key] : null;
    if (id && !snapshot.entities.some(entity => entity.id === id)) {
      return false;
    }
  }
  if (Array.isArray(intent.tagIds)) {
    for (const tagId of intent.tagIds) {
      if (nonEmptyString(tagId) && !snapshot.tags.some(tag => tag.id === tagId)) {
        return false;
      }
    }
  }
  return true;
}

function classifyCreateDependencies(operation: StoredOfflineOperation, snapshot: OfflineWriteSnapshot): boolean {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  if (operation.type === "entity.create") {
    const entityId = firstString(effect.entity?.id, effect.entityId, intent.entityId);
    if (!entityId || hasSnapshotRecord(snapshot, "entity", entityId)) {
      return false;
    }
    return checkEntityCreateDependencies(intent, snapshot);
  }
  if (operation.type === "tag.create") {
    const tagId = firstString(effect.tag?.id, effect.tagId, intent.tagId);
    if (!tagId || hasSnapshotRecord(snapshot, "tag", tagId)) {
      return false;
    }
    const parentId = firstString(effect.tag?.parentId, intent.parentId);
    if (parentId && parentId !== "00000000-0000-0000-0000-000000000000") {
      return snapshot.tags.some(tag => tag.id === parentId);
    }
    return true;
  }
  if (operation.type === "entityType.create") {
    const typeId = firstString(effect.entityType?.id, effect.entityTypeId, intent.entityTypeId);
    if (!typeId || hasSnapshotRecord(snapshot, "entityType", typeId)) {
      return false;
    }
    const defaultTemplateId = firstString(effect.entityType?.defaultTemplateId, intent.defaultTemplateId);
    return !defaultTemplateId || (snapshot.templates ?? []).some(template => template.id === defaultTemplateId);
  }
  if (operation.type === "template.create") {
    const templateId = firstString(effect.template?.id, effect.templateId, intent.templateId);
    if (!templateId || hasSnapshotRecord(snapshot, "template", templateId)) {
      return false;
    }
    const locationId = firstString(effect.template?.defaultLocationId, intent.defaultLocationId);
    if (locationId && !snapshot.entities.some(entity => entity.id === locationId)) {
      return false;
    }
    const tagIds = Array.isArray(effect.template?.defaultTagIds)
      ? effect.template.defaultTagIds
      : Array.isArray(intent.defaultTagIds)
        ? intent.defaultTagIds
        : [];
    return tagIds.every(tagId => !nonEmptyString(tagId) || snapshot.tags.some(tag => tag.id === tagId));
  }
  if (operation.type === "maintenance.create") {
    const maintenanceId = firstString(effect.maintenanceEntry?.id, effect.maintenanceId, intent.maintenanceId);
    const entityId = firstString(effect.entityId, effect.maintenanceEntry?.entityId, intent.entityId);
    return (
      Boolean(maintenanceId) &&
      !hasSnapshotRecord(snapshot, "maintenanceEntry", maintenanceId) &&
      Boolean(entityId) &&
      snapshot.entities.some(entity => entity.id === entityId)
    );
  }
  if (operation.type === "attachment.createFile" || operation.type === "attachment.createLink") {
    const attachmentId = firstString(effect.attachment?.id, effect.attachmentId, intent.attachmentId);
    const entityId = firstString(effect.entityId, intent.entityId);
    return (
      Boolean(attachmentId) &&
      !snapshotHasAttachment(snapshot, attachmentId) &&
      Boolean(entityId) &&
      snapshot.entities.some(entity => entity.id === entityId)
    );
  }
  if (operation.type === "entity.createFromTemplate") {
    const entityId = firstString(effect.entity?.id, effect.entityId, intent.entityId);
    const templateId = firstString(intent.templateId);
    return (
      Boolean(entityId) &&
      !hasSnapshotRecord(snapshot, "entity", entityId) &&
      Boolean(templateId) &&
      (snapshot.templates ?? []).some(template => template.id === templateId)
    );
  }
  if (operation.type === "entity.duplicate") {
    const newEntityId = firstString(effect.newEntityId, effect.entityId, intent.newEntityId);
    const sourceId = firstString(effect.sourceId, intent.sourceId);
    return (
      Boolean(newEntityId) &&
      Boolean(sourceId) &&
      !hasSnapshotRecord(snapshot, "entity", newEntityId) &&
      snapshot.entities.some(entity => entity.id === sourceId && nonEmptyString(entity.version))
    );
  }
  return false;
}

export function classifyTransferCandidate(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot
): OfflineTransferCandidate {
  const uncertainCreation = isUncertainOldCreation(operation);
  if (operation.batchId !== null && operation.batchId !== undefined) {
    return { operation, eligible: false, uncertainCreation, reason: "bulk" };
  }
  if (DELETE_TYPES.has(operation.type)) {
    return { operation, eligible: false, uncertainCreation, reason: "delete" };
  }
  if (MOVE_TYPES.has(operation.type)) {
    return { operation, eligible: false, uncertainCreation, reason: "move" };
  }
  if (CREATE_TYPES.has(operation.type)) {
    if (!classifyCreateDependencies(operation, snapshot)) {
      const target = operationTarget(operation);
      const targetExists = target ? hasSnapshotRecord(snapshot, target.recordType, target.recordId) : false;
      const idFailed = isEntityOrRecordIdPresent(operation, snapshot);
      return {
        operation,
        eligible: false,
        uncertainCreation,
        reason: targetExists || idFailed ? "record_exists" : "dependency_missing",
      };
    }
    return { operation, eligible: true, uncertainCreation, reason: null };
  }
  if (UPDATE_TYPES.has(operation.type)) {
    const target = operationTarget(operation);
    if (!target || !hasSnapshotRecord(snapshot, target.recordType, target.recordId)) {
      return { operation, eligible: false, uncertainCreation, reason: "target_missing" };
    }
    return { operation, eligible: true, uncertainCreation, reason: null };
  }
  return { operation, eligible: false, uncertainCreation, reason: "unsupported" };
}

function isEntityOrRecordIdPresent(operation: StoredOfflineOperation, snapshot: OfflineWriteSnapshot): boolean {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  if (operation.type === "maintenance.create") {
    const id = firstString(effect.maintenanceEntry?.id, effect.maintenanceId, intent.maintenanceId);
    return Boolean(id) && snapshot.maintenanceEntries?.some(entry => entry.id === id) === true;
  }
  if (operation.type === "attachment.createFile" || operation.type === "attachment.createLink") {
    const id = firstString(effect.attachment?.id, effect.attachmentId, intent.attachmentId);
    return Boolean(id) && snapshotHasAttachment(snapshot, id);
  }
  const target = operationTarget(operation);
  if (!target) {
    return false;
  }
  if (operation.type === "tag.create")
    return Boolean(target.recordId) && snapshot.tags.some(tag => tag.id === target.recordId);
  if (operation.type === "entityType.create") {
    return Boolean(target.recordId) && snapshot.entityTypes.some(type => type.id === target.recordId);
  }
  if (operation.type === "template.create") {
    return Boolean(target.recordId) && (snapshot.templates ?? []).some(template => template.id === target.recordId);
  }
  if (operation.type === "entity.create" || operation.type === "entity.createFromTemplate") {
    return Boolean(target.recordId) && snapshot.entities.some(entity => entity.id === target.recordId);
  }
  return false;
}

function rewriteBindReferences(value: unknown, commandIdMap: Map<string, string>): unknown {
  if (Array.isArray(value)) {
    return value.map(entry => rewriteBindReferences(entry, commandIdMap));
  }
  if (!isJsonRecord(value)) {
    return value;
  }
  if (isJsonRecord(value.$bind)) {
    const bind = value.$bind;
    const mapped = nonEmptyString(bind.commandId) ? commandIdMap.get(bind.commandId) : undefined;
    if (!mapped) {
      return value;
    }
    return {
      ...value,
      $bind: { ...bind, commandId: mapped },
    };
  }
  const next: Record<string, unknown> = {};
  for (const [key, entry] of Object.entries(value)) {
    next[key] = rewriteBindReferences(entry, commandIdMap);
  }
  return next;
}

function mappedDependencies(operation: StoredOfflineOperation, commandIdMap: Map<string, string>): string[] | null {
  const mapped: string[] = [];
  for (const dependencyId of operation.dependsOn ?? []) {
    const next = commandIdMap.get(dependencyId);
    if (!next) {
      return null;
    }
    mapped.push(next);
  }
  return mapped;
}

function newDraft(
  commandId: string,
  type: string,
  intent: Record<string, unknown>,
  localEffect: OfflineLocalEffect,
  dependsOn: string[],
  outgoingFileIds: string[]
): OfflineOperationDraft {
  return {
    commandId,
    batchId: null,
    type,
    intent,
    localEffect,
    dependsOn,
    resolvedWire: null,
    outgoingFileIds,
  };
}

function buildCreateDraft(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot,
  commandId: string,
  commandIdMap: Map<string, string>
): OfflineDraftBuildResult {
  if (!classifyCreateDependencies(operation, snapshot)) {
    const candidate = classifyTransferCandidate(operation, snapshot);
    return { ok: false, reason: candidate.reason ?? "dependency_missing" };
  }
  const dependsOn = mappedDependencies(operation, commandIdMap);
  if (dependsOn === null) {
    return { ok: false, reason: "dependency_missing" };
  }
  const intent = rewriteBindReferences(structuredClone(operation.intent), commandIdMap) as Record<string, unknown>;
  if (operation.type === "entity.createFromTemplate") {
    const templateId = firstString(intent.templateId);
    const template = (snapshot.templates ?? []).find(entry => entry.id === templateId);
    if (!template) {
      return { ok: false, reason: "dependency_missing" };
    }
    intent.templateVersion = template.version ?? null;
    intent.templateBasis = structuredClone(template);
  }
  if (operation.type === "entity.duplicate") {
    const sourceId = firstString(operation.localEffect.sourceId, intent.sourceId);
    const source = snapshot.entities.find(entity => entity.id === sourceId);
    if (!source?.version) {
      return { ok: false, reason: "target_missing" };
    }
    intent.expectedVersion = source.version;
  }
  const localEffect = structuredClone(operation.localEffect);
  return {
    ok: true,
    draft: newDraft(commandId, operation.type, intent, localEffect, dependsOn, [...(operation.outgoingFileIds ?? [])]),
  };
}

function rebuildSetExpected(current: Record<string, unknown>, set: Record<string, unknown>): Record<string, unknown> {
  const expected: Record<string, unknown> = {};
  for (const key of Object.keys(set)) {
    expected[key] = current[key] ?? null;
  }
  return expected;
}

function mergeEdits(
  base: Record<string, unknown>,
  edits: Record<string, unknown> | undefined
): Record<string, unknown> {
  return edits ? { ...base, ...structuredClone(edits) } : { ...base };
}

function buildUpdateDraft(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  edits: Record<string, unknown>,
  useResultCurrent: boolean,
  commandId: string,
  commandIdMap: Map<string, string> | null
): OfflineDraftBuildResult {
  const current = findAuthoritativeRecord(operation, snapshot, useResultCurrent);
  if (!current) {
    return { ok: false, reason: "target_missing" };
  }
  const type = operation.type;
  const effect = operation.localEffect;
  const intent = structuredClone(operation.intent) as Record<string, unknown>;
  const localEffect = structuredClone(effect);
  let dependsOn: string[] = [];
  if (commandIdMap) {
    const mapped = mappedDependencies(operation, commandIdMap);
    if (mapped === null) {
      return { ok: false, reason: "dependency_missing" };
    }
    dependsOn = mapped;
  }
  const rewrittenIntent = commandIdMap
    ? (rewriteBindReferences(intent, commandIdMap) as Record<string, unknown>)
    : intent;

  if (type === "entity.update") {
    const scalars = isJsonRecord(rewrittenIntent.scalars) ? rewrittenIntent.scalars : {};
    const oldSet = isJsonRecord(scalars.set) ? scalars.set : operationLocalValues(operation);
    const set = mergeEdits(oldSet, edits);
    const expected = rebuildSetExpected(current, set);
    rewrittenIntent.scalars = { ...scalars, set, expected };
    localEffect.set = { ...(isJsonRecord(effect.set) ? effect.set : {}), ...set };
    localEffect.expected = expected;
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "entity.move") {
    const oldSet = isJsonRecord(rewrittenIntent.set) ? rewrittenIntent.set : operationLocalValues(operation);
    const set = mergeEdits(oldSet, edits);
    const expected = rebuildSetExpected(current, set);
    rewrittenIntent.set = set;
    rewrittenIntent.expected = expected;
    localEffect.set = { ...(isJsonRecord(effect.set) ? effect.set : {}), ...set };
    localEffect.expected = expected;
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "tag.update" || type === "entityType.update") {
    const oldSet = isJsonRecord(rewrittenIntent.set) ? rewrittenIntent.set : operationLocalValues(operation);
    const set = mergeEdits(oldSet, edits);
    const expected = rebuildSetExpected(current, set);
    rewrittenIntent.set = set;
    rewrittenIntent.expected = expected;
    localEffect.set = { ...(isJsonRecord(effect.set) ? effect.set : {}), ...set };
    localEffect.expected = expected;
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "template.update") {
    if (nonEmptyString(current.version)) {
      rewrittenIntent.expectedVersion = current.version;
    }
    if (isJsonRecord(rewrittenIntent.set) || isJsonRecord(effect.set)) {
      const oldSet = isJsonRecord(rewrittenIntent.set) ? rewrittenIntent.set : (effect.set as Record<string, unknown>);
      const set = mergeEdits(oldSet, edits);
      rewrittenIntent.set = set;
      rewrittenIntent.expected = rebuildSetExpected(current, set);
      localEffect.set = set;
    }
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "maintenance.update") {
    if (isJsonRecord(rewrittenIntent.set) || isJsonRecord(effect.set)) {
      const oldSet = isJsonRecord(rewrittenIntent.set) ? rewrittenIntent.set : (effect.set as Record<string, unknown>);
      const set = mergeEdits(oldSet, edits);
      rewrittenIntent.set = set;
      rewrittenIntent.expected = rebuildSetExpected(current, set);
      localEffect.set = set;
    } else if ("expectedVersion" in rewrittenIntent && nonEmptyString(current.version)) {
      rewrittenIntent.expectedVersion = current.version;
    }
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "attachment.update") {
    const oldSet = isJsonRecord(rewrittenIntent.set) ? rewrittenIntent.set : operationLocalValues(operation);
    const set = mergeEdits(oldSet, edits);
    const expected = rebuildSetExpected(current, set);
    rewrittenIntent.set = set;
    rewrittenIntent.expected = expected;
    localEffect.set = { ...(isJsonRecord(effect.set) ? effect.set : {}), ...set };
    localEffect.expected = expected;
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "entity.duplicate") {
    return buildCreateDraft(operation, snapshot as OfflineWriteSnapshot, commandId, commandIdMap ?? new Map());
  }

  return { ok: false, reason: "unsupported" };
}

export function generateCommandId(cryptoApi: Crypto | undefined = globalThis.crypto): string {
  if (cryptoApi && typeof cryptoApi.randomUUID === "function") {
    return cryptoApi.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

/**
 * Rebuild a conflicted or requires-review operation as a fresh explicit
 * command against the current authoritative record, with a new command ID and
 * refreshed expectations. Suitable edits currently cover the update commands.
 */
export function buildResubmissionDraft(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  edits: Record<string, unknown> = {},
  commandId: string = generateCommandId()
): OfflineDraftBuildResult {
  if (operation.status === "accepted") {
    return { ok: false, reason: "unsupported" };
  }
  if (!UPDATE_TYPES.has(operation.type) && operation.type !== "entity.move") {
    return { ok: false, reason: "unsupported" };
  }
  return buildUpdateDraft(operation, snapshot, edits, true, commandId, null);
}

/**
 * Rebuild one queued operation from an old membership/epoch for explicit
 * transfer onto a fresh write-prepared snapshot. New command IDs and rebuilt
 * preconditions are required; deletes, moves and bulk operations never pass.
 */
export function buildTransferredDraft(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot,
  commandId: string,
  commandIdMap: Map<string, string>
): OfflineDraftBuildResult {
  if (operation.batchId !== null && operation.batchId !== undefined) {
    return { ok: false, reason: "bulk" };
  }
  if (DELETE_TYPES.has(operation.type)) {
    return { ok: false, reason: "delete" };
  }
  if (MOVE_TYPES.has(operation.type)) {
    return { ok: false, reason: "move" };
  }
  if (CREATE_TYPES.has(operation.type)) {
    if (operation.type === "entity.duplicate") {
      const sourceId = firstString(operation.localEffect.sourceId, operation.intent.sourceId);
      const source = snapshot.entities.find(entity => entity.id === sourceId);
      if (!source?.version) {
        return { ok: false, reason: "target_missing" };
      }
      const newEntityId = firstString(
        operation.localEffect.newEntityId,
        operation.localEffect.entityId,
        operation.intent.newEntityId
      );
      if (newEntityId && snapshot.entities.some(entity => entity.id === newEntityId)) {
        return { ok: false, reason: "record_exists" };
      }
    }
    return buildCreateDraft(operation, snapshot, commandId, commandIdMap);
  }
  if (UPDATE_TYPES.has(operation.type)) {
    return buildUpdateDraft(operation, snapshot, {}, false, commandId, commandIdMap);
  }
  return { ok: false, reason: "unsupported" };
}

export function editableOperationFields(operation: StoredOfflineOperation): string[] {
  if (!UPDATE_TYPES.has(operation.type) && operation.type !== "entity.move") {
    return [];
  }
  const values = operationLocalValues(operation);
  return Object.keys(values).filter(key => {
    const value = values[key];
    return value === null || ["string", "number", "boolean"].includes(typeof value);
  });
}

export interface OfflineLocalRecordSummary {
  fields: Array<{ field: string; value: unknown }>;
}

export function localCreateSummary(operation: StoredOfflineOperation): OfflineLocalRecordSummary {
  const values = operationLocalValues(operation);
  const fields = Object.entries(values)
    .filter(([, value]) => value !== "" && value !== null && !(Array.isArray(value) && value.length === 0))
    .map(([field, value]) => ({ field, value }));
  return { fields };
}

export function resultConflictValues(
  operation: StoredOfflineOperation
): Array<{ recordType: string; recordId: string; field: string; expected?: unknown; current?: unknown }> {
  const result: OfflineCommandResult | null = operation.result;
  if (!result?.conflicts) {
    return [];
  }
  return result.conflicts.map(conflict => ({
    recordType: conflict.recordType,
    recordId: conflict.recordId,
    field: conflict.field,
    expected: conflict.expected,
    current: conflict.current,
  }));
}
