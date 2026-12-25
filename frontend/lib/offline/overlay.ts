import type { OfflineSnapshotField, OfflineSnapshotV1 } from "./types";
import {
  isJsonRecord,
  readWriteBasis,
  type OfflineCommandResult,
  type OfflineLocalEffect,
  type OfflineWriteAttachment,
  type OfflineWriteEntity,
  type OfflineWriteMaintenanceEntry,
  type OfflineWriteSnapshot,
  type OfflineWriteTemplate,
  type StoredOfflineConfirmedResult,
  type StoredOfflineOperation,
  type StoredOfflineOverlay,
} from "./write-queue";

type UnknownRecord = Record<string, unknown>;

const ENTITY_PATCH_EXCLUDED_KEYS = new Set(["id", "version", "fields", "attachments", "tagIds"]);
const ENTITY_PLACEMENT_KEYS = new Set(["parentId", "locationId", "entityTypeId", "syncChildEntityLocations"]);

function fnv1a32(input: string, seed: number): number {
  let hash = seed >>> 0;
  for (let index = 0; index < input.length; index += 1) {
    hash ^= input.charCodeAt(index);
    hash = Math.imul(hash, 16777619) >>> 0;
  }
  return hash >>> 0;
}

/**
 * Deterministic provisional UUID for copied local metadata that has not been
 * confirmed by the server yet. The same duplicate/newEntityId pair always
 * produces the same local placeholder IDs and never reuses source IDs.
 */
