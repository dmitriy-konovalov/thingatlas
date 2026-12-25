import type {
  EntityTypeCreate,
  EntityTypeSummary,
  EntityTypeUpdate,
  TagCreate,
  TagOut,
} from "~~/lib/api/types/data-contracts";
import {
  generateCommandId,
  submitCollectionWrite,
  supportsOnlineFallback,
  type OfflineSyncClient,
  type OfflineWriteSnapshot,
  type StoredOfflineOperation,
} from "~~/lib/offline";
import {
  NIL_UUID,
  buildEntityTagPatchDraft,
  buildEntityTypeCreateDraft,
  buildEntityTypeDeleteDraft,
  buildEntityTypeUpdateDraft,
  buildTagCreateDraft,
  buildTagDeleteDraft,
  buildTagUpdateDraft,
  normalizeReferenceParentId,
  normalizeTemplateId,
  type EntityTypeRecordInput,
  type EntityTypeWriteValues,
  type TagRecordInput,
  type TagWriteValues,
} from "~~/lib/offline/reference-forms";
import { useOfflineMode } from "./use-offline-mode";
import { useViewPreferences } from "./use-preferences";
import { useUserApi } from "./use-api";

export interface ReferenceWriteResult<T = unknown> {
  saved: boolean;
  queued: boolean;
  changed?: boolean;
  data?: T;
  reason?: string;
}

interface LocalWriteContext {
  client: OfflineSyncClient | null;
  collectionId: string;
  snapshot: OfflineWriteSnapshot | null;
  operations: StoredOfflineOperation[];
}

function nowIso(): string {
  return new Date().toISOString();
}

function localTagFromRecord(record: TagRecordInput, existing?: TagOut | null): TagOut {
  const timestamp = nowIso();
  return {
    id: record.id,
    parentId: normalizeReferenceParentId(record.parentId),
    name: record.name,
    description: record.description,
    color: record.color,
    icon: record.icon,
    createdAt: existing?.createdAt ?? timestamp,
    updatedAt: timestamp,
    children: existing?.children ?? [],
  };
}

function localEntityTypeFromRecord(
  record: EntityTypeRecordInput,
  existing?: EntityTypeSummary | null
): EntityTypeSummary {
  const timestamp = nowIso();
  const defaultTemplateId = normalizeTemplateId(record.defaultTemplateId) ?? "";
  return {
    id: record.id,
    name: record.name,
    description: record.description ?? "",
    isLocation: record.isLocation,
    icon: record.icon,
    defaultTemplateId,
    defaultTemplate: {
      id: defaultTemplateId,
      name: defaultTemplateId ? (existing?.defaultTemplate?.name ?? "") : "",
      description: defaultTemplateId ? (existing?.defaultTemplate?.description ?? "") : "",
      createdAt: existing?.defaultTemplate?.createdAt ?? timestamp,
      updatedAt: timestamp,
    },
    createdAt: existing?.createdAt ?? timestamp,
    updatedAt: timestamp,
  };
}

function tagRecordFromApi(tag: TagOut): TagRecordInput {
  return {
    id: tag.id,
    parentId: tag.parentId ?? NIL_UUID,
    name: tag.name,
    description: tag.description,
    color: tag.color,
    icon: tag.icon,
  };
}

function entityTypeRecordFromApi(type: EntityTypeSummary): EntityTypeRecordInput {
  return {
    id: type.id,
    name: type.name,
    description: type.description,
    isLocation: type.isLocation,
    icon: type.icon,
    defaultTemplateId: type.defaultTemplateId || null,
  };
}

/**
 * Shared write path for tag and entity-type screens. A visible write-prepared
 * collection always queues a domain command; only collections without a local
 * write copy fall back to the ordinary online REST API.
 */
