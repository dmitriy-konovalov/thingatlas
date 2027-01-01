import type {
  OfflineScope,
  OfflineSnapshotAttachment,
  OfflineSnapshotEntity,
  OfflineSnapshotEntityType,
  OfflineSnapshotField,
  OfflineSnapshotTag,
  OfflineSnapshotV1,
  TemporaryRefusalCode,
} from "./types";

export const OFFLINE_OPERATION_VERSION = 1 as const;
export const OFFLINE_WRITE_CONTRACT_VERSION = 1 as const;

/**
 * Runtime view of a write-prepared snapshot. Until the shared snapshot types
 * carry the write basis directly, these optional fields describe the extra
 * contract fields stored next to the read-only snapshot.
 */
export type OfflineWriteSnapshot = Omit<OfflineSnapshotV1, "tags" | "entityTypes" | "entities"> & {
  write?: OfflineWriteBasis;
  tags: OfflineWriteTag[];
  entityTypes: OfflineWriteEntityType[];
  entities: OfflineWriteEntity[];
  templates?: OfflineWriteTemplate[];
  maintenanceEntries?: OfflineWriteMaintenanceEntry[];
};

export interface OfflineWriteBasis {
  contractVersion: typeof OFFLINE_WRITE_CONTRACT_VERSION;
  stateRevision: number;
  instanceEpoch: string;
  membershipId: string;
}

export type OfflineWriteTag = OfflineSnapshotTag & { version?: string };
export type OfflineWriteEntityType = OfflineSnapshotEntityType & {
  version?: string;
  defaultTemplateId?: string | null;
};
export type OfflineWriteAttachment = OfflineSnapshotAttachment & {
  version?: string;
};
export type OfflineWriteEntity = Omit<OfflineSnapshotEntity, "attachments"> & {
  version?: string;
  attachments: OfflineWriteAttachment[];
};

export type OfflineWriteTemplateField = OfflineSnapshotField;

export interface OfflineWriteTemplate {
  id: string;
  version?: string;
  name: string;
  description: string;
  notes: string;
  defaultQuantity: number;
  defaultInsured: boolean;
  defaultName: string;
  defaultDescription: string;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultLifetimeWarranty: boolean;
  defaultWarrantyDetails: string;
  defaultLocationId: string | null;
  defaultTagIds: string[];
  includeWarrantyFields: boolean;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  fields: OfflineWriteTemplateField[];
}

export interface OfflineWriteMaintenanceEntry {
  id: string;
  version?: string;
  entityId: string;
  completedDate: string | null;
  scheduledDate: string | null;
  name: string;
  description: string;
  cost: string;
}

export type OfflineCommandResultStatus =
  "applied" | "unchanged" | "conflict" | "rejected" | "outcome_unknown" | "membership_changed";

export interface OfflineCommandEnvelope {
  contractVersion: typeof OFFLINE_WRITE_CONTRACT_VERSION;
  commandId: string;
  batchId?: string | null;
  collectionId: string;
  instanceEpoch: string;
  membershipId: string;
  type: string;
  payload: Record<string, unknown>;
  preconditions: Record<string, unknown>;
}

export interface OfflineResultRecords {
  entities?: OfflineWriteEntity[];
  tags?: OfflineWriteTag[];
  entityTypes?: OfflineWriteEntityType[];
  templates?: OfflineWriteTemplate[];
  maintenanceEntries?: OfflineWriteMaintenanceEntry[];
  [key: string]: unknown;
}

export interface OfflineRemovedRecords {
  entities?: string[];
  tags?: string[];
  entityTypes?: string[];
  templates?: string[];
  maintenanceEntries?: string[];
  attachments?: string[];
  [key: string]: unknown;
}

export interface OfflineConflictEntry {
  recordType: string;
  recordId: string;
  field: string;
  expected?: unknown;
  current?: unknown;
  currentVersion?: string | null;
}

export interface OfflineCommandResult {
  contractVersion: typeof OFFLINE_WRITE_CONTRACT_VERSION;
  commandId: string;
  batchId?: string | null;
  status: OfflineCommandResultStatus;
  code?: string;
  reason?: string;
  stateRevision?: number;
  instanceEpoch?: string;
  membershipId?: string;
  acceptedAt?: string;
  replayWindowEndsAt?: string;
  records?: OfflineResultRecords;
  removed?: OfflineRemovedRecords;
  conflicts?: OfflineConflictEntry[];
  current?: OfflineResultRecords;
}

