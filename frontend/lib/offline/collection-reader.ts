import { EntityPathType, MaintenanceFilterStatus } from "../api/types/data-contracts";
import type {
  EntityFieldData,
  EntityHistoryEvent,
  EntityHistoryPage,
  EntityListResult,
  EntityOut,
  EntityPath,
  EntitySummary,
  EntityTemplateOut,
  EntityTemplateSummary,
  EntityTypeSummary,
  Group,
  ItemAttachment,
  MaintenanceEntryWithDetails,
  TagOut,
  TagSummary,
  TemplateField,
  TemplateLocationSummary,
  TemplateTagSummary,
  TreeItem,
} from "../api/types/data-contracts";
import {
  HISTORY_FILTERS,
  type EntityHistoryQuery,
  type HistoryFilter,
  type PaginationResult,
} from "../api/types/non-generated";
import { toDateOnlyString } from "../datelib/dateOnly";
import {
  MAX_ANCESTOR_DEPTH,
  OfflineQueryError,
  OfflineSearchIndex,
  buildOfflineTree,
  compareStrings,
  hasId,
  parseAssetIdString,
  snapshotAssetIdNumber,
  type OfflineItemQuery,
} from "./search";
import {
  normalizeHistoryWindow,
  normalizeLabelSettings,
  type OfflineSnapshotAttachment,
  type OfflineSnapshotEntity,
  type OfflineSnapshotEntityType,
  type OfflineSnapshotField,
  type OfflineSnapshotHistoryEvent,
  type OfflineSnapshotHistoryWindow,
  type OfflineSnapshotMaintenanceEntry,
  type OfflineSnapshotTag,
  type OfflineSnapshotTemplate,
  type OfflineSnapshotV1,
} from "./types";

const NIL_UUID = "00000000-0000-0000-0000-000000000000";
const DEFAULT_ENTITY_HISTORY_LIMIT = 50;
const MAX_ENTITY_HISTORY_LIMIT = 200;
const HISTORY_TIMESTAMP_PATTERN = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?Z$/;

interface HistoryCursor {
  timeKey: string;
  id: string;
}

function historyTimestampKey(value: string): string {
  const match = HISTORY_TIMESTAMP_PATTERN.exec(value);
  if (!match) {
    return value;
  }
  const fraction = (match[7] ?? "").padEnd(9, "0").slice(0, 9);
  return `${match[1]}-${match[2]}-${match[3]}T${match[4]}:${match[5]}:${match[6]}.${fraction}Z`;
}

function encodeBase64Url(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = "";
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function decodeBase64Url(raw: string): string {
  const normalized = raw.replaceAll("-", "+").replaceAll("_", "/");
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(normalized)) {
    throw new OfflineQueryError("invalid entity history cursor");
  }
  const padded = normalized.padEnd(Math.ceil(normalized.length / 4) * 4, "=");
  const binary = atob(padded);
  const bytes = Uint8Array.from(binary, character => character.charCodeAt(0));
  return new TextDecoder().decode(bytes);
}

function encodeHistoryCursor(occurredAt: string, id: string): string {
  return encodeBase64Url(`${occurredAt}|${id}`);
}

function decodeHistoryCursor(raw: string): HistoryCursor {
  if (!raw) {
    throw new OfflineQueryError("invalid entity history cursor");
  }
  let decoded: string;
  try {
    decoded = decodeBase64Url(raw);
  } catch (error) {
    if (error instanceof OfflineQueryError) {
      throw error;
    }
    throw new OfflineQueryError("invalid entity history cursor");
  }
  const separator = decoded.indexOf("|");
  if (separator <= 0 || separator !== decoded.lastIndexOf("|")) {
    throw new OfflineQueryError("invalid entity history cursor");
  }
  const occurredAt = decoded.slice(0, separator);
  const id = decoded.slice(separator + 1);
  if (!HISTORY_TIMESTAMP_PATTERN.test(occurredAt) || Number.isNaN(Date.parse(occurredAt)) || !id) {
    throw new OfflineQueryError("invalid entity history cursor");
  }
  return { timeKey: historyTimestampKey(occurredAt), id };
}