export function useReferenceWrite() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const api = useUserApi();

  function activeCollectionId(): string {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? "";
  }

  async function localContext(): Promise<LocalWriteContext> {
    const client = offline.getClient();
    const collectionId = activeCollectionId();
    if (!client || !collectionId) {
      return { client, collectionId, snapshot: null, operations: [] };
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (!view?.visible || !view.snapshot) {
      return { client, collectionId, snapshot: null, operations: [] };
    }
    return {
      client,
      collectionId,
      snapshot: view.snapshot,
      operations: view.operations,
    };
  }

  async function submit<T>(
    context: LocalWriteContext,
    draft: ReturnType<typeof buildTagCreateDraft>,
    localData: T,
    onlineFallback: () => Promise<{ data?: T; error?: unknown }>
  ): Promise<ReferenceWriteResult<T>> {
    const result = await submitCollectionWrite(context.client, {
      collectionId: context.collectionId,
      draft,
      onlineFallback,
    });
    if (result.kind === "queued") {
      await offline.refresh();
      return { saved: true, queued: true, changed: true, data: localData };
    }
    if (result.kind === "online") {
      const online = result.result;
      if (online.error) {
        return { saved: false, queued: false, reason: "online_failed" };
      }
      return { saved: true, queued: false, changed: true, data: online.data };
    }
    return { saved: false, queued: false, reason: result.reason };
  }

  async function createTag(values: TagWriteValues): Promise<ReferenceWriteResult<TagOut>> {
    const context = await localContext();
    const tagId = generateCommandId();
    const commandId = generateCommandId();
    const draft = buildTagCreateDraft({ ...values, tagId, commandId }, context.operations);
    const localTag = localTagFromRecord({
      id: tagId,
      parentId: values.parentId,
      name: values.name,
      description: values.description,
      color: values.color,
      icon: values.icon,
    });
    const parentId = normalizeReferenceParentId(values.parentId);
    const payload: TagCreate = {
      name: values.name,
      description: values.description,
      color: values.color,
      icon: values.icon,
      ...(parentId !== NIL_UUID ? { parentId } : {}),
    };
    return submit(context, draft, localTag, () => api.tags.create(payload));
  }

  async function updateTag(
    tagId: string,
    values: Partial<TagWriteValues>,
    fallback?: TagOut | null
  ): Promise<ReferenceWriteResult<TagOut>> {
    const context = await localContext();
    const snapshotTag = context.snapshot?.tags.find(tag => tag.id === tagId);
    const current: TagRecordInput = snapshotTag
      ? {
          id: snapshotTag.id,
          parentId: snapshotTag.parentId ?? NIL_UUID,
          name: snapshotTag.name,
          description: snapshotTag.description,
          color: snapshotTag.color,
          icon: snapshotTag.icon,
          version: snapshotTag.version,
        }
      : fallback
        ? tagRecordFromApi(fallback)
        : {
            id: tagId,
            parentId: NIL_UUID,
            name: "",
            description: "",
            color: "",
            icon: "",
          };
    const nextValues: TagWriteValues = {
      name: values.name ?? current.name,
      description: values.description ?? current.description,
      color: values.color ?? current.color,
      icon: values.icon ?? current.icon,
      parentId: values.parentId !== undefined ? values.parentId : current.parentId,
    };
    const localTag = localTagFromRecord(
      {
        id: tagId,
        parentId: nextValues.parentId,
        name: nextValues.name,
        description: nextValues.description,
        color: nextValues.color,
        icon: nextValues.icon,
      },
      fallback
    );
    const parentId = normalizeReferenceParentId(nextValues.parentId);
    const payload = {
      name: nextValues.name,
      description: nextValues.description,
      color: nextValues.color,
      icon: nextValues.icon,
      ...(parentId !== NIL_UUID ? { parentId } : {}),
    } as TagCreate;
    const draft = buildTagUpdateDraft({ tagId, commandId: generateCommandId(), current, values }, context.operations);
    if (!draft) {
      const fallbackBlocked = await fallbackBlockReason(context, "tag.update");
      if (fallbackBlocked === "local") {
        return {
          saved: true,
          queued: false,
          changed: false,
          data: fallback ?? localTag,
        };
      }
      if (fallbackBlocked) {
        return { saved: false, queued: false, reason: fallbackBlocked };
      }
      return submitFallbackUpdate(() => api.tags.update(tagId, payload));
    }
    return submit(context, draft, localTag, () => api.tags.update(tagId, payload));
  }

  async function deleteTag(tagId: string, fallback?: TagOut | null): Promise<ReferenceWriteResult<void>> {
    const context = await localContext();
    const snapshotTag = context.snapshot?.tags.find(tag => tag.id === tagId);
    const current: TagRecordInput = snapshotTag
      ? {
          id: snapshotTag.id,
          parentId: snapshotTag.parentId ?? NIL_UUID,
          name: snapshotTag.name,
          description: snapshotTag.description,
          color: snapshotTag.color,
          icon: snapshotTag.icon,
          version: snapshotTag.version,
        }
      : fallback
        ? tagRecordFromApi(fallback)
        : {
            id: tagId,
            parentId: NIL_UUID,
            name: "",
            description: "",
            color: "",
            icon: "",
          };
    const draft = buildTagDeleteDraft({
      tagId,
      commandId: generateCommandId(),
      current,
      operations: context.operations,
    });
    if (!draft) {
      if (context.client) {
        const availability = await context.client.checkWriteAvailability(context.collectionId, {
          type: "tag.delete",
        });
        if (availability.available) {
          return { saved: false, queued: false, reason: "target_missing" };
        }
        if (!supportsOnlineFallback(availability)) {
          return { saved: false, queued: false, reason: availability.reason ?? "not_write_prepared" };
        }
      }
      return submitFallbackDelete(() => api.tags.delete(tagId));
    }
    return submit<void>(context, draft, undefined, () => api.tags.delete(tagId));
  }

  async function createEntityType(values: EntityTypeWriteValues): Promise<ReferenceWriteResult<EntityTypeSummary>> {
    const context = await localContext();
    const entityTypeId = generateCommandId();
    const commandId = generateCommandId();
    const draft = buildEntityTypeCreateDraft({
      ...values,
      entityTypeId,
      commandId,
    });
    const defaultTemplateId = normalizeTemplateId(values.defaultTemplateId);
    const localType = localEntityTypeFromRecord({
      id: entityTypeId,
      name: values.name,
      description: "",
      isLocation: values.isLocation,
      icon: values.icon,
      defaultTemplateId,
    });
    const payload = {
      name: values.name,
      icon: values.icon,
      isLocation: values.isLocation,
      ...(defaultTemplateId ? { defaultTemplateId } : {}),
    } as EntityTypeCreate;
    return submit(context, draft, localType, () => api.entityTypes.create(payload));
  }

  async function updateEntityType(
    entityTypeId: string,
    values: Partial<EntityTypeWriteValues>,
    fallback?: EntityTypeSummary | null
  ): Promise<ReferenceWriteResult<EntityTypeSummary>> {
    const context = await localContext();
    const snapshotType = context.snapshot?.entityTypes.find(type => type.id === entityTypeId);
    const current: EntityTypeRecordInput = snapshotType
      ? {
          id: snapshotType.id,
          name: snapshotType.name,
          description: snapshotType.description,
          isLocation: snapshotType.isLocation,
          icon: snapshotType.icon,
          defaultTemplateId: normalizeTemplateId(snapshotType.defaultTemplateId),
          version: snapshotType.version,
        }
      : fallback
        ? entityTypeRecordFromApi(fallback)
        : {
            id: entityTypeId,
            name: "",
            description: "",
            isLocation: false,
            icon: "",
          };
    const nextValues: EntityTypeWriteValues = {
      name: values.name ?? current.name,
      isLocation: values.isLocation ?? current.isLocation,
      icon: values.icon ?? current.icon,
      defaultTemplateId:
        values.defaultTemplateId !== undefined
          ? values.defaultTemplateId
          : normalizeTemplateId(current.defaultTemplateId),
    };
    const localType = localEntityTypeFromRecord(
      {
        id: entityTypeId,
        name: nextValues.name,
        description: current.description,
        isLocation: nextValues.isLocation,
        icon: nextValues.icon,
        defaultTemplateId: nextValues.defaultTemplateId,
      },
      fallback
    );
    const defaultTemplateId = normalizeTemplateId(nextValues.defaultTemplateId);
    const payload = {
      id: entityTypeId,
      name: nextValues.name,
      icon: nextValues.icon,
      isLocation: nextValues.isLocation,
      ...(defaultTemplateId ? { defaultTemplateId } : {}),
    } as EntityTypeUpdate;
    const draft = buildEntityTypeUpdateDraft(
      { entityTypeId, commandId: generateCommandId(), current, values },
      context.operations
    );
    if (!draft) {
      const fallbackBlocked = await fallbackBlockReason(context, "entityType.update");
      if (fallbackBlocked === "local") {
        return {
          saved: true,
          queued: false,
          changed: false,
          data: fallback ?? localType,
        };
      }
      if (fallbackBlocked) {
        return { saved: false, queued: false, reason: fallbackBlocked };
      }
      return submitFallbackUpdate(() => api.entityTypes.update(entityTypeId, payload));
    }
    return submit(context, draft, localType, () => api.entityTypes.update(entityTypeId, payload));
  }

  async function deleteEntityType(
    entityTypeId: string,
    fallback?: EntityTypeSummary | null
  ): Promise<ReferenceWriteResult<void>> {
    const context = await localContext();
    const snapshotType = context.snapshot?.entityTypes.find(type => type.id === entityTypeId);
    const current: EntityTypeRecordInput = snapshotType
      ? {
          id: snapshotType.id,
          name: snapshotType.name,
          description: snapshotType.description,
          isLocation: snapshotType.isLocation,
          icon: snapshotType.icon,
          defaultTemplateId: normalizeTemplateId(snapshotType.defaultTemplateId),
          version: snapshotType.version,
        }
      : fallback
        ? entityTypeRecordFromApi(fallback)
        : {
            id: entityTypeId,
            name: "",
            description: "",
            isLocation: false,
            icon: "",
          };
    const draft = buildEntityTypeDeleteDraft({
      entityTypeId,
      commandId: generateCommandId(),
      current,
      operations: context.operations,
    });
    if (!draft) {
      if (context.client) {
        const availability = await context.client.checkWriteAvailability(context.collectionId, {
          type: "entityType.delete",
        });
        if (availability.available) {
          return { saved: false, queued: false, reason: "target_missing" };
        }
        if (!supportsOnlineFallback(availability)) {
          return { saved: false, queued: false, reason: availability.reason ?? "not_write_prepared" };
        }
      }
      return submitFallbackDelete(() => api.entityTypes.delete(entityTypeId));
    }
    return submit<void>(context, draft, undefined, () => api.entityTypes.delete(entityTypeId));
  }

  /**
   * Decide whether an unchanged update may skip REST. A write-prepared local
   * copy reports "local" so the dialog closes without sending a command; a
   * blocked copy returns its reason and never falls through to REST.
   */
  async function fallbackBlockReason(context: LocalWriteContext, type: string): Promise<string | null> {
    if (!context.client) {
      return null;
    }
    const availability = await context.client.checkWriteAvailability(context.collectionId, { type });
    if (availability.available) {
      return "local";
    }
    if (!supportsOnlineFallback(availability)) {
      return availability.reason ?? "not_write_prepared";
    }
    return null;
  }

  async function submitFallbackUpdate<T>(
    onlineFallback: () => Promise<{ data?: T; error?: unknown }>
  ): Promise<ReferenceWriteResult<T>> {
    const online = await onlineFallback();
    if (online.error) {
      return { saved: false, queued: false, reason: "online_failed" };
    }
    return { saved: true, queued: false, changed: true, data: online.data };
  }

  async function submitFallbackDelete(
    onlineFallback: () => Promise<{ error?: unknown }>
  ): Promise<ReferenceWriteResult<void>> {
    const online = await onlineFallback();
    return online.error
      ? { saved: false, queued: false, reason: "online_failed" }
      : { saved: true, queued: false, changed: true };
  }

  async function updateEntityTags(
    entityId: string,
    addTagIds: string[],
    removeTagIds: string[],
    fallbackTagIds: string[] = []
  ): Promise<ReferenceWriteResult<void>> {
    const context = await localContext();
    const snapshotEntity = context.snapshot?.entities.find(entity => entity.id === entityId);
    const currentTagIds = snapshotEntity ? snapshotEntity.tagIds : fallbackTagIds;
    const draft = buildEntityTagPatchDraft({
      entityId,
      commandId: generateCommandId(),
      currentTagIds,
      addTagIds,
      removeTagIds,
      operations: context.operations,
    });
    if (!draft) {
      return { saved: true, queued: false, changed: false };
    }
    const tags = draft.intent.tags as { add: string[]; remove: string[] };
    const finalTagIds = [...new Set([...currentTagIds.filter(tagId => !tags.remove.includes(tagId)), ...tags.add])];
    return submit<void>(context, draft, undefined, async () => {
      const response = await api.items.patch(entityId, { id: entityId, tagIds: finalTagIds });
      return { error: response.error };
    });
  }

  return {
    createTag,
    updateTag,
    deleteTag,
    createEntityType,
    updateEntityType,
    deleteEntityType,
    updateEntityTags,
  };
}