/**
 * Local overlay patch carried by one queued operation. Fields are optional
 * because each operation kind uses the subset it describes.
 */
export interface OfflineLocalEffect {
  kind: string;
  entityId?: string;
  tagId?: string;
  entityTypeId?: string;
  templateId?: string;
  maintenanceId?: string;
  attachmentId?: string;
  sourceId?: string;
  newEntityId?: string;
  entity?: OfflineWriteEntity;
  tag?: OfflineWriteTag;
  entityType?: OfflineWriteEntityType;
  template?: OfflineWriteTemplate;
  maintenanceEntry?: OfflineWriteMaintenanceEntry;
  attachment?: OfflineWriteAttachment;
  set?: Record<string, unknown>;
  expected?: Record<string, unknown>;
  fields?: { set?: OfflineSnapshotField[]; remove?: string[] };
  tags?: { add?: string[]; remove?: string[] };
  attachments?: OfflineWriteAttachment[];
  children?: Array<{ id: string; version?: unknown }>;
  name?: string;
  copyPrefix?: string;
  copyAttachments?: boolean;
  copyMaintenance?: boolean;
  copyCustomFields?: boolean;
  attachmentType?: string;
  title?: string;
  primary?: boolean;
  mimeType?: string;
  sizeBytes?: number;
  url?: string | null;
  [key: string]: unknown;
}

export type OfflineQueueStatus = "pending" | "paused" | "accepted" | "conflict" | "requires_review";
export type OfflineOutstandingStatus = Exclude<OfflineQueueStatus, "accepted">;

export interface OfflineOperationError {
  code: string;
  reason?: string | null;
  status?: number | null;
  retryAfter?: string | null;
  temporaryRefusal?: TemporaryRefusalCode | null;
}

export interface OfflineWorkLease {
  key: string;
  ownerId: string;
  fence: number;
  /** Wall-clock epoch milliseconds used only for cross-tab lease expiry. */
  expiresAt: number;
}

export type OfflineOperationInflight = OfflineWorkLease;

/** Active-principal generation guard for queue reads and writes. */
export interface OfflineWriteGuard {
  generation: number;
}

/** Durable operation shape stored in IndexedDB for one scoped collection. */
export interface OfflineQueuedOperation {
  operationVersion: typeof OFFLINE_OPERATION_VERSION;
  commandId: string;
  batchId: string | null;
  scope: OfflineScope;
  membershipId: string;
  instanceEpoch: string;
  type: string;
  intent: Record<string, unknown>;
  dependsOn: string[];
  resolvedWire: OfflineCommandEnvelope | null;
  localEffect: OfflineLocalEffect;
  outgoingFileIds: string[];
  status: OfflineQueueStatus;
  inflight: OfflineOperationInflight | null;
  lastError: OfflineOperationError | null;
  result: OfflineCommandResult | null;
}

/** Client-facing operation draft; the active write basis fills scope/basis. */
export interface OfflineOperationDraft {
  commandId: string;
  batchId?: string | null;
  type: string;
  intent: Record<string, unknown>;
  localEffect: OfflineLocalEffect;
  dependsOn?: string[];
  resolvedWire?: OfflineCommandEnvelope | null;
  outgoingFileIds?: string[];
  membershipId?: string;
  instanceEpoch?: string;
}

export interface OfflineNewOperation {
  operationVersion?: typeof OFFLINE_OPERATION_VERSION;
  commandId: string;
  batchId?: string | null;
  scope: OfflineScope;
  membershipId: string;
  instanceEpoch: string;
  type: string;
  intent: Record<string, unknown>;
  dependsOn?: string[];
  resolvedWire?: OfflineCommandEnvelope | null;
  localEffect: OfflineLocalEffect;
  outgoingFileIds?: string[];
}

export interface StoredOfflineOperation extends OfflineQueuedOperation {
  instanceId: string;
  principalId: string;
  collectionId: string;
  sequence: number;
}

/** True for local commands that create a new entity record (directly, from a template or by duplicate). */
export function isOfflineEntityCreationOperation(
  operation: Pick<StoredOfflineOperation, "type" | "localEffect">
): boolean {
  const kind = operation.localEffect.kind || operation.type;
  return kind === "entity.create" || kind === "entity.createFromTemplate" || kind === "entity.duplicate";
}

