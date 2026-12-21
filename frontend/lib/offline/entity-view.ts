import type { EntityOut, EntitySummary, ItemAttachment, TagSummary } from "~~/lib/api/types/data-contracts";
import { findSnapshotAttachment } from "./files";
import type { OfflineSnapshotAttachment, OfflineSnapshotEntity, OfflineSnapshotV1 } from "./types";

function summaryFor(snapshot: OfflineSnapshotV1, id: string | null | undefined): EntitySummary | null {
  if (!id) return null;
  const entity = snapshot.entities.find(entry => entry.id === id);
  if (!entity) return null;
  const type = snapshot.entityTypes.find(entry => entry.id === entity.entityTypeId);
  return {
    id: entity.id,
    name: entity.name,
    assetId: entity.assetId,
    description: entity.description,
    archived: entity.archived,
    insured: entity.insured,
    quantity: entity.quantity,
    createdAt: entity.createdAt,
    updatedAt: entity.updatedAt,
    entityType: type
      ? {
          id: type.id,
          name: type.name,
          description: type.description,
          isLocation: type.isLocation,
          icon: type.icon,
        }
      : null,
    imageId:
      entity.attachments.find(attachment => attachment.primary && attachment.kind === "original")?.thumbnailId ?? null,
    itemCount: 0,
    thumbnailId:
      entity.attachments.find(attachment => attachment.primary && attachment.kind === "original")?.thumbnailId ?? null,
  } as unknown as EntitySummary;
}

function thumbnailFor(
  snapshot: OfflineSnapshotV1,
  entity: OfflineSnapshotEntity,
  original: OfflineSnapshotAttachment
): OfflineSnapshotAttachment | null {
  if (original.thumbnailId) {
    const byId = findSnapshotAttachment(snapshot, original.thumbnailId);
    if (byId) return byId;
  }
  const local = entity.attachments.find(
    attachment => attachment.kind === "thumbnail" && attachment.parentAttachmentId === original.id
  );
  if (local) return local;
  for (const other of snapshot.entities) {
    const match = other.attachments.find(
      attachment => attachment.kind === "thumbnail" && attachment.parentAttachmentId === original.id
    );
    if (match) return match;
  }
  return null;
}

function toItemAttachment(
  snapshot: OfflineSnapshotV1,
  entity: OfflineSnapshotEntity,
  original: OfflineSnapshotAttachment
): ItemAttachment {
  const thumbnail = thumbnailFor(snapshot, entity, original);
  return {
    id: original.id,
    createdAt: entity.createdAt,
    updatedAt: entity.updatedAt,
    type: original.type,
    primary: original.primary,
    path: original.externalLink ? (original.url ?? "") : "",
    title: original.title,
    mimeType: original.mimeType,
    thumbnail: thumbnail
      ? ({
          id: thumbnail.id,
          type: "thumbnail",
          title: thumbnail.title,
          mimeType: thumbnail.mimeType,
          path: "",
          primary: false,
          createdAt: entity.createdAt,
          updatedAt: entity.updatedAt,
        } as unknown as ItemAttachment["thumbnail"])
      : (undefined as unknown as ItemAttachment["thumbnail"]),
  };
}

/** Read-only item/location view built from the saved collection snapshot. */
export function buildOfflineEntityView(snapshot: OfflineSnapshotV1, entityId: string): EntityOut | null {
  const entity = snapshot.entities.find(entry => entry.id === entityId);
  if (!entity) return null;
  const entityType = snapshot.entityTypes.find(entry => entry.id === entity.entityTypeId) ?? null;
  const tags: TagSummary[] = snapshot.tags
    .filter(tag => entity.tagIds.includes(tag.id))
    .map(tag => ({
      id: tag.id,
      name: tag.name,
      description: tag.description,
      color: tag.color,
      icon: tag.icon,
      parentId: tag.parentId,
      createdAt: entity.createdAt,
      updatedAt: entity.updatedAt,
    }));

  const attachments = entity.attachments
    .filter(attachment => attachment.kind === "original")
    .map(attachment => toItemAttachment(snapshot, entity, attachment));

  const view = {
    id: entity.id,
    assetId: entity.assetId,
    name: entity.name,
    description: entity.description,
    notes: entity.notes,
    quantity: entity.quantity,
    insured: entity.insured,
    archived: entity.archived,
    createdAt: entity.createdAt,
    updatedAt: entity.updatedAt,
    serialNumber: entity.serialNumber,
    modelNumber: entity.modelNumber,
    manufacturer: entity.manufacturer,
    purchaseDate: entity.purchaseDate ?? "",
    purchaseFrom: entity.purchaseFrom,
    purchasePrice: entity.purchasePrice,
    soldDate: entity.soldDate ?? "",
    soldTo: entity.soldTo,
    soldPrice: entity.soldPrice,
    soldNotes: entity.soldNotes,
    lifetimeWarranty: entity.lifetimeWarranty,
    warrantyExpires: entity.warrantyExpires ?? "",
    warrantyDetails: entity.warrantyDetails,
    fields: entity.fields.map(field => ({
      id: field.id,
      type: field.type,
      name: field.name,
      textValue: field.textValue,
      numberValue: field.numberValue,
      booleanValue: field.booleanValue,
      timeValue: field.timeValue,
    })),
    attachments,
    children: [],
    itemCount: 0,
    totalPrice: 0,
    syncChildEntityLocations: false,
    thumbnailId:
      entity.attachments.find(attachment => attachment.primary && attachment.kind === "original")?.thumbnailId ?? null,
    imageId: null,
    locationId: entity.locationId ?? null,
    parent: summaryFor(snapshot, entity.parentId),
    location: summaryFor(snapshot, entity.locationId ?? entity.parentId),
    tags,
    entityType: entityType
      ? ({
          id: entityType.id,
          name: entityType.name,
          description: entityType.description,
          isLocation: entityType.isLocation,
          icon: entityType.icon,
          createdAt: entity.createdAt,
          updatedAt: entity.updatedAt,
          defaultTemplateId: "",
        } as unknown as NonNullable<EntityOut["entityType"]>)
      : null,
  };
  return view as unknown as EntityOut;
}

export function snapshotHasOfflineEntity(snapshot: OfflineSnapshotV1 | null, entityId: string): boolean {
  return Boolean(snapshot?.entities.some(entity => entity.id === entityId));
}