function historyEventMatchesFilter(event: OfflineSnapshotHistoryEvent, filter: HistoryFilter): boolean {
  if (filter === "movement") {
    return event.kind === "moved";
  }
  if (filter === "change") {
    return event.kind !== "moved";
  }
  return true;
}

function compareHistorySnapshotEvents(left: OfflineSnapshotHistoryEvent, right: OfflineSnapshotHistoryEvent): number {
  const leftKey = historyTimestampKey(left.occurredAt);
  const rightKey = historyTimestampKey(right.occurredAt);
  if (leftKey !== rightKey) {
    return leftKey > rightKey ? -1 : 1;
  }
  return compareStrings(right.id, left.id);
}

function historyEventAfterCursor(event: OfflineSnapshotHistoryEvent, cursor: HistoryCursor): boolean {
  const key = historyTimestampKey(event.occurredAt);
  if (key < cursor.timeKey) {
    return true;
  }
  if (key > cursor.timeKey) {
    return false;
  }
  return compareStrings(event.id, cursor.id) < 0;
}

export interface OfflineMaintenanceEntryWithDetails extends MaintenanceEntryWithDetails {
  /** False when the linked item is absent from the visible snapshot. */
  itemAvailable?: boolean;
}

function maintenanceHasCompletedDate(entry: OfflineSnapshotMaintenanceEntry): boolean {
  return typeof entry.completedDate === "string" && entry.completedDate.trim() !== "";
}

function maintenanceMatchesItemFilter(
  entry: OfflineSnapshotMaintenanceEntry,
  filter: MaintenanceFilterStatus,
  today: string,
  itemId?: string
): boolean {
  if (itemId === undefined) {
    if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusScheduled) {
      return !maintenanceHasCompletedDate(entry);
    }
    if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusCompleted) {
      return maintenanceHasCompletedDate(entry);
    }
    return true;
  }
  const completed = maintenanceHasCompletedDate(entry);
  const completedValue = typeof entry.completedDate === "string" ? entry.completedDate : "";
  const upcomingOrOpen = !completed || completedValue > today;
  if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusScheduled) {
    return upcomingOrOpen;
  }
  if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusCompleted) {
    return !upcomingOrOpen;
  }
  return true;
}

function compareMaintenanceEntries(
  left: OfflineSnapshotMaintenanceEntry,
  right: OfflineSnapshotMaintenanceEntry,
  filter: MaintenanceFilterStatus,
  itemId?: string
): number {
  if (itemId !== undefined) {
    if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusCompleted) {
      return compareStrings(right.completedDate ?? "", left.completedDate ?? "") || compareStrings(left.id, right.id);
    }
    if (filter === MaintenanceFilterStatus.MaintenanceFilterStatusBoth) {
      return (
        compareStrings(right.scheduledDate ?? "", left.scheduledDate ?? "") ||
        compareStrings(right.completedDate ?? "", left.completedDate ?? "") ||
        compareStrings(left.id, right.id)
      );
    }
  }
  return compareStrings(left.scheduledDate ?? "", right.scheduledDate ?? "") || compareStrings(left.id, right.id);
}

export interface OfflineStats {
  totalUsers: number;
  totalItems: number;
  totalLocations: number;
  totalTags: number;
  totalItemPrice: number;
  totalWithWarranty: number;
}

/**
 * Read-only view over one validated collection snapshot. Methods return the
 * same shapes as the ordinary REST API so screens can use one reading
 * interface online and offline.
 */
export class OfflineCollectionReader {
  readonly snapshot: OfflineSnapshotV1;
  private readonly index: OfflineSearchIndex;
  private readonly tagSummaries: Map<string, TagSummary>;
  private readonly typeSummaries: Map<string, EntityTypeSummary>;
  private readonly childItemCounts: Map<string, number>;

  constructor(snapshot: OfflineSnapshotV1) {
    this.snapshot = snapshot;
    this.index = new OfflineSearchIndex(snapshot);
    this.tagSummaries = new Map(snapshot.tags.map(tag => [tag.id, this.mapTagSummary(tag)]));
    this.typeSummaries = new Map(snapshot.entityTypes.map(type => [type.id, this.mapEntityType(type)]));
    this.childItemCounts = this.buildChildItemCounts();
  }

  get collectionId(): string {
    return this.snapshot.collectionId;
  }