export interface StoredOfflineOverlay {
  instanceId: string;
  principalId: string;
  collectionId: string;
  commandId: string;
  operationVersion: typeof OFFLINE_OPERATION_VERSION;
  scope: OfflineScope;
  sequence: number;
  membershipId: string;
  instanceEpoch: string;
  effect: OfflineLocalEffect;
}

export interface StoredOfflineConfirmedResult {
  instanceId: string;
  principalId: string;
  collectionId: string;
  commandId: string;
  operationVersion: typeof OFFLINE_OPERATION_VERSION;
  scope: OfflineScope;
  sequence: number;
  membershipId: string;
  instanceEpoch: string;
  stateRevision: number;
  result: OfflineCommandResult;
}

export interface OfflineOutgoingFileInput {
  fileId: string;
  blob: Blob;
  mimeType: string;
  sizeBytes: number;
  kind?: "original" | "thumbnail";
  parentAttachmentId?: string;
  title?: string;
}

export interface StoredOfflineOutgoingFile {
  instanceId: string;
  principalId: string;
  collectionId: string;
  fileId: string;
  schemaVersion: number;
  commandId: string;
  blob: Blob;
  mimeType: string;
  sizeBytes: number;
  kind: "original" | "thumbnail";
  parentAttachmentId?: string;
  title?: string;
}

export interface StoredOfflineLease extends OfflineWorkLease {
  instanceId: string;
  principalId: string;
  collectionId: string;
  acquiredAt: number;
}

export interface OfflineQueueCounts {
  pending: number;
  paused: number;
  conflict: number;
  requiresReview: number;
  totalOutstanding: number;
  accepted: number;
}

export interface OfflineQueueSummary extends OfflineQueueCounts {
  collections: number;
}

export interface OfflineLocalView {
  active: boolean;
  generation: number | null;
  saved: boolean;
  visible: boolean;
  writePrepared: boolean;
  /** Non-null when the last server snapshot was incompatible for writes. */
  compatibility: "incompatible_write" | null;
  snapshotVersion: string | null;
  hiddenReason: TemporaryRefusalCode | null;
  /** False when the stored snapshot omitted history (an older copy or server). */
  historyAvailable?: boolean;
  /** Confirmed snapshot with accepted results and local effects overlaid. */
  snapshot: OfflineWriteSnapshot | null;
  confirmedSnapshot: OfflineWriteSnapshot | null;
  operations: StoredOfflineOperation[];
  overlays: StoredOfflineOverlay[];
  counts: OfflineQueueCounts;
}

export type OfflineWriteFailure =
  | "schema_unavailable"
  | "principal_changed"
  | "not_saved"
  | "not_visible"
  | "incompatible_server"
  | "not_write_prepared"
  | "write_basis_mismatch"
  | "invalid_operation"
  | "unsupported_operation"
  | "session_unverified"
  | "membership_changed"
  | "command_exists"
  | "file_exists"
  | "missing_dependency"
  | "dependency_blocked"
  | "file_mismatch"
  | "quota_exceeded"
  | "transaction_failed"
  | "operation_missing"
  | "operation_resolved"
  | "target_missing"
  | "record_exists"
  | "uncertain_creation";

export interface SaveOfflineOperationResult {
  saved: boolean;
  operation?: StoredOfflineOperation;
  reason?: OfflineWriteFailure;
}

export interface AcceptServerStateResult {
  applied: boolean;
  snapshotChanged?: boolean;
  needsRefresh?: boolean;
  reason?: OfflineWriteFailure | "already_accepted";
}

export interface TransferOfflineOperationsResult {
  transferred: string[];
  failures: Array<{ commandId: string; reason: OfflineWriteFailure }>;
}

export type OfflineRecordOutcomeFailure =
  | OfflineWriteFailure
  | "operation_missing"
  | "operation_resolved"
  | "lease_lost"
  | "lease_required"
  | "invalid_result"
  | "incomplete_result"
  | "membership_mismatch";

export interface RecordOfflineOutcomeResult {
  recorded: boolean;
  operation?: StoredOfflineOperation;
  accepted?: boolean;
  reason?: OfflineRecordOutcomeFailure;
}

