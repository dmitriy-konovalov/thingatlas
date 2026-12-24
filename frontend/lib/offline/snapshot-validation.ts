import {
  OFFLINE_CONTRACT_VERSION,
  type OfflineSnapshotAttachment,
  type OfflineSnapshotCollection,
  type OfflineSnapshotEntity,
  type OfflineSnapshotEntityType,
  type OfflineSnapshotField,
  type OfflineSnapshotTag,
  type OfflineSnapshotV1,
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

function stringList(value: unknown, path: string): string[] {
  return array(value, path).map((entry, index) => nonEmptyString(entry, `${path}[${index}]`));
}

function utcTimestamp(value: unknown, path: string): string {
  const result = nonEmptyString(value, path);
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$/.test(result) || Number.isNaN(Date.parse(result))) {
    fail(`${path} must be an RFC 3339 UTC timestamp`);
  }
  return result;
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
  };
}

function validateTag(value: unknown, index: number): OfflineSnapshotTag {
  const path = `tags[${index}]`;
  const input = record(value, path);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    parentId: nullableString(input.parentId, `${path}.parentId`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    color: string(input.color, `${path}.color`),
    icon: string(input.icon, `${path}.icon`),
  };
}

function validateEntityType(value: unknown, index: number): OfflineSnapshotEntityType {
  const path = `entityTypes[${index}]`;
  const input = record(value, path);
  return {
    id: nonEmptyString(input.id, `${path}.id`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    isLocation: boolean(input.isLocation, `${path}.isLocation`),
    icon: string(input.icon, `${path}.icon`),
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

function validateAttachment(value: unknown, path: string): OfflineSnapshotAttachment {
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

  const attachment: OfflineSnapshotAttachment = {
    id: nonEmptyString(input.id, `${path}.id`),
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

function validateEntity(value: unknown, index: number): OfflineSnapshotEntity {
  const path = `entities[${index}]`;
  const input = record(value, path);
  const fields = array(input.fields, `${path}.fields`).map((entry, fieldIndex) =>
    validateField(entry, `${path}.fields[${fieldIndex}]`)
  );
  const attachments = array(input.attachments, `${path}.attachments`).map((entry, attachmentIndex) =>
    validateAttachment(entry, `${path}.attachments[${attachmentIndex}]`)
  );

  return {
    id: nonEmptyString(input.id, `${path}.id`),
    assetId: string(input.assetId, `${path}.assetId`),
    name: string(input.name, `${path}.name`),
    description: string(input.description, `${path}.description`),
    notes: string(input.notes, `${path}.notes`),
    quantity: finiteNumber(input.quantity, `${path}.quantity`),
    insured: boolean(input.insured, `${path}.insured`),
    archived: boolean(input.archived, `${path}.archived`),
    createdAt: nonEmptyString(input.createdAt, `${path}.createdAt`),
    updatedAt: nonEmptyString(input.updatedAt, `${path}.updatedAt`),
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

/**
 * Validate a complete snapshot response and return a clean copy containing
 * only documented fields. Unknown properties are dropped rather than stored.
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
  const collection = validateCollection(input.collection, expectedCollectionId);
  const tags = array(input.tags, "tags").map(validateTag);
  const entityTypes = array(input.entityTypes, "entityTypes").map(validateEntityType);
  const entities = array(input.entities, "entities").map(validateEntity);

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

  return {
    contractVersion: OFFLINE_CONTRACT_VERSION,
    snapshotVersion,
    collectionId,
    capturedAt,
    collection,
    tags,
    entityTypes,
    entities,
  };
}