  get collection() {
    return this.snapshot.collection;
  }

  getGroup(): Group {
    return {
      id: this.snapshot.collection.id,
      name: this.snapshot.collection.name,
      currency: this.snapshot.collection.currency,
      // The snapshot carries only collection identity, currency, label
      // settings and legacy label origins; these fields satisfy the API shape
      // with placeholders.
      role: "",
      legacyLabelOrigins: [...this.snapshot.collection.legacyLabelOrigins],
      labelSettings: normalizeLabelSettings(this.snapshot.collection.labelSettings),
      createdAt: this.snapshot.capturedAt,
      updatedAt: this.snapshot.capturedAt,
    };
  }

  private buildChildItemCounts(): Map<string, number> {
    const counts = new Map<string, number>();
    for (const entity of this.snapshot.entities) {
      if (entity.archived || this.index.isLocationEntity(entity)) {
        continue;
      }
      const locationId = hasId(entity.locationId) ? entity.locationId : hasId(entity.parentId) ? entity.parentId : null;
      if (!locationId) {
        continue;
      }
      counts.set(locationId, (counts.get(locationId) ?? 0) + entity.quantity);
    }
    return counts;
  }

  private mapTagSummary(tag: OfflineSnapshotTag): TagSummary {
    return {
      id: tag.id,
      parentId: tag.parentId ?? NIL_UUID,
      name: tag.name,
      description: tag.description,
      color: tag.color,
      icon: tag.icon,
      createdAt: this.snapshot.capturedAt,
      updatedAt: this.snapshot.capturedAt,
    };
  }

  private mapTagOut(tag: OfflineSnapshotTag): TagOut {
    const parentTag = hasId(tag.parentId) && tag.parentId !== NIL_UUID ? this.index.getTag(tag.parentId) : null;
    const children = this.index
      .directChildTags(tag.id)
      .map(child => ({ ...this.mapTagSummary(child), parentId: tag.id }));
    return {
      ...this.mapTagSummary(tag),
      ...(parentTag ? { parent: this.mapTagSummary(parentTag) } : {}),
      children,
    };
  }

  private mapEntityType(type: OfflineSnapshotEntityType): EntityTypeSummary {
    const defaultTemplateId = type.defaultTemplateId ?? "";
    const template = defaultTemplateId
      ? this.snapshot.templates?.find(entry => entry.id === defaultTemplateId)
      : undefined;
    return {
      id: type.id,
      name: type.name,
      description: type.description,
      isLocation: type.isLocation,
      icon: type.icon,
      defaultTemplateId,
      defaultTemplate: {
        id: defaultTemplateId,
        name: defaultTemplateId ? (template?.name ?? "") : "",
        description: defaultTemplateId ? (template?.description ?? "") : "",
        createdAt: this.snapshot.capturedAt,
        updatedAt: this.snapshot.capturedAt,
      },
      createdAt: this.snapshot.capturedAt,
      updatedAt: this.snapshot.capturedAt,
    };
  }

  private primaryPhoto(entity: OfflineSnapshotEntity): OfflineSnapshotAttachment | null {
    return (
      entity.attachments.find(
        attachment =>
          attachment.kind === "original" &&
          attachment.primary &&
          attachment.type === "photo" &&
          !attachment.externalLink
      ) ?? null
    );
  }

  private thumbnailFor(
    entity: OfflineSnapshotEntity,
    original: OfflineSnapshotAttachment
  ): OfflineSnapshotAttachment | null {
    if (hasId(original.thumbnailId)) {
      const byId = entity.attachments.find(attachment => attachment.id === original.thumbnailId);
      if (byId) {
        return byId;
      }
    }
    return (
      entity.attachments.find(
        attachment => attachment.kind === "thumbnail" && attachment.parentAttachmentId === original.id
      ) ?? null
    );
  }

  private resolveLocationEntity(entity: OfflineSnapshotEntity): OfflineSnapshotEntity | null {
    if (hasId(entity.locationId)) {
      return this.index.getEntity(entity.locationId);
    }
    let current = hasId(entity.parentId) ? this.index.getEntity(entity.parentId) : null;
    for (let depth = 0; current && depth < MAX_ANCESTOR_DEPTH; depth += 1) {
      if (this.index.isLocationEntity(current)) {
        return current;
      }
      current = hasId(current.parentId) ? this.index.getEntity(current.parentId) : null;
    }
    return null;
  }