export type OfflineClaimFailure =
  | OfflineWriteFailure
  | "operation_missing"
  | "not_claimable"
  | "lease_held"
  | "dependency_blocked"
  | "dependency_missing"
  | "dependency_unresolved"
  | "wire_unresolved";

export interface ClaimOfflineOperationResult {
  claimed: boolean;
  lease?: OfflineWorkLease;
  operation?: StoredOfflineOperation;
  reason?: OfflineClaimFailure;
}

export interface ReleaseOfflineLeaseResult {
  released: boolean;
  reason?: OfflineWriteFailure | "lease_lost";
}

export interface DiscardOfflineOperationResult {
  discarded: boolean;
  reason?: OfflineWriteFailure | "operation_missing" | "already_accepted";
}

export type OfflineFreezeWireFailure =
  | OfflineWriteFailure
  | "operation_missing"
  | "operation_resolved"
  | "already_inflight"
  | "dependency_missing"
  | "dependency_blocked"
  | "dependency_unresolved";

export interface FreezeOfflineWireResult {
  frozen: boolean;
  operation?: StoredOfflineOperation;
  alreadyFrozen?: boolean;
  reason?: OfflineFreezeWireFailure;
}

export interface PauseOfflineOperationResult {
  paused: boolean;
  operation?: StoredOfflineOperation;
  reason?: OfflineWriteFailure | "operation_missing" | "operation_resolved" | "lease_lost" | "lease_required";
}

export type OfflineBindResolution =
  | { resolved: true; value: unknown }
  | { resolved: false; reason: "dependency_unresolved" | "invalid_bind"; commandId?: string };

export interface AcquireOfflineLeaseResult {
  acquired: boolean;
  lease?: OfflineWorkLease;
  reason?: OfflineWriteFailure | "lease_held";
}

export interface RenewOfflineLeaseResult {
  renewed: boolean;
  lease?: OfflineWorkLease;
  reason?: OfflineWriteFailure | "lease_lost";
}

export type OfflineRecordBucket =
  "entities" | "tags" | "entityTypes" | "templates" | "maintenanceEntries" | "attachments";

const CONFLICT_RECORD_BUCKETS: Record<string, OfflineRecordBucket> = {
  entity: "entities",
  tag: "tags",
  entityType: "entityTypes",
  template: "templates",
  maintenanceEntry: "maintenanceEntries",
  maintenance: "maintenanceEntries",
  attachment: "attachments",
};

/** Map a conflict recordType to the result/snapshot collection bucket. */
export function conflictRecordBucket(recordType: string): OfflineRecordBucket | null {
  return CONFLICT_RECORD_BUCKETS[recordType] ?? null;
}

export const EMPTY_QUEUE_COUNTS: OfflineQueueCounts = {
  pending: 0,
  paused: 0,
  conflict: 0,
  requiresReview: 0,
  totalOutstanding: 0,
  accepted: 0,
};

export function isJsonRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isNonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

/**
 * Read the runtime write basis from any snapshot response or stored snapshot.
 * A missing, malformed or unsupported write basis means the copy is read-only.
 */
export function readWriteBasis(snapshot: unknown): OfflineWriteBasis | null {
  if (!isJsonRecord(snapshot) || !isJsonRecord(snapshot.write)) {
    return null;
  }
  const write = snapshot.write;
  if (write.contractVersion !== OFFLINE_WRITE_CONTRACT_VERSION) {
    return null;
  }
  if (typeof write.stateRevision !== "number" || !Number.isInteger(write.stateRevision) || write.stateRevision < 0) {
    return null;
  }
  if (!isNonEmptyString(write.instanceEpoch) || !isNonEmptyString(write.membershipId)) {
    return null;
  }
  return {
    contractVersion: OFFLINE_WRITE_CONTRACT_VERSION,
    stateRevision: write.stateRevision,
    instanceEpoch: write.instanceEpoch,
    membershipId: write.membershipId,
  };
}

function hasVersion(record: unknown): boolean {
  return isJsonRecord(record) && isNonEmptyString(record.version);
}

/**
 * True only when the snapshot carries a complete write basis: required
 * versions, templates, maintenance entries and normalized entity type fields.
 */
