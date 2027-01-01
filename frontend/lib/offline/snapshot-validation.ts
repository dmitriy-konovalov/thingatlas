import { isUtcTimestamp } from "./timestamps";
import {
  OFFLINE_CONTRACT_VERSION,
  OFFLINE_SNAPSHOT_HISTORY_ACTOR_KINDS,
  OFFLINE_SNAPSHOT_HISTORY_KINDS,
  OFFLINE_SNAPSHOT_HISTORY_SOURCES,
  normalizeHistoryWindow,
  normalizeLabelSettings,
  normalizeOfflineSnapshotHistorySource,
  type OfflineLabelSettings,
  type OfflineSnapshotAttachment,
  type OfflineSnapshotCollection,
  type OfflineSnapshotEntity,
  type OfflineSnapshotEntityType,
  type OfflineSnapshotField,
  type OfflineSnapshotHistoryActor,
  type OfflineSnapshotHistoryEvent,
  type OfflineSnapshotHistoryKind,
  type OfflineSnapshotHistoryWindow,
  type OfflineSnapshotMaintenanceEntry,
  type OfflineSnapshotTag,
  type OfflineSnapshotTemplate,
  type OfflineSnapshotV1,
  type OfflineSnapshotWrite,
} from "./types";

export class OfflineSnapshotValidationError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "OfflineSnapshotValidationError";
  }
}

type JsonRecord = Record<string, unknown>;

function fail(message: string): never {
  throw new OfflineSnapshotValidationError(message);
}

function isRecord(value: unknown): value is JsonRecord {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function record(value: unknown, path: string): JsonRecord {
  if (!isRecord(value)) {
    fail(`${path} must be an object`);
  }
  return value;
}

function array(value: unknown, path: string): unknown[] {
  if (!Array.isArray(value)) {
    fail(`${path} must be an array`);
  }
  return value;
}

function string(value: unknown, path: string): string {
  if (typeof value !== "string") {
    fail(`${path} must be a string`);
  }
  return value;
}

function nonEmptyString(value: unknown, path: string): string {
  const result = string(value, path);
  if (result.length === 0) {
    fail(`${path} must not be empty`);
  }
  return result;
}

function nullableString(value: unknown, path: string): string | null {
  if (value === null) {
    return null;
  }
  if (value === undefined) {
    fail(`${path} is required (use null when empty)`);
  }
  return string(value, path);
}

function boolean(value: unknown, path: string): boolean {
  if (typeof value !== "boolean") {
    fail(`${path} must be a boolean`);
  }
  return value;
}

function finiteNumber(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isFinite(value)) {
    fail(`${path} must be a finite number`);
  }
  return value;
}

function nonNegativeInteger(value: unknown, path: string): number {
  const result = finiteNumber(value, path);
  if (!Number.isInteger(result) || result < 0) {
    fail(`${path} must be a non-negative integer`);
  }
  return result;
}

function positiveInteger(value: unknown, path: string): number {
  const result = nonNegativeInteger(value, path);
  if (result < 1) {
    fail(`${path} must be a positive integer`);
  }
  return result;
}

function stringList(value: unknown, path: string): string[] {
  return array(value, path).map((entry, index) => nonEmptyString(entry, `${path}[${index}]`));
}

function utcTimestamp(value: unknown, path: string): string {
  const result = nonEmptyString(value, path);
  if (!isUtcTimestamp(result)) {
    fail(`${path} must be an RFC 3339 UTC timestamp`);
  }
  return result;
}

function dateOnly(value: unknown, path: string): string | null {
  const result = nullableString(value, path);
  if (result !== null && !/^\d{4}-\d{2}-\d{2}$/.test(result)) {
    fail(`${path} must be a YYYY-MM-DD date or null`);
  }
  return result;
}

function validateVersion(input: JsonRecord, path: string, required: boolean): string | undefined {
  if (input.version === undefined) {
    if (required) {
      fail(`${path}.version is required for a write-prepared snapshot`);
    }
    return undefined;
  }
  return nonEmptyString(input.version, `${path}.version`);
}