  /** Summary fields as returned for a nested parent/location/child edge. */
  private mapReferenceSummary(entity: OfflineSnapshotEntity): EntitySummary {
    const entityType = this.index.getEntityType(entity.entityTypeId);
    return {
      id: entity.id,
      assetId: entity.assetId,
      name: entity.name,
      description: entity.description,
      quantity: entity.quantity,
      insured: entity.insured,
      archived: entity.archived,
      createdAt: entity.createdAt,
      updatedAt: entity.updatedAt,
      purchasePrice: entity.purchasePrice,
      entityType: entityType ? this.typeSummaries.get(entityType.id) : undefined,
      tags: [],
      soldDate: entity.soldDate ?? "",
      itemCount: 0,
    };
  }

  private mapEntitySummary(entity: OfflineSnapshotEntity, populateItemCounts = false): EntitySummary {
    const parent = hasId(entity.parentId) ? this.index.getEntity(entity.parentId) : null;
    const location = this.resolveLocationEntity(entity);
    const entityType = this.index.getEntityType(entity.entityTypeId);
    const tags = entity.tagIds
      .map(tagId => this.tagSummaries.get(tagId))
      .filter((tag): tag is TagSummary => tag !== undefined);
    const photo = this.primaryPhoto(entity);
    const thumbnail = photo ? this.thumbnailFor(entity, photo) : null;
    return {
      id: entity.id,
      assetId: entity.assetId,
      name: entity.name,
      description: entity.description,
      quantity: entity.quantity,
      insured: entity.insured,
      archived: entity.archived,
      createdAt: entity.createdAt,
      updatedAt: entity.updatedAt,
      purchasePrice: entity.purchasePrice,
      parent: parent ? this.mapReferenceSummary(parent) : undefined,
      location: location ? this.mapReferenceSummary(location) : undefined,
      entityType: entityType ? this.typeSummaries.get(entityType.id) : undefined,
      tags,
      imageId: photo ? photo.id : undefined,
      thumbnailId: thumbnail ? thumbnail.id : undefined,
      soldDate: entity.soldDate ?? "",
      itemCount:
        populateItemCounts && this.index.isLocationEntity(entity) ? (this.childItemCounts.get(entity.id) ?? 0) : 0,
    };
  }

  private mapAttachment(entity: OfflineSnapshotEntity, attachment: OfflineSnapshotAttachment): ItemAttachment {
    const thumbnail = this.thumbnailFor(entity, attachment);
    const thumbnailAttachment = thumbnail
      ? {
          id: thumbnail.id,
          created_at: "",
          updated_at: "",
          type: "thumbnail" as const,
          primary: false,
          title: thumbnail.title,
          path: "",
          mime_type: thumbnail.mimeType,
          edges: {},
        }
      : undefined;
    return {
      id: attachment.id,
      createdAt: "",
      updatedAt: "",
      type: attachment.type,
      primary: attachment.primary,
      path: attachment.externalLink ? (attachment.url ?? "") : "",
      title: attachment.title,
      mimeType: attachment.mimeType,
      // The UI reads only the thumbnail id from this nested attachment; #175
      // supplies local binary URLs through the attachment interface.
      thumbnail: thumbnailAttachment as unknown as ItemAttachment["thumbnail"],
    };
  }

  private mapField(field: OfflineSnapshotEntity["fields"][number]): EntityFieldData {
    return {
      id: field.id,
      type: field.type,
      name: field.name,
      textValue: field.textValue,
      numberValue: field.numberValue,
      booleanValue: field.booleanValue,
      timeValue: field.timeValue,
    };
  }

