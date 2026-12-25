import type { OfflineWritePauseReason } from "./types";
import {
  conflictRecordBucket,
  isJsonRecord,
  type OfflineCommandResult,
  type OfflineLocalEffect,
  type OfflineOperationDraft,
  type OfflineRecordBucket,
  type OfflineResultRecords,
  type OfflineWriteEntity,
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
    (typeof effect.name === "string" && effect.name.length > 0 ? effect.name : undefined) ??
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

const UNCERTAIN_SEND_CODES = new Set([
  "outcome_unknown",
  "replay_window_closed",
  "epoch_closed",
  "receipt_closed",
  "command_id_conflict",
  "membership_changed",
  "network_error",
  "timeout",
  "offline",
  "malformed_response",
  "rate_limited",
  "server_error",
  "server_unavailable",
  "unlisted_status",
  "unlisted_forbidden_outcome",
  "unlisted_client_error",
]);

/**
 * A creation from the old queue is uncertain whenever the server might have
 * applied it without returning a confirmed result: unknown outcomes, stopped
 * membership outcomes, a request that could have been sent before pausing
 * (network/timeout/5xx/malformed), or a persisted in-flight claim.
 */
export function isUncertainOldCreation(operation: StoredOfflineOperation): boolean {
  if (!isCreationOperationType(operation.type)) {
    return false;
  }
  if (operation.status === "requires_review") {
    return true;
  }
  if (operation.status === "pending" && operation.inflight !== null) {
    return true;
  }
  const code = operation.lastError?.code;
  if (code !== undefined && UNCERTAIN_SEND_CODES.has(code)) {
    return true;
  }
  if ((operation.lastError?.status ?? 0) >= 500) {
    return true;
  }
  if (
    operation.result?.status === "outcome_unknown" ||
    operation.result?.status === "membership_changed" ||
    operation.result?.code === "command_id_conflict"
  ) {
    return true;
  }
  return false;
}

function snapshotRecordsForBucket(
  snapshot: OfflineWriteSnapshot,
  bucket: OfflineRecordBucket
): ReadonlyArray<{ id: string }> {
  switch (bucket) {
    case "entities":
      return snapshot.entities;
    case "tags":
      return snapshot.tags;
    case "entityTypes":
      return snapshot.entityTypes;
    case "templates":
      return snapshot.templates ?? [];
    case "maintenanceEntries":
      return snapshot.maintenanceEntries ?? [];
    case "attachments":
      return snapshot.entities.flatMap(entity => entity.attachments);
  }
}

function hasSnapshotRecord(snapshot: OfflineWriteSnapshot, recordType: string, recordId: string): boolean {
  const bucket = conflictRecordBucket(recordType);
  if (!bucket) {
    return false;
  }
  return snapshotRecordsForBucket(snapshot, bucket).some(record => record.id === recordId);
}

function snapshotHasAttachment(snapshot: OfflineWriteSnapshot, attachmentId: string): boolean {
  return snapshotRecordsForBucket(snapshot, "attachments").some(attachment => attachment.id === attachmentId);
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

function classifyCreateDependencies(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot
): OfflineTransferExclusion | null {
  const effect = operation.localEffect;
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  if (operation.type === "entity.create") {
    const entityId = firstString(effect.entity?.id, effect.entityId, intent.entityId);
    if (!entityId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "entity", entityId)) return "record_exists";
    return checkEntityCreateDependencies(intent, snapshot) ? null : "dependency_missing";
  }
  if (operation.type === "tag.create") {
    const tagId = firstString(effect.tag?.id, effect.tagId, intent.tagId);
    if (!tagId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "tag", tagId)) return "record_exists";
    const parentId = firstString(effect.tag?.parentId, intent.parentId);
    if (parentId && parentId !== "00000000-0000-0000-0000-000000000000") {
      return snapshot.tags.some(tag => tag.id === parentId) ? null : "dependency_missing";
    }
    return null;
  }
  if (operation.type === "entityType.create") {
    const typeId = firstString(effect.entityType?.id, effect.entityTypeId, intent.entityTypeId);
    if (!typeId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "entityType", typeId)) return "record_exists";
    const defaultTemplateId = firstString(effect.entityType?.defaultTemplateId, intent.defaultTemplateId);
    return !defaultTemplateId || (snapshot.templates ?? []).some(template => template.id === defaultTemplateId)
      ? null
      : "dependency_missing";
  }
  if (operation.type === "template.create") {
    const templateId = firstString(effect.template?.id, effect.templateId, intent.templateId);
    if (!templateId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "template", templateId)) return "record_exists";
    const locationId = firstString(effect.template?.defaultLocationId, intent.defaultLocationId);
    if (locationId && !snapshot.entities.some(entity => entity.id === locationId)) {
      return "dependency_missing";
    }
    const tagIds = Array.isArray(effect.template?.defaultTagIds)
      ? effect.template.defaultTagIds
      : Array.isArray(intent.defaultTagIds)
        ? intent.defaultTagIds
        : [];
    return tagIds.every(tagId => !nonEmptyString(tagId) || snapshot.tags.some(tag => tag.id === tagId))
      ? null
      : "dependency_missing";
  }
  if (operation.type === "maintenance.create") {
    const maintenanceId = firstString(effect.maintenanceEntry?.id, effect.maintenanceId, intent.maintenanceId);
    const entityId = firstString(effect.entityId, effect.maintenanceEntry?.entityId, intent.entityId);
    if (!maintenanceId || !entityId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "maintenanceEntry", maintenanceId)) return "record_exists";
    return snapshot.entities.some(entity => entity.id === entityId) ? null : "dependency_missing";
  }
  if (operation.type === "attachment.createFile" || operation.type === "attachment.createLink") {
    const attachmentId = firstString(effect.attachment?.id, effect.attachmentId, intent.attachmentId);
    const entityId = firstString(effect.entityId, intent.entityId);
    if (!attachmentId || !entityId) return "dependency_missing";
    if (snapshotHasAttachment(snapshot, attachmentId)) return "record_exists";
    return snapshot.entities.some(entity => entity.id === entityId) ? null : "dependency_missing";
  }
  if (operation.type === "entity.createFromTemplate") {
    const entityId = firstString(effect.entity?.id, effect.entityId, intent.entityId);
    const templateId = firstString(intent.templateId);
    if (!entityId || !templateId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "entity", entityId)) return "record_exists";
    return (snapshot.templates ?? []).some(template => template.id === templateId) ? null : "dependency_missing";
  }
  if (operation.type === "entity.duplicate") {
    const newEntityId = firstString(effect.newEntityId, effect.entityId, intent.newEntityId);
    const sourceId = firstString(effect.sourceId, intent.sourceId);
    if (!newEntityId || !sourceId) return "dependency_missing";
    if (hasSnapshotRecord(snapshot, "entity", newEntityId)) return "record_exists";
    return snapshot.entities.some(entity => entity.id === sourceId && nonEmptyString(entity.version))
      ? null
      : "target_missing";
  }
  return "unsupported";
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
    const reason = classifyCreateDependencies(operation, snapshot);
    if (reason) {
      return { operation, eligible: false, uncertainCreation, reason };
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
  const createReason = classifyCreateDependencies(operation, snapshot);
  if (createReason) {
    return { ok: false, reason: createReason };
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

  const applySetPatch = (location: "scalars" | "top"): OfflineOperationDraft => {
    const existingSet =
      location === "scalars"
        ? isJsonRecord(rewrittenIntent.scalars) && isJsonRecord(rewrittenIntent.scalars.set)
          ? rewrittenIntent.scalars.set
          : operationLocalValues(operation)
        : isJsonRecord(rewrittenIntent.set)
          ? rewrittenIntent.set
          : operationLocalValues(operation);
    const set = mergeEdits(existingSet, edits);
    const expected = rebuildSetExpected(current, set);
    if (location === "scalars") {
      const scalars = isJsonRecord(rewrittenIntent.scalars) ? rewrittenIntent.scalars : {};
      rewrittenIntent.scalars = { ...scalars, set, expected };
    } else {
      rewrittenIntent.set = set;
      rewrittenIntent.expected = expected;
    }
    localEffect.set = { ...(isJsonRecord(effect.set) ? effect.set : {}), ...set };
    localEffect.expected = expected;
    return newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []);
  };

  if (type === "entity.update") {
    return { ok: true, draft: applySetPatch("scalars") };
  }

  if (type === "entity.move" || type === "tag.update" || type === "entityType.update" || type === "attachment.update") {
    return { ok: true, draft: applySetPatch("top") };
  }

  if (type === "template.update") {
    if (nonEmptyString(current.version)) {
      rewrittenIntent.expectedVersion = current.version;
    }
    if (isJsonRecord(rewrittenIntent.set) || isJsonRecord(effect.set)) {
      return { ok: true, draft: applySetPatch("top") };
    }
    if (Object.keys(edits).length > 0) {
      for (const [key, value] of Object.entries(edits)) {
        if (key === "templateId" || key === "expectedVersion" || key === "id" || key === "version") {
          continue;
        }
        rewrittenIntent[key] = structuredClone(value);
      }
      if (isJsonRecord(localEffect.template)) {
        localEffect.template = {
          ...localEffect.template,
          ...(structuredClone(edits) as Record<string, unknown>),
        };
      }
    }
    return {
      ok: true,
      draft: newDraft(commandId, type, rewrittenIntent, localEffect, dependsOn, []),
    };
  }

  if (type === "maintenance.update") {
    if (isJsonRecord(rewrittenIntent.set) || isJsonRecord(effect.set)) {
      return { ok: true, draft: applySetPatch("top") };
    }
    if ("expectedVersion" in rewrittenIntent && nonEmptyString(current.version)) {
      rewrittenIntent.expectedVersion = current.version;
    }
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
  const bytes = new Uint8Array(16);
  if (cryptoApi && typeof cryptoApi.getRandomValues === "function") {
    cryptoApi.getRandomValues(bytes);
  } else {
    for (let index = 0; index < bytes.length; index += 1) {
      bytes[index] = Math.floor(Math.random() * 256);
    }
  }
  bytes[6] = ((bytes[6] ?? 0) & 0x0f) | 0x40;
  bytes[8] = ((bytes[8] ?? 0) & 0x3f) | 0x80;
  const hex = [...bytes].map(byte => byte.toString(16).padStart(2, "0")).join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

const CREATE_FROM_TEMPLATE_EDITABLE_FIELDS = [
  "name",
  "description",
  "notes",
  "quantity",
  "parentId",
  "entityTypeId",
] as const;

function currentTemplateForResubmission(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  templateId: string
): Record<string, unknown> | null {
  const currentTemplates = operation.result?.current?.templates;
  if (Array.isArray(currentTemplates)) {
    const current = currentTemplates.find(entry => entry.id === templateId);
    if (current) {
      return current as unknown as Record<string, unknown>;
    }
  }
  const fromSnapshot = (snapshot?.templates ?? []).find(template => template.id === templateId);
  return fromSnapshot ? (fromSnapshot as unknown as Record<string, unknown>) : null;
}

function buildCreateFromTemplateResubmission(
  operation: StoredOfflineOperation,
  snapshot: OfflineWriteSnapshot | null,
  edits: Record<string, unknown>,
  commandId: string
): OfflineDraftBuildResult {
  const intent = isJsonRecord(operation.intent) ? operation.intent : {};
  const effect = operation.localEffect;
  const templateId = firstString(intent.templateId);
  const entityId = firstString(intent.entityId, effect.entity?.id, effect.entityId);
  if (!templateId || !entityId) {
    return { ok: false, reason: "target_missing" };
  }
  const currentTemplate = currentTemplateForResubmission(operation, snapshot, templateId);
  if (!currentTemplate || !nonEmptyString(currentTemplate.version)) {
    return { ok: false, reason: "target_missing" };
  }
  const basis = structuredClone(currentTemplate);
  const oldValues = isJsonRecord(intent.values) ? intent.values : {};
  const localEntity: Record<string, unknown> = (effect.entity ?? {}) as Record<string, unknown>;
  const values: Record<string, unknown> = {
    name: oldValues.name !== undefined ? oldValues.name : localEntity.name,
    description: oldValues.description !== undefined ? oldValues.description : localEntity.description,
    notes: oldValues.notes !== undefined ? oldValues.notes : localEntity.notes,
    quantity: oldValues.quantity !== undefined ? oldValues.quantity : localEntity.quantity,
    parentId: oldValues.parentId !== undefined ? oldValues.parentId : (localEntity.parentId ?? null),
    locationId: oldValues.locationId !== undefined ? oldValues.locationId : (localEntity.locationId ?? null),
    entityTypeId: oldValues.entityTypeId !== undefined ? oldValues.entityTypeId : localEntity.entityTypeId,
    tagIds: Array.isArray(oldValues.tagIds)
      ? [...oldValues.tagIds]
      : Array.isArray(localEntity.tagIds)
        ? [...localEntity.tagIds]
        : [],
  };
  for (const field of CREATE_FROM_TEMPLATE_EDITABLE_FIELDS) {
    if (!Object.hasOwn(edits, field)) {
      continue;
    }
    const value = edits[field];
    if (field === "parentId" && (value === "" || value === undefined)) {
      values[field] = null;
    } else if (field === "entityTypeId" && !nonEmptyString(value)) {
      continue;
    } else if (field === "quantity") {
      const numeric = typeof value === "number" ? value : Number(value);
      if (Number.isFinite(numeric)) {
        values[field] = numeric;
      }
    } else {
      values[field] = value;
    }
  }
  const basisFields = Array.isArray(basis.fields) ? (basis.fields as Array<Record<string, unknown>>) : [];
  const fields = basisFields.map(field => ({
    ...structuredClone(field),
    id: generateCommandId(),
  }));
  const timestamp =
    typeof localEntity.createdAt === "string" && localEntity.createdAt.length > 0
      ? localEntity.createdAt
      : new Date().toISOString();
  const updatedAt =
    typeof localEntity.updatedAt === "string" && localEntity.updatedAt.length > 0 ? localEntity.updatedAt : timestamp;
  const tagIds = Array.isArray(values.tagIds)
    ? [...new Set(values.tagIds.filter(nonEmptyString))].sort((left, right) =>
        left < right ? -1 : left > right ? 1 : 0
      )
    : [];
  const stringOrNull = (value: unknown): string | null => (typeof value === "string" ? value : null);
  const nextEntity: OfflineWriteEntity = {
    ...(structuredClone(localEntity) as Partial<OfflineWriteEntity>),
    id: entityId,
    assetId: typeof localEntity.assetId === "string" ? localEntity.assetId : "",
    name: typeof values.name === "string" ? values.name : "",
    description: typeof values.description === "string" ? values.description : "",
    notes: typeof values.notes === "string" ? values.notes : "",
    quantity: typeof values.quantity === "number" ? values.quantity : Number(values.quantity ?? 0),
    insured: Boolean(basis.defaultInsured),
    archived: false,
    createdAt: timestamp,
    updatedAt,
    parentId: stringOrNull(values.parentId),
    locationId: stringOrNull(values.locationId),
    entityTypeId: stringOrNull(values.entityTypeId),
    tagIds,
    serialNumber: typeof localEntity.serialNumber === "string" ? localEntity.serialNumber : "",
    modelNumber: typeof basis.defaultModelNumber === "string" ? basis.defaultModelNumber : "",
    manufacturer: typeof basis.defaultManufacturer === "string" ? basis.defaultManufacturer : "",
    purchaseDate: stringOrNull(localEntity.purchaseDate),
    purchaseFrom: typeof localEntity.purchaseFrom === "string" ? localEntity.purchaseFrom : "",
    purchasePrice: typeof localEntity.purchasePrice === "number" ? localEntity.purchasePrice : 0,
    soldDate: stringOrNull(localEntity.soldDate),
    soldTo: typeof localEntity.soldTo === "string" ? localEntity.soldTo : "",
    soldPrice: typeof localEntity.soldPrice === "number" ? localEntity.soldPrice : 0,
    soldNotes: typeof localEntity.soldNotes === "string" ? localEntity.soldNotes : "",
    lifetimeWarranty: Boolean(basis.defaultLifetimeWarranty),
    warrantyExpires: stringOrNull(localEntity.warrantyExpires),
    warrantyDetails: typeof basis.defaultWarrantyDetails === "string" ? basis.defaultWarrantyDetails : "",
    fields: fields as OfflineWriteEntity["fields"],
    attachments: Array.isArray(localEntity.attachments)
      ? (localEntity.attachments as OfflineWriteEntity["attachments"])
      : [],
  };
  const nextIntent = {
    entityId,
    templateId,
    templateVersion: basis.version,
    templateBasis: basis,
    values,
  };
  return {
    ok: true,
    draft: newDraft(
      commandId,
      "entity.createFromTemplate",
      nextIntent,
      { kind: "entity.createFromTemplate", entity: nextEntity },
      [],
      []
    ),
  };
}

/**
 * Rebuild a conflicted or requires-review operation as a fresh explicit
 * command against the current authoritative record, with a new command ID and
 * refreshed expectations. Suitable edits cover update commands and explicit
 * resubmission of a template-created item against the current template basis.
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
  if (operation.type === "entity.createFromTemplate") {
    return buildCreateFromTemplateResubmission(operation, snapshot, edits, commandId);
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
  const values = operationLocalValues(operation);
  const scalar = (key: string) => {
    const value = values[key];
    return value === null || ["string", "number", "boolean"].includes(typeof value);
  };
  if (operation.type === "entity.createFromTemplate") {
    return CREATE_FROM_TEMPLATE_EDITABLE_FIELDS.filter(field => field in values && scalar(field));
  }
  if (!UPDATE_TYPES.has(operation.type) && operation.type !== "entity.move") {
    return [];
  }
  return Object.keys(values).filter(scalar);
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