function validateLabelSettings(value: unknown): OfflineLabelSettings {
  const defaults = normalizeLabelSettings();
  if (value === undefined) {
    return defaults;
  }
  const input = record(value, "collection.labelSettings");
  return {
    showDescription:
      input.showDescription === undefined
        ? defaults.showDescription
        : boolean(input.showDescription, "collection.labelSettings.showDescription"),
    showTags:
      input.showTags === undefined ? defaults.showTags : boolean(input.showTags, "collection.labelSettings.showTags"),
    showLocation:
      input.showLocation === undefined
        ? defaults.showLocation
        : boolean(input.showLocation, "collection.labelSettings.showLocation"),
  };
}

function validateCollection(value: unknown, expectedCollectionId: string): OfflineSnapshotCollection {
  const input = record(value, "collection");
  const id = nonEmptyString(input.id, "collection.id");
  if (id !== expectedCollectionId) {
    fail("collection.id does not match the requested collection");
  }
  const legacyLabelOrigins =
    input.legacyLabelOrigins === undefined ? [] : stringList(input.legacyLabelOrigins, "collection.legacyLabelOrigins");
  return {
    id,
    name: string(input.name, "collection.name"),
    currency: string(input.currency, "collection.currency"),
    legacyLabelOrigins,
    labelSettings: validateLabelSettings(input.labelSettings),
  };
}

function validateTag(value: unknown, index: number, requireVersion: boolean): OfflineSnapshotTag {
  const path = `tags[${index}]`;
  const input = record(value, path);
  const version = validateVersion(input, path, requireVersion);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    parentId: nullableString(input.parentId, `${path}.parentId`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    color: string(input.color, `${path}.color`),
    icon: string(input.icon, `${path}.icon`),
  };
}

function validateEntityType(value: unknown, index: number, requireVersion: boolean): OfflineSnapshotEntityType {
  const path = `entityTypes[${index}]`;
  const input = record(value, path);
  const version = validateVersion(input, path, requireVersion);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    isLocation: boolean(input.isLocation, `${path}.isLocation`),
    icon: string(input.icon, `${path}.icon`),
    defaultTemplateId:
      input.defaultTemplateId === undefined
        ? null
        : nullableString(input.defaultTemplateId, `${path}.defaultTemplateId`),
  };
}

function validateField(value: unknown, path: string): OfflineSnapshotField {
  const input = record(value, path);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    type: nonEmptyString(input.type, `${path}.type`),
    name: string(input.name, `${path}.name`),
    textValue: string(input.textValue, `${path}.textValue`),
    numberValue: finiteNumber(input.numberValue, `${path}.numberValue`),
    booleanValue: boolean(input.booleanValue, `${path}.booleanValue`),
    timeValue: input.timeValue === undefined ? null : nullableString(input.timeValue, `${path}.timeValue`),
  };
}

function validateAttachment(value: unknown, path: string, requireVersion: boolean): OfflineSnapshotAttachment {
  const input = record(value, path);
  const kind = nonEmptyString(input.kind, `${path}.kind`);
  if (kind !== "original" && kind !== "thumbnail") {
    fail(`${path}.kind must be "original" or "thumbnail"`);
  }

  const externalLink = boolean(input.externalLink, `${path}.externalLink`);
  const rawUrl = nullableString(input.url, `${path}.url`);
  let url: string | null = null;
  if (externalLink) {
    if (rawUrl === null || !/^https?:\/\//i.test(rawUrl)) {
      fail(`${path}.url must be an HTTP(S) address for an external link`);
    }
    url = rawUrl;
  } else if (rawUrl !== null) {
    // Blob-backed entries never carry a URL: storing a signed URL would keep a
    // credential next to the snapshot.
    fail(`${path}.url must be null for a blob-backed attachment`);
  }

  const hasParentAttachmentId = Object.hasOwn(input, "parentAttachmentId");
  const parentAttachmentId = hasParentAttachmentId
    ? nullableString(input.parentAttachmentId, `${path}.parentAttachmentId`)
    : null;
  if (kind === "thumbnail" && !parentAttachmentId) {
    fail(`${path}.parentAttachmentId is required for a thumbnail`);
  }

  const version = validateVersion(input, path, requireVersion);
  const attachment: OfflineSnapshotAttachment = {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    kind,
    type: nonEmptyString(input.type, `${path}.type`),
    primary: boolean(input.primary, `${path}.primary`),
    title: string(input.title, `${path}.title`),
    mimeType: nonEmptyString(input.mimeType, `${path}.mimeType`),
    sizeBytes: finiteNumber(input.sizeBytes, `${path}.sizeBytes`),
    externalLink,
    url,
  };

  if (parentAttachmentId !== null) {
    attachment.parentAttachmentId = parentAttachmentId;
  }
  if (Object.hasOwn(input, "thumbnailId")) {
    attachment.thumbnailId = nullableString(input.thumbnailId, `${path}.thumbnailId`);
  }

  return attachment;
}