  private mapEntityOut(entity: OfflineSnapshotEntity): EntityOut {
    const summary = this.mapEntitySummary(entity, true);
    const children = this.index
      .childrenOf(entity.id)
      .filter(child => this.index.isLocationEntity(child))
      .map(child => this.mapReferenceSummary(child));
    const attachments = entity.attachments
      .filter(attachment => attachment.kind === "original")
      .map(attachment => this.mapAttachment(entity, attachment));
    return {
      ...summary,
      ...(hasId(entity.locationId) ? { locationId: entity.locationId } : {}),
      syncChildEntityLocations: entity.syncChildEntityLocations ?? false,
      serialNumber: entity.serialNumber,
      modelNumber: entity.modelNumber,
      manufacturer: entity.manufacturer,
      lifetimeWarranty: entity.lifetimeWarranty,
      warrantyExpires: entity.warrantyExpires ?? "",
      warrantyDetails: entity.warrantyDetails,
      purchaseDate: entity.purchaseDate ?? "",
      purchaseFrom: entity.purchaseFrom,
      soldDate: entity.soldDate ?? "",
      soldTo: entity.soldTo,
      soldPrice: entity.soldPrice,
      soldNotes: entity.soldNotes,
      notes: entity.notes,
      attachments,
      fields: entity.fields.map(field => this.mapField(field)),
      children,
      totalPrice: 0,
    };
  }

  listEntities(query: OfflineItemQuery = {}): EntityListResult {
    const result = this.index.query(query);
    const totalPriceCents = result.entities.reduce((sum, entity) => {
      if (hasId(entity.soldDate)) {
        return sum;
      }
      return sum + Math.round(entity.purchasePrice * 100);
    }, 0);
    const populateItemCounts = query.isLocation === true;
    return {
      items: result.entities.map(entity => this.mapEntitySummary(entity, populateItemCounts)),
      page: result.page,
      pageSize: result.pageSize,
      total: result.total,
      totalPrice: totalPriceCents / 100,
    };
  }

  getEntity(id: string): EntityOut | null {
    const entity = this.index.getEntity(id);
    return entity ? this.mapEntityOut(entity) : null;
  }

  getLocations(query: { filterChildren?: boolean } = {}): EntitySummary[] {
    const result = this.index.query({
      isLocation: true,
      filterChildren: Boolean(query.filterChildren),
      page: -1,
      pageSize: -1,
    });
    return result.entities.map(entity => this.mapEntitySummary(entity, true));
  }

  getTree(query: { withItems?: boolean } = {}): TreeItem[] {
    return buildOfflineTree(this.snapshot, Boolean(query.withItems)) as TreeItem[];
  }

  fullpath(id: string): EntityPath[] {
    const entity = this.index.getEntity(id);
    if (!entity) {
      return [];
    }
    const path: EntityPath[] = [];
    const visited = new Set<string>();
    let current: OfflineSnapshotEntity | null = entity;
    for (let depth = 0; current && depth < MAX_ANCESTOR_DEPTH && !visited.has(current.id); depth += 1) {
      visited.add(current.id);
      path.push({ id: current.id, name: current.name, type: EntityPathType.EntityPathTypeLocation });
      current = hasId(current.parentId) ? this.index.getEntity(current.parentId) : null;
    }
    path.reverse();
    return path;
  }

  getCustomFieldNames(): string[] {
    const names = new Set<string>();
    for (const entity of this.snapshot.entities) {
      for (const field of entity.fields) {
        names.add(field.name);
      }
    }
    return [...names];
  }

  getCustomFieldValues(fieldName: string): string[] {
    const values = new Set<string>();
    for (const entity of this.snapshot.entities) {
      for (const field of entity.fields) {
        if (field.name === fieldName) {
          values.add(field.textValue);
        }
      }
    }
    return [...values];
  }

  private mapMaintenanceEntry(entry: OfflineSnapshotMaintenanceEntry): OfflineMaintenanceEntryWithDetails {
    const entity = this.index.getEntity(entry.entityId);
    return {
      id: entry.id,
      itemID: entry.entityId,
      itemName: entity?.name ?? "",
      itemAvailable: entity !== null,
      completedDate: entry.completedDate ?? "",
      scheduledDate: entry.scheduledDate ?? "",
      name: entry.name,
      description: entry.description,
      cost: entry.cost,
    };
  }