export function hasCompleteWritePreparedSnapshot(snapshot: OfflineSnapshotV1): snapshot is OfflineSnapshotV1 & {
  write: OfflineWriteBasis;
} {
  const basis = readWriteBasis(snapshot);
  if (!basis) {
    return false;
  }
  const candidate = snapshot as unknown as OfflineWriteSnapshot;
  if (!Array.isArray(candidate.tags) || !Array.isArray(candidate.entityTypes) || !Array.isArray(candidate.entities)) {
    return false;
  }
  if (!candidate.tags.every(hasVersion)) {
    return false;
  }
  if (
    !candidate.entityTypes.every(
      type => hasVersion(type) && (typeof type.defaultTemplateId === "string" || type.defaultTemplateId === null)
    )
  ) {
    return false;
  }
  if (
    !candidate.entities.every(entity => {
      if (!hasVersion(entity) || !Array.isArray(entity.attachments)) {
        return false;
      }
      return entity.attachments.every(hasVersion);
    })
  ) {
    return false;
  }
  if (!Array.isArray(candidate.templates) || !candidate.templates.every(hasVersion)) {
    return false;
  }
  if (!Array.isArray(candidate.maintenanceEntries) || !candidate.maintenanceEntries.every(hasVersion)) {
    return false;
  }
  return true;
}

export function operationMatchesWriteBasis(
  operation: Pick<OfflineQueuedOperation, "membershipId" | "instanceEpoch">,
  basis: OfflineWriteBasis
): boolean {
  return operation.membershipId === basis.membershipId && operation.instanceEpoch === basis.instanceEpoch;
}

export function isAcceptedResult(result: OfflineCommandResult): boolean {
  return result.status === "applied" || result.status === "unchanged";
}

export function queueStatusForResult(result: OfflineCommandResult): OfflineQueueStatus {
  if (isAcceptedResult(result)) {
    return "accepted";
  }
  if (result.status === "outcome_unknown" || result.status === "membership_changed") {
    return "requires_review";
  }
  if (result.code === "command_id_conflict") {
    return "requires_review";
  }
  return "conflict";
}

export function operationErrorFromResult(result: OfflineCommandResult): OfflineOperationError {
  return {
    code: result.code ?? result.status,
    reason: result.reason ?? null,
  };
}

export function countOperationStatuses(
  operations: readonly Pick<OfflineQueuedOperation, "status">[]
): OfflineQueueCounts {
  const counts: OfflineQueueCounts = { ...EMPTY_QUEUE_COUNTS };
  for (const operation of operations) {
    switch (operation.status) {
      case "pending":
        counts.pending += 1;
        counts.totalOutstanding += 1;
        break;
      case "paused":
        counts.paused += 1;
        counts.totalOutstanding += 1;
        break;
      case "conflict":
        counts.conflict += 1;
        counts.totalOutstanding += 1;
        break;
      case "requires_review":
        counts.requiresReview += 1;
        counts.totalOutstanding += 1;
        break;
      case "accepted":
        counts.accepted += 1;
        break;
    }
  }
  return counts;
}

export function validateCommandResult(value: unknown): value is OfflineCommandResult {
  if (!isJsonRecord(value)) {
    return false;
  }
  if (value.contractVersion !== OFFLINE_WRITE_CONTRACT_VERSION) {
    return false;
  }
  if (!isNonEmptyString(value.commandId)) {
    return false;
  }
  const statuses = new Set<OfflineCommandResultStatus>([
    "applied",
    "unchanged",
    "conflict",
    "rejected",
    "outcome_unknown",
    "membership_changed",
  ]);
  if (typeof value.status !== "string" || !statuses.has(value.status as OfflineCommandResultStatus)) {
    return false;
  }
  if (isAcceptedResult(value as unknown as OfflineCommandResult)) {
    if (typeof value.stateRevision !== "number" || !Number.isInteger(value.stateRevision) || value.stateRevision < 0) {
      return false;
    }
    if (!isNonEmptyString(value.membershipId) || !isNonEmptyString(value.instanceEpoch)) {
      return false;
    }
    if (!isJsonRecord(value.records) || !isJsonRecord(value.removed)) {
      return false;
    }
  }
  return true;
}

function idsOf<T extends { id: string }>(items: readonly T[] | undefined): Set<string> {
  return new Set((items ?? []).map(item => item.id));
}