function validateEntity(value: unknown, index: number, requireVersion: boolean): OfflineSnapshotEntity {
  const path = `entities[${index}]`;
  const input = record(value, path);
  const version = validateVersion(input, path, requireVersion);
  const fields = array(input.fields, `${path}.fields`).map((entry, fieldIndex) =>
    validateField(entry, `${path}.fields[${fieldIndex}]`)
  );
  const attachments = array(input.attachments, `${path}.attachments`).map((entry, attachmentIndex) =>
    validateAttachment(entry, `${path}.attachments[${attachmentIndex}]`, requireVersion)
  );

  return {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    assetId: string(input.assetId, `${path}.assetId`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    notes: string(input.notes, `${path}.notes`),
    quantity: finiteNumber(input.quantity, `${path}.quantity`),
    insured: boolean(input.insured, `${path}.insured`),
    archived: boolean(input.archived, `${path}.archived`),
    createdAt: nonEmptyString(input.createdAt, `${path}.createdAt`),
    updatedAt: nonEmptyString(input.updatedAt, `${path}.updatedAt`),
    syncChildEntityLocations:
      input.syncChildEntityLocations === undefined
        ? false
        : boolean(input.syncChildEntityLocations, `${path}.syncChildEntityLocations`),
    parentId: nullableString(input.parentId, `${path}.parentId`),
    locationId: nullableString(input.locationId, `${path}.locationId`),
    entityTypeId: nullableString(input.entityTypeId, `${path}.entityTypeId`),
    tagIds: stringList(input.tagIds, `${path}.tagIds`),
    serialNumber: string(input.serialNumber, `${path}.serialNumber`),
    modelNumber: string(input.modelNumber, `${path}.modelNumber`),
    manufacturer: string(input.manufacturer, `${path}.manufacturer`),
    purchaseDate: nullableString(input.purchaseDate, `${path}.purchaseDate`),
    purchaseFrom: string(input.purchaseFrom, `${path}.purchaseFrom`),
    purchasePrice: finiteNumber(input.purchasePrice, `${path}.purchasePrice`),
    soldDate: nullableString(input.soldDate, `${path}.soldDate`),
    soldTo: string(input.soldTo, `${path}.soldTo`),
    soldPrice: finiteNumber(input.soldPrice, `${path}.soldPrice`),
    soldNotes: string(input.soldNotes, `${path}.soldNotes`),
    lifetimeWarranty: boolean(input.lifetimeWarranty, `${path}.lifetimeWarranty`),
    warrantyExpires: nullableString(input.warrantyExpires, `${path}.warrantyExpires`),
    warrantyDetails: string(input.warrantyDetails, `${path}.warrantyDetails`),
    fields,
    attachments,
  };
}

function validateTemplate(value: unknown, index: number, requireVersion: boolean): OfflineSnapshotTemplate {
  const path = `templates[${index}]`;
  const input = record(value, path);
  const version = validateVersion(input, path, requireVersion);
  const fields = array(input.fields, `${path}.fields`).map((entry, fieldIndex) =>
    validateField(entry, `${path}.fields[${fieldIndex}]`)
  );
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    notes: string(input.notes, `${path}.notes`),
    defaultQuantity: finiteNumber(input.defaultQuantity, `${path}.defaultQuantity`),
    defaultInsured: boolean(input.defaultInsured, `${path}.defaultInsured`),
    defaultName: string(input.defaultName, `${path}.defaultName`),
    defaultDescription: string(input.defaultDescription, `${path}.defaultDescription`),
    defaultManufacturer: string(input.defaultManufacturer, `${path}.defaultManufacturer`),
    defaultModelNumber: string(input.defaultModelNumber, `${path}.defaultModelNumber`),
    defaultLifetimeWarranty: boolean(input.defaultLifetimeWarranty, `${path}.defaultLifetimeWarranty`),
    defaultWarrantyDetails: string(input.defaultWarrantyDetails, `${path}.defaultWarrantyDetails`),
    defaultLocationId: nullableString(input.defaultLocationId, `${path}.defaultLocationId`),
    defaultTagIds: stringList(input.defaultTagIds, `${path}.defaultTagIds`),
    includeWarrantyFields: boolean(input.includeWarrantyFields, `${path}.includeWarrantyFields`),
    includePurchaseFields: boolean(input.includePurchaseFields, `${path}.includePurchaseFields`),
    includeSoldFields: boolean(input.includeSoldFields, `${path}.includeSoldFields`),
    fields,
  };
}