  private filterMaintenanceEntries(
    entries: OfflineSnapshotMaintenanceEntry[],
    status: MaintenanceFilterStatus | undefined,
    itemId?: string
  ): OfflineMaintenanceEntryWithDetails[] {
    const today = toDateOnlyString(new Date());
    const filter = status ?? MaintenanceFilterStatus.MaintenanceFilterStatusBoth;
    return entries
      .filter(entry => itemId === undefined || entry.entityId === itemId)
      .filter(entry => maintenanceMatchesItemFilter(entry, filter, today, itemId))
      .sort((left, right) => compareMaintenanceEntries(left, right, filter, itemId))
      .map(entry => this.mapMaintenanceEntry(entry));
  }

  getAllMaintenance(status?: MaintenanceFilterStatus): OfflineMaintenanceEntryWithDetails[] {
    return this.filterMaintenanceEntries(this.snapshot.maintenanceEntries ?? [], status);
  }

  getItemMaintenance(itemId: string, status?: MaintenanceFilterStatus): OfflineMaintenanceEntryWithDetails[] {
    return this.filterMaintenanceEntries(this.snapshot.maintenanceEntries ?? [], status, itemId);
  }

  hasMaintenanceEntity(itemId: string): boolean {
    return this.index.getEntity(itemId) !== null;
  }

  getTags(): TagOut[] {
    return [...this.snapshot.tags]
      .sort((left, right) => compareStrings(left.name, right.name) || compareStrings(left.id, right.id))
      .map(tag => this.mapTagOut(tag));
  }

  getTag(id: string): TagOut | null {
    const tag = this.index.getTag(id);
    return tag ? this.mapTagOut(tag) : null;
  }

  getEntityTypes(): EntityTypeSummary[] {
    return [...this.snapshot.entityTypes]
      .sort((left, right) => compareStrings(left.name, right.name) || compareStrings(left.id, right.id))
      .map(type => this.mapEntityType(type));
  }

  getAsset(assetId: string, page = 1, pageSize = 50): PaginationResult<EntitySummary> {
    const cleaned = assetId.replaceAll("-", "");
    if (!/^[+-]?\d+$/.test(cleaned)) {
      throw new OfflineQueryError("invalid asset id");
    }
    const numeric = parseAssetIdString(cleaned);
    if (numeric === null) {
      throw new OfflineQueryError("invalid asset id");
    }
    const matches = this.snapshot.entities
      .filter(entity => snapshotAssetIdNumber(entity.assetId) === numeric)
      .sort((left, right) => compareStrings(left.name, right.name));
    let items = matches;
    if (page !== -1 || pageSize !== -1) {
      const offset = Math.max(0, (page - 1) * pageSize);
      items = pageSize === -1 ? matches.slice(offset) : matches.slice(offset, offset + Math.max(0, pageSize));
    }
    return {
      page,
      pageSize,
      total: items.length,
      items: items.map(entity => this.mapEntitySummary(entity)),
    };
  }

  private mapTemplateField(field: OfflineSnapshotField): TemplateField {
    return {
      id: field.id,
      type: field.type,
      name: field.name,
      textValue: field.textValue,
      numberValue: field.numberValue,
      booleanValue: field.booleanValue,
      timeValue: field.timeValue ?? "0001-01-01T00:00:00Z",
    };
  }

  private mapTemplateOut(template: OfflineSnapshotTemplate): EntityTemplateOut {
    const locationEntity = hasId(template.defaultLocationId) ? this.index.getEntity(template.defaultLocationId) : null;
    const defaultLocation = locationEntity
      ? ({ id: locationEntity.id, name: locationEntity.name } as TemplateLocationSummary)
      : (null as unknown as TemplateLocationSummary);
    const defaultTags = template.defaultTagIds
      .map(tagId => this.index.getTag(tagId))
      .filter((tag): tag is OfflineSnapshotTag => tag !== undefined)
      .map(tag => ({ id: tag.id, name: tag.name }) as TemplateTagSummary);
    return {
      id: template.id,
      name: template.name,
      description: template.description,
      notes: template.notes,
      defaultQuantity: template.defaultQuantity,
      defaultInsured: template.defaultInsured,
      defaultName: template.defaultName,
      defaultDescription: template.defaultDescription,
      defaultManufacturer: template.defaultManufacturer,
      defaultModelNumber: template.defaultModelNumber,
      defaultLifetimeWarranty: template.defaultLifetimeWarranty,
      defaultWarrantyDetails: template.defaultWarrantyDetails,
      defaultLocation,
      defaultTags,
      includeWarrantyFields: template.includeWarrantyFields,
      includePurchaseFields: template.includePurchaseFields,
      includeSoldFields: template.includeSoldFields,
      fields: template.fields.map(field => this.mapTemplateField(field)),
      createdAt: this.snapshot.capturedAt,
      updatedAt: this.snapshot.capturedAt,
    };
  }