function provisionalDuplicateId(seed: string): string {
  const hex = [1, 2, 3, 4]
    .map(salt =>
      fnv1a32(seed, 0x811c9dc5 ^ salt)
        .toString(16)
        .padStart(8, "0")
    )
    .join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-8${hex.slice(17, 20)}-${hex.slice(20, 32)}`;
}

function findEntity(snapshot: OfflineWriteSnapshot, entityId: string | undefined): OfflineWriteEntity | undefined {
  return entityId ? snapshot.entities.find(entity => entity.id === entityId) : undefined;
}

function findAttachment(
  snapshot: OfflineWriteSnapshot,
  attachmentId: string | undefined
):
  | {
      entity: OfflineWriteEntity;
      attachment: OfflineWriteAttachment;
      index: number;
    }
  | undefined {
  if (!attachmentId) {
    return undefined;
  }
  for (const entity of snapshot.entities) {
    const index = entity.attachments.findIndex(attachment => attachment.id === attachmentId);
    if (index >= 0) {
      return { entity, attachment: entity.attachments[index]!, index };
    }
  }
  return undefined;
}

function upsertById<T extends { id: string }>(items: T[], record: T): void {
  const index = items.findIndex(item => item.id === record.id);
  if (index >= 0) {
    items[index] = record;
  } else {
    items.push(record);
  }
}

function removeById<T extends { id: string }>(items: T[] | undefined, id: string | undefined): void {
  if (!items || !id) {
    return;
  }
  const index = items.findIndex(item => item.id === id);
  if (index >= 0) {
    items.splice(index, 1);
  }
}

function patchEntityScalars(target: UnknownRecord, set: UnknownRecord | undefined): void {
  if (!set) {
    return;
  }
  for (const [key, value] of Object.entries(set)) {
    if (ENTITY_PATCH_EXCLUDED_KEYS.has(key)) {
      continue;
    }
    if (Object.hasOwn(target, key) || ENTITY_PLACEMENT_KEYS.has(key)) {
      target[key] = value;
    }
  }
}

function patchRecordScalars(target: UnknownRecord, set: UnknownRecord | undefined, excluded: string[]): void {
  if (!set) {
    return;
  }
  const skipped = new Set(excluded);
  for (const [key, value] of Object.entries(set)) {
    if (skipped.has(key)) {
      continue;
    }
    if (Object.hasOwn(target, key)) {
      target[key] = value;
    }
  }
}

function ensureTemplates(snapshot: OfflineWriteSnapshot): OfflineWriteTemplate[] {
  if (!Array.isArray(snapshot.templates)) {
    snapshot.templates = [];
  }
  return snapshot.templates;
}

function ensureMaintenanceEntries(snapshot: OfflineWriteSnapshot): OfflineWriteMaintenanceEntry[] {
  if (!Array.isArray(snapshot.maintenanceEntries)) {
    snapshot.maintenanceEntries = [];
  }
  return snapshot.maintenanceEntries;
}

function applyAttachmentEffect(snapshot: OfflineWriteSnapshot, effect: OfflineLocalEffect): void {
  const kind = effect.kind;
  if (kind === "attachment.createFile" || kind === "attachment.createLink") {
    const entity = findEntity(snapshot, effect.entityId);
    if (!entity) {
      return;
    }
    const attachment: OfflineWriteAttachment = effect.attachment
      ? structuredClone(effect.attachment)
      : {
          id: effect.attachmentId ?? "",
          kind: "original",
          type: effect.attachmentType ?? (kind === "attachment.createLink" ? "link" : "attachment"),
          primary: Boolean(effect.primary),
          title: effect.title ?? "",
          mimeType: kind === "attachment.createLink" ? "link/url" : (effect.mimeType ?? "application/octet-stream"),
          sizeBytes: kind === "attachment.createLink" ? 0 : (effect.sizeBytes ?? 0),
          externalLink: kind === "attachment.createLink",
          url: kind === "attachment.createLink" ? (effect.url ?? null) : null,
        };
    if (!attachment.id) {
      return;
    }
    if (attachment.primary) {
      for (const existing of entity.attachments) {
        if (existing.kind === "original" && existing.type === "photo") {
          existing.primary = false;
        }
      }
    }
    upsertById(entity.attachments, attachment);
    return;
  }

  if (kind === "attachment.update") {
    const found = findAttachment(snapshot, effect.attachment?.id ?? effect.attachmentId);
    if (!found) {
      return;
    }
    const set = effect.set;
    if (set?.primary === true) {
      for (const existing of found.entity.attachments) {
        if (existing.id !== found.attachment.id && existing.kind === "original" && existing.type === "photo") {
          existing.primary = false;
        }
      }
    }
    if (effect.attachment) {
      const merged = { ...found.attachment, ...structuredClone(effect.attachment) };
      found.entity.attachments[found.index] = merged;
    }
    patchRecordScalars(found.attachment as unknown as UnknownRecord, set, ["id", "version"]);
    return;
  }

  if (kind === "attachment.delete") {
    const attachmentId = effect.attachmentId ?? effect.attachment?.id;
    const found = findAttachment(snapshot, attachmentId);
    if (!found || !attachmentId) {
      return;
    }
    const thumbnailId = found.attachment.thumbnailId;
    found.entity.attachments = found.entity.attachments.filter(attachment => {
      if (attachment.id === attachmentId) {
        return false;
      }
      if (attachment.parentAttachmentId === attachmentId) {
        return false;
      }
      if (thumbnailId && attachment.id === thumbnailId) {
        return false;
      }
      return true;
    });
  }
}

/**
 * Apply one local effect overlay onto a snapshot. This only computes the local
 * view; it never changes the confirmed server snapshot or issues a request.
 */
export function applyLocalEffect(
  snapshot: OfflineWriteSnapshot,
  effect: OfflineLocalEffect,
  confirmedSnapshot: OfflineWriteSnapshot = snapshot
): OfflineWriteSnapshot {
  const kind = effect.kind;

  if (kind === "entity.create" || kind === "entity.createFromTemplate" || kind === "entity.duplicate") {
    if (effect.entity) {
      upsertById(snapshot.entities, structuredClone(effect.entity));
      return snapshot;
    }
    if (kind === "entity.duplicate" && effect.sourceId) {
      const confirmedSource = findEntity(confirmedSnapshot, effect.sourceId);
      const source = confirmedSource ?? findEntity(snapshot, effect.sourceId);
      const newId = effect.newEntityId ?? effect.entityId;
      if (!source || !newId) {
        return snapshot;
      }
      const duplicate = structuredClone(source) as OfflineWriteEntity;
      duplicate.id = newId;
      duplicate.assetId = "";
      delete duplicate.version;
      duplicate.name = `${effect.copyPrefix ?? ""}${source.name}`;
      if (effect.copyCustomFields === false) {
        duplicate.fields = [];
      } else {
        duplicate.fields = duplicate.fields.map(field => ({
          ...field,
          id: provisionalDuplicateId(`${newId}|field|${field.id}`),
        }));
      }
      if (effect.copyAttachments === false) {
        duplicate.attachments = [];
      } else {
        // Copy only server-confirmed attachment metadata into fresh local
        // placeholders. Pending local attachments have no version and are not
        // silently duplicated; new IDs are not downloaded until fetched.
        const confirmed = source.attachments.filter(
          attachment => typeof attachment.version === "string" && attachment.version.length > 0
        );
        const idMap = new Map(
          confirmed.map(attachment => [attachment.id, provisionalDuplicateId(`${newId}|attachment|${attachment.id}`)])
        );
        const copied: OfflineWriteAttachment[] = [];
        for (const attachment of confirmed) {
          if (attachment.kind === "thumbnail" && !idMap.has(attachment.parentAttachmentId ?? "")) {
            continue;
          }
          const placeholder = structuredClone(attachment);
          placeholder.id = idMap.get(attachment.id)!;
          delete placeholder.version;
          if (placeholder.thumbnailId) {
            const mappedThumbnail = idMap.get(placeholder.thumbnailId);
            if (mappedThumbnail) {
              placeholder.thumbnailId = mappedThumbnail;
            } else {
              delete placeholder.thumbnailId;
            }
          }
          if (placeholder.kind === "thumbnail" && placeholder.parentAttachmentId) {
            placeholder.parentAttachmentId = idMap.get(placeholder.parentAttachmentId)!;
          }
          copied.push(placeholder);
        }
        duplicate.attachments = copied;
      }
      if (effect.copyMaintenance !== false) {
        const copiedEntries: OfflineWriteMaintenanceEntry[] = [];
        for (const entry of confirmedSnapshot.maintenanceEntries ?? []) {
          if (entry.entityId === source.id && typeof entry.version === "string" && entry.version.length > 0) {
            const copiedEntry = structuredClone(entry);
            copiedEntry.id = provisionalDuplicateId(`${newId}|maintenance|${entry.id}`);
            copiedEntry.entityId = newId;
            delete copiedEntry.version;
            copiedEntries.push(copiedEntry);
          }
        }
        if (copiedEntries.length > 0) {
          snapshot.maintenanceEntries = [...(snapshot.maintenanceEntries ?? []), ...copiedEntries];
        }
      }
      upsertById(snapshot.entities, duplicate);
    }
    return snapshot;
  }

  if (kind === "entity.update" || kind === "entity.move") {
    const entity = findEntity(snapshot, effect.entityId ?? effect.entity?.id);
    if (!entity) {
      return snapshot;
    }
    if (effect.entity) {
      const merged = { ...entity, ...structuredClone(effect.entity) };
      upsertById(snapshot.entities, merged);
      return snapshot;
    }
    const previousSync = Boolean(entity.syncChildEntityLocations);
    patchEntityScalars(entity as unknown as UnknownRecord, effect.set);
    if (kind === "entity.move") {
      const effectiveSync =
        typeof effect.set?.syncChildEntityLocations === "boolean" ? effect.set.syncChildEntityLocations : previousSync;
      if (effectiveSync && Array.isArray(effect.children)) {
        const childIds = new Set(
          effect.children
            .map(child => (child && typeof child === "object" && "id" in child ? child.id : null))
            .filter((id): id is string => typeof id === "string" && id.length > 0)
        );
        for (const candidate of snapshot.entities) {
          if (candidate.id !== entity.id && childIds.has(candidate.id) && candidate.parentId === entity.id) {
            candidate.locationId = null;
          }
        }
      }
      return snapshot;
    }
    if (effect.tags) {
      const tags = new Set(entity.tagIds);
      for (const tagId of effect.tags.add ?? []) {
        tags.add(tagId);
      }
      for (const tagId of effect.tags.remove ?? []) {
        tags.delete(tagId);
      }
      entity.tagIds = [...tags];
    }
    if (effect.fields) {
      const fields: OfflineSnapshotField[] = [...entity.fields];
      for (const field of effect.fields.set ?? []) {
        const index = fields.findIndex(existing => existing.id === field.id);
        if (index >= 0) {
          fields[index] = structuredClone(field);
        } else {
          fields.push(structuredClone(field));
        }
      }
      if (effect.fields.remove) {
        const removed = new Set(effect.fields.remove);
        entity.fields = fields.filter(field => !removed.has(field.id));
      } else {
        entity.fields = fields;
      }
    }
    return snapshot;
  }

  if (kind === "entity.delete") {
    const entityId = effect.entityId ?? effect.entity?.id;
    removeById(snapshot.entities, entityId);
    if (entityId) {
      for (const candidate of snapshot.entities) {
        if (candidate.parentId === entityId) {
          candidate.parentId = null;
        }
        if (candidate.locationId === entityId) {
          candidate.locationId = null;
        }
      }
      if (Array.isArray(snapshot.maintenanceEntries)) {
        snapshot.maintenanceEntries = snapshot.maintenanceEntries.filter(entry => entry.entityId !== entityId);
      }
    }
    return snapshot;
  }

  if (kind === "tag.create") {
    if (effect.tag) {
      upsertById(snapshot.tags, structuredClone(effect.tag));
    }
    return snapshot;
  }
  if (kind === "tag.update") {
    const tagId = effect.tagId ?? effect.tag?.id;
    const tag = tagId ? snapshot.tags.find(entry => entry.id === tagId) : undefined;
    if (!tag) {
      return snapshot;
    }
    if (effect.tag) {
      upsertById(snapshot.tags, { ...tag, ...structuredClone(effect.tag) });
      return snapshot;
    }
    patchRecordScalars(tag as unknown as UnknownRecord, effect.set, ["id", "version"]);
    return snapshot;
  }
  if (kind === "tag.delete") {
    const tagId = effect.tagId ?? effect.tag?.id;
    removeById(snapshot.tags, tagId);
    if (tagId) {
      const nilParent = "00000000-0000-0000-0000-000000000000";
      for (const child of snapshot.tags) {
        if (child.parentId === tagId) {
          child.parentId = nilParent;
        }
      }
      for (const entity of snapshot.entities) {
        entity.tagIds = entity.tagIds.filter(id => id !== tagId);
      }
    }
    return snapshot;
  }

  if (kind === "entityType.create") {
    if (effect.entityType) {
      upsertById(snapshot.entityTypes, structuredClone(effect.entityType));
    }
    return snapshot;
  }
  if (kind === "entityType.update") {
    const typeId = effect.entityTypeId ?? effect.entityType?.id;
    const type = typeId ? snapshot.entityTypes.find(entry => entry.id === typeId) : undefined;
    if (!type) {
      return snapshot;
    }
    if (effect.entityType) {
      upsertById(snapshot.entityTypes, {
        ...type,
        ...structuredClone(effect.entityType),
      });
      return snapshot;
    }
    patchRecordScalars(type as unknown as UnknownRecord, effect.set, ["id", "version"]);
    return snapshot;
  }
  if (kind === "entityType.delete") {
    removeById(snapshot.entityTypes, effect.entityTypeId ?? effect.entityType?.id);
    return snapshot;
  }

  if (kind === "template.create") {
    if (effect.template) {
      upsertById(ensureTemplates(snapshot), structuredClone(effect.template));
    }
    return snapshot;
  }
  if (kind === "template.update") {
    const templateId = effect.templateId ?? effect.template?.id;
    const templates = ensureTemplates(snapshot);
    const template = templateId ? templates.find(entry => entry.id === templateId) : undefined;
    if (!template) {
      return snapshot;
    }
    if (effect.template) {
      upsertById(templates, { ...template, ...structuredClone(effect.template) });
      return snapshot;
    }
    patchRecordScalars(template as unknown as UnknownRecord, effect.set, ["id", "version"]);
    return snapshot;
  }
  if (kind === "template.delete") {
    const templateId = effect.templateId ?? effect.template?.id;
    removeById(ensureTemplates(snapshot), templateId);
    if (templateId) {
      for (const entityType of snapshot.entityTypes) {
        if (entityType.defaultTemplateId === templateId) {
          entityType.defaultTemplateId = null;
        }
      }
    }
    return snapshot;
  }

  if (kind === "maintenance.create") {
    if (effect.maintenanceEntry) {
      upsertById(ensureMaintenanceEntries(snapshot), structuredClone(effect.maintenanceEntry));
    }
    return snapshot;
  }
  if (kind === "maintenance.update") {
    const maintenanceId = effect.maintenanceId ?? effect.maintenanceEntry?.id;
    const entries = ensureMaintenanceEntries(snapshot);
    const entry = maintenanceId ? entries.find(item => item.id === maintenanceId) : undefined;
    if (!entry) {
      return snapshot;
    }
    if (effect.maintenanceEntry) {
      upsertById(entries, { ...entry, ...structuredClone(effect.maintenanceEntry) });
      return snapshot;
    }
    patchRecordScalars(entry as unknown as UnknownRecord, effect.set, ["id", "version"]);
    return snapshot;
  }
  if (kind === "maintenance.delete") {
    removeById(ensureMaintenanceEntries(snapshot), effect.maintenanceId ?? effect.maintenanceEntry?.id);
    return snapshot;
  }

  if (
    kind === "attachment.createFile" ||
    kind === "attachment.createLink" ||
    kind === "attachment.update" ||
    kind === "attachment.delete"
  ) {
    applyAttachmentEffect(snapshot, effect);
  }
  return snapshot;
}

/** Apply authoritative accepted records/removals from one command result. */
export function applyCommandResult(snapshot: OfflineWriteSnapshot, result: OfflineCommandResult): OfflineWriteSnapshot {
  const records = result.records;
  if (records) {
    for (const entity of records.entities ?? []) {
      upsertById(snapshot.entities, structuredClone(entity));
    }
    for (const tag of records.tags ?? []) {
      upsertById(snapshot.tags, structuredClone(tag));
    }
    for (const entityType of records.entityTypes ?? []) {
      upsertById(snapshot.entityTypes, structuredClone(entityType));
    }
    if (records.templates?.length) {
      const templates = ensureTemplates(snapshot);
      for (const template of records.templates) {
        upsertById(templates, structuredClone(template));
      }
    }
    if (records.maintenanceEntries?.length) {
      const entries = ensureMaintenanceEntries(snapshot);
      for (const entry of records.maintenanceEntries) {
        upsertById(entries, structuredClone(entry));
      }
    }
  }

  const removed = result.removed;
  if (removed) {
    for (const id of removed.entities ?? []) {
      removeById(snapshot.entities, id);
    }
    for (const id of removed.tags ?? []) {
      removeById(snapshot.tags, id);
      for (const entity of snapshot.entities) {
        entity.tagIds = entity.tagIds.filter(tagId => tagId !== id);
      }
    }
    for (const id of removed.entityTypes ?? []) {
      removeById(snapshot.entityTypes, id);
    }
    for (const id of removed.templates ?? []) {
      removeById(snapshot.templates, id);
    }
    for (const id of removed.maintenanceEntries ?? []) {
      removeById(snapshot.maintenanceEntries, id);
    }
    const removedAttachments = new Set(removed.attachments ?? []);
    if (removedAttachments.size > 0) {
      for (const entity of snapshot.entities) {
        entity.attachments = entity.attachments.filter(attachment => {
          if (removedAttachments.has(attachment.id)) {
            return false;
          }
          if (attachment.parentAttachmentId && removedAttachments.has(attachment.parentAttachmentId)) {
            return false;
          }
          if (attachment.thumbnailId && removedAttachments.has(attachment.thumbnailId)) {
            delete attachment.thumbnailId;
          }
          return true;
        });
      }
    }
  }
  return snapshot;
}

function resultShouldOverlayBase(base: OfflineWriteSnapshot, record: StoredOfflineConfirmedResult): boolean {
  const basis = readWriteBasis(base);
  if (!basis) {
    return true;
  }
  return record.stateRevision > basis.stateRevision;
}

/**
 * Build the visible local snapshot: confirmed base, accepted results not yet
 * represented by that base, then remaining local overlays in save order.
 * Confirmed results are ordered by server stateRevision, never by device time.
 */
export function buildLocalSnapshot(
  base: OfflineSnapshotV1,
  confirmedResults: readonly StoredOfflineConfirmedResult[],
  overlays: readonly StoredOfflineOverlay[]
): OfflineWriteSnapshot {
  const confirmed = structuredClone(base) as unknown as OfflineWriteSnapshot;
  const results = [...confirmedResults]
    .filter(record => resultShouldOverlayBase(confirmed, record))
    .sort((left, right) => left.stateRevision - right.stateRevision || left.sequence - right.sequence);
  for (const record of results) {
    applyCommandResult(confirmed, record.result);
  }
  const snapshot = structuredClone(confirmed);

  const orderedOverlays = [...overlays].sort(
    (left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId)
  );
  for (const overlay of orderedOverlays) {
    applyLocalEffect(snapshot, overlay.effect, confirmed);
  }
  return snapshot;
}

function collectFileIdsFromEffect(value: unknown, target: Set<string>): void {
  if (Array.isArray(value)) {
    for (const entry of value) {
      collectFileIdsFromEffect(entry, target);
    }
    return;
  }
  if (!isJsonRecord(value)) {
    return;
  }
  for (const [key, entry] of Object.entries(value)) {
    if ((key === "fileId" || key === "attachmentId") && typeof entry === "string" && entry.length > 0) {
      target.add(entry);
      continue;
    }
    if ((key === "outgoingFileIds" || key === "neededFileIds" || key === "fileIds") && Array.isArray(entry)) {
      for (const id of entry) {
        if (typeof id === "string" && id.length > 0) {
          target.add(id);
        }
      }
      continue;
    }
    if (key === "attachments" && Array.isArray(entry)) {
      for (const attachment of entry) {
        if (!isJsonRecord(attachment)) {
          continue;
        }
        if (typeof attachment.id === "string" && attachment.id.length > 0) {
          target.add(attachment.id);
        }
        if (typeof attachment.thumbnailId === "string" && attachment.thumbnailId.length > 0) {
          target.add(attachment.thumbnailId);
        }
      }
      continue;
    }
    collectFileIdsFromEffect(entry, target);
  }
}

function collectAttachmentIds(records: unknown, target: Set<string>): void {
  if (!isJsonRecord(records)) {
    return;
  }
  const entities = records.entities;
  if (!Array.isArray(entities)) {
    return;
  }
  for (const entity of entities) {
    if (!isJsonRecord(entity) || !Array.isArray(entity.attachments)) {
      continue;
    }
    for (const attachment of entity.attachments) {
      if (!isJsonRecord(attachment)) {
        continue;
      }
      if (typeof attachment.id === "string" && attachment.id.length > 0) {
        target.add(attachment.id);
      }
      if (typeof attachment.thumbnailId === "string" && attachment.thumbnailId.length > 0) {
        target.add(attachment.thumbnailId);
      }
    }
  }
}

/**
 * Downloaded/outgoing file IDs still needed by queued work, local overlays or
 * confirmed results not yet represented by the base snapshot. Snapshot swaps
 * and selection changes preserve these files.
 */
export function queueNeededFileIds(
  operations: readonly Pick<StoredOfflineOperation, "outgoingFileIds" | "status">[],
  overlays: readonly Pick<StoredOfflineOverlay, "effect">[],
  confirmedResults: readonly Pick<StoredOfflineConfirmedResult, "result">[]
): string[] {
  const ids = new Set<string>();
  for (const operation of operations) {
    if (operation.status === "accepted") {
      continue;
    }
    for (const fileId of operation.outgoingFileIds ?? []) {
      if (typeof fileId === "string" && fileId.length > 0) {
        ids.add(fileId);
      }
    }
  }
  for (const overlay of overlays) {
    collectFileIdsFromEffect(overlay.effect, ids);
  }
  for (const record of confirmedResults) {
    collectAttachmentIds(record.result.records, ids);
  }
  return [...ids];
}