function validateMaintenanceEntry(
  value: unknown,
  index: number,
  requireVersion: boolean
): OfflineSnapshotMaintenanceEntry {
  const path = `maintenanceEntries[${index}]`;
  const input = record(value, path);
  const version = validateVersion(input, path, requireVersion);
  const cost = string(input.cost, `${path}.cost`);
  if (!/^-?\d+(?:\.\d+)?$/.test(cost)) {
    fail(`${path}.cost must be a decimal string`);
  }
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    ...(version === undefined ? {} : { version }),
    entityId: nonEmptyString(input.entityId, `${path}.entityId`),
    completedDate: dateOnly(input.completedDate, `${path}.completedDate`),
    scheduledDate: dateOnly(input.scheduledDate, `${path}.scheduledDate`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    cost,
  };
}

function oneOf<T extends string>(values: readonly T[], value: string, path: string): T {
  if (!(values as readonly string[]).includes(value)) {
    fail(`${path} must be one of ${values.join(", ")}`);
  }
  return value as T;
}

function jsonValue(value: unknown, path: string): unknown {
  if (value === null || typeof value === "string" || typeof value === "boolean") {
    return value;
  }
  if (typeof value === "number") {
    if (!Number.isFinite(value)) {
      fail(`${path} must be a finite JSON number`);
    }
    return value;
  }
  if (Array.isArray(value)) {
    return value.map((entry, index) => jsonValue(entry, `${path}[${index}]`));
  }
  if (isRecord(value)) {
    const result: Record<string, unknown> = {};
    for (const [key, entry] of Object.entries(value)) {
      Object.defineProperty(result, key, {
        value: jsonValue(entry, `${path}.${key}`),
        enumerable: true,
        configurable: true,
        writable: true,
      });
    }
    return result;
  }
  fail(`${path} must be a JSON value`);
}

function validateHistoryActor(value: unknown, path: string): OfflineSnapshotHistoryActor {
  const input = record(value, path);
  const actor: OfflineSnapshotHistoryActor = {
    name: nonEmptyString(input.name, `${path}.name`),
    kind: oneOf(OFFLINE_SNAPSHOT_HISTORY_ACTOR_KINDS, nonEmptyString(input.kind, `${path}.kind`), `${path}.kind`),
  };
  if (input.id !== undefined && input.id !== null) {
    actor.id = nonEmptyString(input.id, `${path}.id`);
  }
  return actor;
}

function validateHistoryNamedRef(value: unknown, path: string): { id: string; name: string } {
  const input = record(value, path);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    name: nonEmptyString(input.name, `${path}.name`),
  };
}

function validateHistoryNullableNamedRef(value: unknown, path: string): { id: string; name: string } | null {
  return value === null ? null : validateHistoryNamedRef(value, path);
}

function validateHistoryPlacement(value: unknown, path: string): Record<string, unknown> {
  const input = record(value, path);
  if (!Object.hasOwn(input, "location")) {
    fail(`${path}.location is required`);
  }
  if (!Object.hasOwn(input, "parent")) {
    fail(`${path}.parent is required`);
  }
  return {
    location: validateHistoryNullableNamedRef(input.location, `${path}.location`),
    parent: validateHistoryNullableNamedRef(input.parent, `${path}.parent`),
  };
}

function validateHistoryChange(value: unknown, path: string): Record<string, unknown> {
  const input = record(value, path);
  if (!Object.hasOwn(input, "old") || !Object.hasOwn(input, "new")) {
    fail(`${path}.old and ${path}.new are required`);
  }
  const change: Record<string, unknown> = {
    key: nonEmptyString(input.key, `${path}.key`),
  };
  if (input.label !== undefined) {
    change.label = nonEmptyString(input.label, `${path}.label`);
  }
  change.old = jsonValue(input.old, `${path}.old`);
  change.new = jsonValue(input.new, `${path}.new`);
  return change;
}