function attachmentIdsOfResultRecords(records: OfflineResultRecords | undefined): Set<string> {
  const ids = new Set<string>();
  for (const entity of records?.entities ?? []) {
    for (const attachment of entity.attachments ?? []) {
      ids.add(attachment.id);
    }
  }
  return ids;
}

/**
 * Verify that an accepted result carries the complete authoritative outcome
 * for the target of this operation. Incomplete results never clear a marker.
 */
export function resultCoversOperation(operation: OfflineQueuedOperation, result: OfflineCommandResult): boolean {
  if (!isAcceptedResult(result) || !result.records || !result.removed) {
    return false;
  }
  const effect = operation.localEffect;
  const kind = effect.kind || operation.type;
  const records = result.records;
  const removed = result.removed;

  if (kind === "entity.create" || kind === "entity.createFromTemplate") {
    const entityId = effect.entity?.id ?? effect.entityId;
    return Boolean(entityId && idsOf(records.entities).has(entityId));
  }
  if (kind === "entity.duplicate") {
    const entityId = effect.entity?.id ?? effect.newEntityId ?? effect.entityId;
    return Boolean(entityId && idsOf(records.entities).has(entityId));
  }
  if (kind === "entity.update" || kind === "entity.move") {
    const entityId = effect.entityId ?? effect.entity?.id;
    return Boolean(entityId && idsOf(records.entities).has(entityId));
  }
  if (kind === "entity.delete") {
    const entityId = effect.entityId;
    return Boolean(entityId && removed.entities?.includes(entityId));
  }
  if (kind === "tag.create" || kind === "tag.update") {
    const tagId = effect.tag?.id ?? effect.tagId;
    return Boolean(tagId && idsOf(records.tags).has(tagId));
  }
  if (kind === "tag.delete") {
    const tagId = effect.tagId ?? effect.tag?.id;
    return Boolean(tagId && removed.tags?.includes(tagId));
  }
  if (kind === "entityType.create" || kind === "entityType.update") {
    const typeId = effect.entityType?.id ?? effect.entityTypeId;
    return Boolean(typeId && idsOf(records.entityTypes).has(typeId));
  }
  if (kind === "entityType.delete") {
    const typeId = effect.entityTypeId ?? effect.entityType?.id;
    return Boolean(typeId && removed.entityTypes?.includes(typeId));
  }
  if (kind === "template.create" || kind === "template.update") {
    const templateId = effect.template?.id ?? effect.templateId;
    return Boolean(templateId && idsOf(records.templates).has(templateId));
  }
  if (kind === "template.delete") {
    const templateId = effect.templateId ?? effect.template?.id;
    return Boolean(templateId && removed.templates?.includes(templateId));
  }
  if (kind === "maintenance.create" || kind === "maintenance.update") {
    const maintenanceId = effect.maintenanceEntry?.id ?? effect.maintenanceId;
    return Boolean(maintenanceId && idsOf(records.maintenanceEntries).has(maintenanceId));
  }
  if (kind === "maintenance.delete") {
    const maintenanceId = effect.maintenanceId ?? effect.maintenanceEntry?.id;
    return Boolean(maintenanceId && removed.maintenanceEntries?.includes(maintenanceId));
  }
  if (kind === "attachment.createFile" || kind === "attachment.createLink" || kind === "attachment.update") {
    const attachmentId = effect.attachment?.id ?? effect.attachmentId;
    const entityId = effect.entityId;
    if (attachmentId && attachmentIdsOfResultRecords(records).has(attachmentId)) {
      return true;
    }
    if (!entityId) {
      return false;
    }
    const entity = records.entities?.find(entry => entry.id === entityId);
    return Boolean(entity && attachmentId && entity.attachments.some(entry => entry.id === attachmentId));
  }
  if (kind === "attachment.delete") {
    const attachmentId = effect.attachmentId ?? effect.attachment?.id;
    if (attachmentId && removed.attachments?.includes(attachmentId)) {
      return true;
    }
    const entityId = effect.entityId;
    if (!entityId) {
      return false;
    }
    const entity = records.entities?.find(entry => entry.id === entityId);
    return Boolean(entity && attachmentId && !entity.attachments.some(entry => entry.id === attachmentId));
  }

  // Unknown future effect kinds still require complete authoritative records
  // and removal lists; the overlay module ignores effects it does not know.
  return Object.keys(records).length > 0 || Object.keys(removed).length > 0;
}