  getTemplates(): EntityTemplateSummary[] {
    return [...(this.snapshot.templates ?? [])]
      .sort((left, right) => compareStrings(left.name, right.name) || compareStrings(left.id, right.id))
      .map(template => ({
        id: template.id,
        name: template.name,
        description: template.description,
        createdAt: this.snapshot.capturedAt,
        updatedAt: this.snapshot.capturedAt,
      }));
  }

  getTemplate(id: string): EntityTemplateOut | null {
    const template = (this.snapshot.templates ?? []).find(entry => entry.id === id);
    return template ? this.mapTemplateOut(template) : null;
  }

  hasHistory(): boolean {
    return this.snapshot.historyAvailable !== false && Array.isArray(this.snapshot.history);
  }

  getHistoryWindow(): OfflineSnapshotHistoryWindow {
    return normalizeHistoryWindow(this.snapshot.historyWindow);
  }

  private mapHistoryEvent(event: OfflineSnapshotHistoryEvent): EntityHistoryEvent {
    return {
      id: event.id,
      revisionId: event.revisionId,
      occurredAt: event.occurredAt,
      kind: event.kind as EntityHistoryEvent["kind"],
      source: event.source as EntityHistoryEvent["source"],
      actor: {
        ...(event.actor.id ? { id: event.actor.id } : {}),
        name: event.actor.name,
        kind: event.actor.kind as EntityHistoryEvent["actor"]["kind"],
      },
      payload: event.payload,
    };
  }

  getEntityHistory(entityId: string, query: EntityHistoryQuery = {}): EntityHistoryPage {
    const filter = query.kind ?? "all";
    if (!HISTORY_FILTERS.includes(filter)) {
      throw new OfflineQueryError("invalid entity history filter");
    }
    const limit = query.limit === undefined ? DEFAULT_ENTITY_HISTORY_LIMIT : query.limit;
    if (!Number.isInteger(limit) || limit < 1 || limit > MAX_ENTITY_HISTORY_LIMIT) {
      throw new OfflineQueryError("invalid entity history limit");
    }
    const cursor = query.cursor ? decodeHistoryCursor(query.cursor) : null;
    const matching = (this.snapshot.history ?? [])
      .filter(event => event.entityId === entityId)
      .filter(event => historyEventMatchesFilter(event, filter))
      .filter(event => cursor === null || historyEventAfterCursor(event, cursor))
      .sort(compareHistorySnapshotEvents);
    const items = matching.slice(0, limit);
    const last = items.at(-1);
    return {
      items: items.map(event => this.mapHistoryEvent(event)),
      nextCursor: matching.length > limit && last ? encodeHistoryCursor(last.occurredAt, last.id) : null,
    };
  }

  getStats(): OfflineStats {
    let totalItems = 0;
    let totalLocations = 0;
    let totalItemPrice = 0;
    let totalWithWarranty = 0;
    const now = new Date().toISOString().slice(0, 10);
    for (const entity of this.snapshot.entities) {
      const type = this.index.getEntityType(entity.entityTypeId);
      if (!type) {
        continue;
      }
      if (type.isLocation) {
        totalLocations += 1;
        continue;
      }
      if (entity.archived) {
        continue;
      }
      totalItems += 1;
      totalItemPrice += entity.purchasePrice * entity.quantity;
      if (entity.lifetimeWarranty || (hasId(entity.warrantyExpires) && entity.warrantyExpires > now)) {
        totalWithWarranty += 1;
      }
    }
    return {
      totalUsers: 0,
      totalItems,
      totalLocations,
      totalTags: this.snapshot.tags.length,
      totalItemPrice,
      totalWithWarranty,
    };
  }
}

export function createOfflineCollectionReader(snapshot: OfflineSnapshotV1): OfflineCollectionReader {
  return new OfflineCollectionReader(snapshot);
}