function validateHistoryPayload(
  kind: OfflineSnapshotHistoryKind,
  value: unknown,
  path: string
): Record<string, unknown> {
  const input = record(value, path);
  if (kind === "moved") {
    if (!Object.hasOwn(input, "from")) {
      fail(`${path}.from is required`);
    }
    if (!Object.hasOwn(input, "to")) {
      fail(`${path}.to is required`);
    }
    const payload: Record<string, unknown> = {
      from: validateHistoryPlacement(input.from, `${path}.from`),
      to: validateHistoryPlacement(input.to, `${path}.to`),
    };
    if (input.implicit !== undefined) {
      payload.implicit = boolean(input.implicit, `${path}.implicit`);
    }
    if (input.causeEventId !== undefined) {
      payload.causeEventId = nonEmptyString(input.causeEventId, `${path}.causeEventId`);
    }
    if (input.causeEntity !== undefined) {
      payload.causeEntity = validateHistoryNamedRef(input.causeEntity, `${path}.causeEntity`);
    }
    return payload;
  }
  if (kind === "updated") {
    const changes = array(input.changes, `${path}.changes`);
    if (changes.length === 0) {
      fail(`${path}.changes must contain at least one change`);
    }
    return {
      changes: changes.map((entry, index) => validateHistoryChange(entry, `${path}.changes[${index}]`)),
    };
  }
  const payload: Record<string, unknown> = {};
  if (input.location !== undefined) {
    payload.location = validateHistoryNullableNamedRef(input.location, `${path}.location`);
  }
  if (input.parent !== undefined) {
    payload.parent = validateHistoryNullableNamedRef(input.parent, `${path}.parent`);
  }
  if (input.sourceEntity !== undefined) {
    payload.sourceEntity = validateHistoryNamedRef(input.sourceEntity, `${path}.sourceEntity`);
  }
  return payload;
}

function validateHistoryEvent(value: unknown, index: number): OfflineSnapshotHistoryEvent {
  const path = `history[${index}]`;
  const input = record(value, path);
  const kind = oneOf(OFFLINE_SNAPSHOT_HISTORY_KINDS, nonEmptyString(input.kind, `${path}.kind`), `${path}.kind`);
  const rawSource = nonEmptyString(input.source, `${path}.source`);
  const source = oneOf(
    OFFLINE_SNAPSHOT_HISTORY_SOURCES,
    normalizeOfflineSnapshotHistorySource(rawSource),
    `${path}.source`
  );
  return {
    entityId: nonEmptyString(input.entityId, `${path}.entityId`),
    id: nonEmptyString(input.id, `${path}.id`),
    revisionId: nonEmptyString(input.revisionId, `${path}.revisionId`),
    occurredAt: utcTimestamp(input.occurredAt, `${path}.occurredAt`),
    kind,
    source,
    actor: validateHistoryActor(input.actor, `${path}.actor`),
    payload: validateHistoryPayload(kind, input.payload, `${path}.payload`),
  };
}

function validateHistoryWindow(value: unknown): OfflineSnapshotHistoryWindow {
  if (value === undefined) {
    return normalizeHistoryWindow();
  }
  const input = record(value, "historyWindow");
  return normalizeHistoryWindow({
    months: input.months === undefined ? undefined : positiveInteger(input.months, "historyWindow.months"),
    maxPerEntity:
      input.maxPerEntity === undefined ? undefined : positiveInteger(input.maxPerEntity, "historyWindow.maxPerEntity"),
    maxTotal: input.maxTotal === undefined ? undefined : positiveInteger(input.maxTotal, "historyWindow.maxTotal"),
    truncated: input.truncated === undefined ? undefined : boolean(input.truncated, "historyWindow.truncated"),
  });
}

function validateWrite(value: unknown): OfflineSnapshotWrite {
  const input = record(value, "write");
  if (input.contractVersion !== OFFLINE_CONTRACT_VERSION) {
    fail("unsupported write.contractVersion");
  }
  return {
    contractVersion: OFFLINE_CONTRACT_VERSION,
    stateRevision: nonNegativeInteger(input.stateRevision, "write.stateRevision"),
    instanceEpoch: nonEmptyString(input.instanceEpoch, "write.instanceEpoch"),
    membershipId: nonEmptyString(input.membershipId, "write.membershipId"),
  };
}