export function containsBindPlaceholder(value: unknown): boolean {
  if (Array.isArray(value)) {
    return value.some(containsBindPlaceholder);
  }
  if (!isJsonRecord(value)) {
    return false;
  }
  if (Object.hasOwn(value, "$bind")) {
    return true;
  }
  return Object.values(value).some(containsBindPlaceholder);
}

function containsWireLeak(value: unknown): boolean {
  if (Array.isArray(value)) {
    return value.some(containsWireLeak);
  }
  if (!isJsonRecord(value)) {
    return false;
  }
  for (const forbidden of ["$bind", "dependsOn", "localEffect", "localOverlay", "resolvedWire"]) {
    if (Object.hasOwn(value, forbidden)) {
      return true;
    }
  }
  return Object.values(value).some(containsWireLeak);
}

const RESOLVED_WIRE_KEYS = new Set([
  "contractVersion",
  "commandId",
  "batchId",
  "collectionId",
  "instanceEpoch",
  "membershipId",
  "type",
  "payload",
  "preconditions",
]);

export function validateResolvedWire(
  envelope: OfflineCommandEnvelope | null,
  scope: OfflineScope,
  commandId: string,
  operationType: string,
  batchId: string | null,
  membershipId: string,
  instanceEpoch: string
): boolean {
  if (envelope === null) {
    return true;
  }
  if (!isJsonRecord(envelope)) {
    return false;
  }
  if (envelope.contractVersion !== OFFLINE_WRITE_CONTRACT_VERSION) {
    return false;
  }
  if (!Object.keys(envelope).every(key => RESOLVED_WIRE_KEYS.has(key))) {
    return false;
  }
  if (
    envelope.commandId !== commandId ||
    envelope.collectionId !== scope.collectionId ||
    envelope.membershipId !== membershipId ||
    envelope.instanceEpoch !== instanceEpoch ||
    envelope.type !== operationType
  ) {
    return false;
  }
  if (batchId === null) {
    if (envelope.batchId !== undefined && envelope.batchId !== null) {
      return false;
    }
  } else if (envelope.batchId !== batchId) {
    return false;
  }
  if (!isJsonRecord(envelope.payload) || !isJsonRecord(envelope.preconditions)) {
    return false;
  }
  if (containsBindPlaceholder(envelope) || containsWireLeak(envelope)) {
    return false;
  }
  return true;
}

const DEFAULT_PRECONDITIONS: Record<string, Record<string, unknown>> = {
  "entity.create": { entityIdAbsent: true },
  "entity.update": { entityExists: true },
  "entity.move": { entityExists: true },
  "entity.delete": { entityExists: true },
  "entity.duplicate": { sourceExists: true, newEntityIdAbsent: true },
  "entity.createFromTemplate": { entityIdAbsent: true, templateVersionMatches: true },
  "tag.create": { tagIdAbsent: true },
  "tag.update": { tagExists: true },
  "tag.delete": { tagExists: true },
  "entityType.create": { entityTypeIdAbsent: true },
  "entityType.update": { entityTypeExists: true },
  "entityType.delete": { entityTypeExists: true },
  "template.create": { templateIdAbsent: true },
  "template.update": { templateExists: true },
  "template.delete": { templateExists: true },
  "maintenance.create": { entityExists: true, maintenanceIdAbsent: true },
  "maintenance.update": { maintenanceExists: true },
  "maintenance.delete": { maintenanceExists: true },
  "attachment.createFile": { entityExists: true, attachmentIdAbsent: true },
  "attachment.createLink": { entityExists: true, attachmentIdAbsent: true },
  "attachment.update": { entityExists: true, attachmentExists: true },
  "attachment.delete": { entityExists: true, attachmentExists: true },
};

export function defaultPreconditionsForCommand(type: string): Record<string, unknown> {
  return structuredClone(DEFAULT_PRECONDITIONS[type] ?? {});
}

function canonicalizeValue(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(canonicalizeValue);
  }
  if (!isJsonRecord(value)) {
    return value;
  }
  const result: Record<string, unknown> = {};
  for (const key of Object.keys(value).sort()) {
    result[key] = canonicalizeValue(value[key]);
  }
  return result;
}

export function canonicalizeJson<T>(value: T): T {
  return canonicalizeValue(value) as T;
}

export function canonicalJsonString(value: unknown): string {
  return JSON.stringify(canonicalizeValue(value));
}

const BIND_KEYS = ["commandId", "field", "recordId", "records"];

function resolveBindValue(
  value: unknown,
  acceptedResults: ReadonlyMap<string, OfflineCommandResult>,
  basis: Pick<OfflineQueuedOperation, "membershipId" | "instanceEpoch">
): OfflineBindResolution {
  if (Array.isArray(value)) {
    const result: unknown[] = [];
    for (const entry of value) {
      const resolved = resolveBindValue(entry, acceptedResults, basis);
      if (!resolved.resolved) {
        return resolved;
      }
      result.push(resolved.value);
    }
    return { resolved: true, value: result };
  }
  if (!isJsonRecord(value)) {
    return { resolved: true, value };
  }
  if (Object.hasOwn(value, "$bind")) {
    if (Object.keys(value).length !== 1) {
      return { resolved: false, reason: "invalid_bind" };
    }
    const bind = value.$bind;
    if (!isJsonRecord(bind)) {
      return { resolved: false, reason: "invalid_bind" };
    }
    const keys = Object.keys(bind).sort();
    if (
      keys.length !== BIND_KEYS.length ||
      keys.some((key, index) => key !== BIND_KEYS[index]) ||
      !isNonEmptyString(bind.commandId) ||
      !isNonEmptyString(bind.records) ||
      !isNonEmptyString(bind.recordId) ||
      !isNonEmptyString(bind.field)
    ) {
      return { resolved: false, reason: "invalid_bind" };
    }
    const dependencyResult = acceptedResults.get(bind.commandId);
    if (
      !dependencyResult ||
      !isAcceptedResult(dependencyResult) ||
      dependencyResult.membershipId !== basis.membershipId ||
      dependencyResult.instanceEpoch !== basis.instanceEpoch
    ) {
      return { resolved: false, reason: "dependency_unresolved", commandId: bind.commandId };
    }
    const records = dependencyResult.records?.[bind.records];
    if (!Array.isArray(records)) {
      return { resolved: false, reason: "dependency_unresolved", commandId: bind.commandId };
    }
    const record = records.find(entry => isJsonRecord(entry) && entry.id === bind.recordId);
    if (!record || record[bind.field] === undefined || record[bind.field] === null) {
      return { resolved: false, reason: "dependency_unresolved", commandId: bind.commandId };
    }
    return { resolved: true, value: structuredClone(record[bind.field]) };
  }
  const result: Record<string, unknown> = {};
  for (const [key, entry] of Object.entries(value)) {
    const resolved = resolveBindValue(entry, acceptedResults, basis);
    if (!resolved.resolved) {
      return resolved;
    }
    result[key] = resolved.value;
  }
  return { resolved: true, value: result };
}

/**
 * Replace every `$bind` placeholder in an immutable operation intent with the
 * concrete value from an accepted dependency result. Missing records/fields,
 * malformed placeholders and membership/epoch mismatches stay unresolved.
 */
export function resolveCommandIntentBindings(
  intent: unknown,
  acceptedResults: ReadonlyMap<string, OfflineCommandResult>,
  basis: Pick<OfflineQueuedOperation, "membershipId" | "instanceEpoch">
): OfflineBindResolution {
  return resolveBindValue(intent, acceptedResults, basis);
}

export function buildResolvedWireEnvelope(
  operation: Pick<
    OfflineQueuedOperation,
    "commandId" | "batchId" | "scope" | "membershipId" | "instanceEpoch" | "type"
  >,
  payload: Record<string, unknown>,
  preconditions?: Record<string, unknown>
): OfflineCommandEnvelope {
  return canonicalizeJson({
    contractVersion: OFFLINE_WRITE_CONTRACT_VERSION,
    commandId: operation.commandId,
    ...(operation.batchId !== null ? { batchId: operation.batchId } : {}),
    collectionId: operation.scope.collectionId,
    instanceEpoch: operation.instanceEpoch,
    membershipId: operation.membershipId,
    type: operation.type,
    payload,
    preconditions: preconditions ?? defaultPreconditionsForCommand(operation.type),
  });
}