/**
 * Validate a complete snapshot response and return a clean copy containing
 * only documented fields. Unknown properties are dropped rather than stored.
 *
 * A snapshot without `write` is a valid read-only snapshot, including older
 * copies without versions, templates or maintenance entries. A snapshot with
 * a write section is accepted only when the complete write contract v1 basis
 * is present; an unsupported or incomplete write section rejects the whole
 * response so the client keeps its previous copy and queue paused.
 */
export function validateSnapshot(value: unknown, expectedCollectionId: string): OfflineSnapshotV1 {
  const input = record(value, "snapshot");
  if (input.contractVersion !== OFFLINE_CONTRACT_VERSION) {
    fail("unsupported snapshot contractVersion");
  }
  const snapshotVersion = nonEmptyString(input.snapshotVersion, "snapshotVersion");
  const collectionId = nonEmptyString(input.collectionId, "collectionId");
  if (collectionId !== expectedCollectionId) {
    fail("snapshot collectionId does not match the requested collection");
  }
  const capturedAt = utcTimestamp(input.capturedAt, "capturedAt");
  const write = Object.hasOwn(input, "write") ? validateWrite(input.write) : undefined;
  const writePrepared = write !== undefined;

  const collection = validateCollection(input.collection, expectedCollectionId);
  const tags = array(input.tags, "tags").map((entry, index) => validateTag(entry, index, writePrepared));
  const entityTypes = array(input.entityTypes, "entityTypes").map((entry, index) =>
    validateEntityType(entry, index, writePrepared)
  );
  const entities = array(input.entities, "entities").map((entry, index) => validateEntity(entry, index, writePrepared));
  const templates =
    input.templates === undefined
      ? writePrepared
        ? fail("templates is required for a write-prepared snapshot")
        : []
      : array(input.templates, "templates").map((entry, index) => validateTemplate(entry, index, writePrepared));
  const maintenanceEntries =
    input.maintenanceEntries === undefined
      ? writePrepared
        ? fail("maintenanceEntries is required for a write-prepared snapshot")
        : []
      : array(input.maintenanceEntries, "maintenanceEntries").map((entry, index) =>
          validateMaintenanceEntry(entry, index, writePrepared)
        );
  const history =
    input.history === undefined
      ? []
      : array(input.history, "history").map((entry, index) => validateHistoryEvent(entry, index));
  const historyWindow = validateHistoryWindow(input.historyWindow);

  const seenEntityIds = new Set<string>();
  for (const entity of entities) {
    if (seenEntityIds.has(entity.id)) {
      fail(`duplicate entity id ${entity.id}`);
    }
    seenEntityIds.add(entity.id);
  }

  const seenAttachmentIds = new Set<string>();
  for (const entity of entities) {
    for (const attachment of entity.attachments) {
      if (seenAttachmentIds.has(attachment.id)) {
        fail(`duplicate attachment id ${attachment.id}`);
      }
      seenAttachmentIds.add(attachment.id);
    }
  }

  const seenTemplateIds = new Set<string>();
  for (const template of templates) {
    if (seenTemplateIds.has(template.id)) {
      fail(`duplicate template id ${template.id}`);
    }
    seenTemplateIds.add(template.id);
  }

  const seenMaintenanceIds = new Set<string>();
  for (const entry of maintenanceEntries) {
    if (seenMaintenanceIds.has(entry.id)) {
      fail(`duplicate maintenance id ${entry.id}`);
    }
    seenMaintenanceIds.add(entry.id);
  }

  const seenHistoryIds = new Set<string>();
  for (const event of history) {
    if (seenHistoryIds.has(event.id)) {
      fail(`duplicate history event id ${event.id}`);
    }
    seenHistoryIds.add(event.id);
  }

  return {
    contractVersion: OFFLINE_CONTRACT_VERSION,
    snapshotVersion,
    collectionId,
    capturedAt,
    ...(write === undefined ? {} : { write }),
    collection,
    tags,
    entityTypes,
    entities,
    templates,
    maintenanceEntries,
    history,
    historyWindow,
  };
}
