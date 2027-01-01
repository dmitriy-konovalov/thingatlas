import type { ItemsQuery, LocationsQuery, TreeQuery } from "~~/lib/api/classes/items";
import type { EntityHistoryQuery, PaginationResult } from "~~/lib/api/types/non-generated";
import type {
  EntityHistoryPage,
  EntityListResult,
  EntityOut,
  EntityPath,
  EntitySummary,
  EntityTemplateOut,
  EntityTemplateSummary,
  EntityTypeSummary,
  Group,
  GroupStatistics,
  MaintenanceFilterStatus,
  TagOut,
  TreeItem,
} from "~~/lib/api/types/data-contracts";
import {
  OfflineQueryError,
  createOfflineCollectionReader,
  isBrowserOffline,
  type OfflineCollectionReader,
  type OfflineItemQuery,
  type OfflineLocalView,
  type OfflineMaintenanceEntryWithDetails,
  type OfflineSnapshotHistoryWindow,
  type OfflineSnapshotV1,
} from "~~/lib/offline";
import { useOfflineMode } from "~/composables/use-offline-mode";
import { useUserApi } from "~/composables/use-api";
import { useViewPreferences } from "~/composables/use-preferences";

export interface CollectionReadResult<T> {
  status: number;
  error: boolean;
  data: T;
  response?: Response;
}

export type CollectionReadMode = "online" | "local" | "unavailable";

export interface CollectionHistoryInfo {
  offline: boolean;
  available: boolean;
  window: OfflineSnapshotHistoryWindow | null;
}

interface CachedLocalReader {
  reader: OfflineCollectionReader | null;
  pending: Promise<OfflineCollectionReader | null> | null;
  key: string | null;
}

function localViewCacheKey(view: OfflineLocalView, snapshotVersion: string, historyAvailable: boolean): string {
  const operations = view.operations
    .map(operation => `${operation.sequence}:${operation.commandId}:${operation.status}`)
    .join(",");
  const overlays = view.overlays.map(overlay => `${overlay.sequence}:${overlay.commandId}`).join(",");
  return `${snapshotVersion}|${historyAvailable}|${operations}|${overlays}`;
}

const readerCacheByClient = new WeakMap<object, Map<string, CachedLocalReader>>();

function cacheForClient(client: object): Map<string, CachedLocalReader> {
  let cache = readerCacheByClient.get(client);
  if (!cache) {
    cache = new Map();
    readerCacheByClient.set(client, cache);
  }
  return cache;
}

function ok<T>(data: T): CollectionReadResult<T> {
  return { status: 200, error: false, data };
}

function fail<T>(status: number, data: unknown): CollectionReadResult<T> {
  return { status, error: true, data: data as T };
}

/**
 * One reading interface for collection data. Confirmed online access keeps
 * using the ordinary REST API; a saved collection that is syncing/offline (or
 * otherwise read-only) reads from its visible local snapshot through the
 * database-equivalent offline query module.
 */
export function useCollectionReader() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const apiByCollection = new Map<string, ReturnType<typeof useUserApi>>();

  function api(): ReturnType<typeof useUserApi> {
    const key = preferences.value.collectionId ?? "";
    let client = apiByCollection.get(key);
    if (!client) {
      client = useUserApi();
      apiByCollection.set(key, client);
    }
    return client;
  }

  function activeCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function resolveSource(): Promise<
    { kind: "online" } | { kind: "local"; reader: OfflineCollectionReader } | { kind: "unavailable" }
  > {
    if (offline.unavailableCollectionId.value) {
      return { kind: "unavailable" };
    }
    const collectionId = activeCollectionId();
    const client = offline.getClient();
    let state = offline.state.value;
    if (client && collectionId && (!state || state.collectionId !== collectionId)) {
      state = await client.getState(collectionId).catch(() => null);
    }
    const saved = Boolean(state && state.collectionId === collectionId && state.principalActive && state.saved);
    if (!saved) {
      return isBrowserOffline() ? { kind: "unavailable" } : { kind: "online" };
    }

    const localOnly =
      Boolean(state!.writePrepared) || offline.isReadOnly.value || !state!.readAvailable || state!.status !== "online";
    if (!localOnly) {
      return { kind: "online" };
    }
    if (!state!.readAvailable) {
      return { kind: "unavailable" };
    }
    if (!client || !collectionId) {
      return { kind: "unavailable" };
    }

    const cache = cacheForClient(client);
    const readLocalView = async (): Promise<{
      snapshot: OfflineSnapshotV1;
      key: string;
      historyAvailable: boolean;
    } | null> => {
      if (typeof client.getLocalView === "function") {
        const view = await client.getLocalView(collectionId);
        if (view) {
          if (!view.visible || !view.snapshot) {
            return null;
          }
          const historyAvailable = view.historyAvailable ?? Array.isArray(view.snapshot.history);
          return {
            snapshot: view.snapshot as unknown as OfflineSnapshotV1,
            key: localViewCacheKey(view, view.snapshotVersion ?? state!.snapshotVersion ?? "", historyAvailable),
            historyAvailable,
          };
        }
      }
      const snapshot = await client.getVisibleSnapshot(collectionId);
      if (!snapshot) {
        return null;
      }
      return {
        snapshot,
        key: snapshot.snapshotVersion,
        historyAvailable: Array.isArray(snapshot.history),
      };
    };

    const local = await readLocalView().catch(() => null);
    if (!local) {
      return { kind: "unavailable" };
    }
    const cached = cache.get(collectionId);
    if (cached?.reader && cached.key === local.key) {
      return { kind: "local", reader: cached.reader };
    }
    const reader = createOfflineCollectionReader(local.snapshot, local.historyAvailable);
    cache.set(collectionId, { reader, pending: null, key: local.key });
    return { kind: "local", reader };
  }

  function getMode(): CollectionReadMode {
    const state = offline.state.value;
    if (!state || !state.principalActive || !state.saved) {
      return "online";
    }
    if (!state.readAvailable) {
      return "unavailable";
    }
    if (state.writePrepared) {
      return "local";
    }
    if (offline.isReadOnly.value || state.status !== "online") {
      return "local";
    }
    return "online";
  }

  async function localRead<T>(
    fallback: () => Promise<CollectionReadResult<T>>,
    read: (reader: OfflineCollectionReader) => T
  ): Promise<CollectionReadResult<T>> {
    const source = await resolveSource();
    if (source.kind === "online") {
      return fallback();
    }
    if (source.kind === "unavailable") {
      return fail<T>(503, { error: "Offline collection copy is unavailable", code: "offline_unavailable" });
    }
    try {
      return ok(read(source.reader));
    } catch (error) {
      if (error instanceof OfflineQueryError) {
        return fail<T>(error.status, {
          error: error.message,
          code: error.status === 404 ? "not_found" : "invalid_request",
        });
      }
      return fail<T>(500, { error: "Offline query failed", code: "offline_query_failed" });
    }
  }

  return {
    getMode,

    group: {
      get: (): Promise<CollectionReadResult<Group>> =>
        localRead(
          () => api().group.get() as Promise<CollectionReadResult<Group>>,
          reader => reader.getGroup()
        ),
    },

    items: {
      getAll: (query: ItemsQuery & OfflineItemQuery = {}): Promise<CollectionReadResult<EntityListResult>> =>
        localRead(
          () => api().items.getAll(query) as Promise<CollectionReadResult<EntityListResult>>,
          reader => reader.listEntities(query)
        ),
      get: (id: string): Promise<CollectionReadResult<EntityOut>> =>
        localRead(
          () => api().items.get(id) as Promise<CollectionReadResult<EntityOut>>,
          reader => {
            const entity = reader.getEntity(id);
            if (!entity) {
              throw new OfflineQueryError("not found");
            }
            return entity;
          }
        ),
      getLocations: (
        query: LocationsQuery = { filterChildren: false }
      ): Promise<CollectionReadResult<EntitySummary[]>> =>
        localRead(
          () => api().items.getLocations(query) as Promise<CollectionReadResult<EntitySummary[]>>,
          reader => reader.getLocations(query)
        ),
      getTree: (query: TreeQuery = { withItems: false }): Promise<CollectionReadResult<TreeItem[]>> =>
        localRead(
          () => api().items.getTree(query) as Promise<CollectionReadResult<TreeItem[]>>,
          reader => reader.getTree(query)
        ),
      fullpath: (id: string): Promise<CollectionReadResult<EntityPath[]>> =>
        localRead(
          () => api().items.fullpath(id) as Promise<CollectionReadResult<EntityPath[]>>,
          reader => reader.fullpath(id)
        ),
      fields: {
        getAll: (): Promise<CollectionReadResult<string[]>> =>
          localRead(
            () => api().items.fields.getAll() as Promise<CollectionReadResult<string[]>>,
            reader => reader.getCustomFieldNames()
          ),
        getAllValues: (field: string): Promise<CollectionReadResult<string[]>> =>
          localRead(
            () => api().items.fields.getAllValues(field) as Promise<CollectionReadResult<string[]>>,
            reader => reader.getCustomFieldValues(field)
          ),
      },
    },

    tags: {
      getAll: (): Promise<CollectionReadResult<TagOut[]>> =>
        localRead(
          () => api().tags.getAll() as Promise<CollectionReadResult<TagOut[]>>,
          reader => reader.getTags()
        ),
      get: (id: string): Promise<CollectionReadResult<TagOut>> =>
        localRead(
          () => api().tags.get(id) as Promise<CollectionReadResult<TagOut>>,
          reader => {
            const tag = reader.getTag(id);
            if (!tag) {
              throw new OfflineQueryError("not found");
            }
            return tag;
          }
        ),
    },

    entityTypes: {
      getAll: (): Promise<CollectionReadResult<EntityTypeSummary[]>> =>
        localRead(
          () => api().entityTypes.getAll() as Promise<CollectionReadResult<EntityTypeSummary[]>>,
          reader => reader.getEntityTypes()
        ),
    },

    history: {
      get: (entityId: string, query: EntityHistoryQuery = {}): Promise<CollectionReadResult<EntityHistoryPage>> =>
        localRead(
          () => api().items.history.get(entityId, query) as Promise<CollectionReadResult<EntityHistoryPage>>,
          reader => reader.getEntityHistory(entityId, query)
        ),
      info: async (): Promise<CollectionHistoryInfo> => {
        const source = await resolveSource();
        if (source.kind === "local") {
          return {
            offline: true,
            available: source.reader.hasHistory(),
            window: source.reader.getHistoryWindow(),
          };
        }
        return { offline: false, available: true, window: null };
      },
    },

    maintenance: {
      getAll: (status?: MaintenanceFilterStatus): Promise<CollectionReadResult<OfflineMaintenanceEntryWithDetails[]>> =>
        localRead(
          () =>
            api().maintenance.getAll({ status }) as Promise<CollectionReadResult<OfflineMaintenanceEntryWithDetails[]>>,
          reader => reader.getAllMaintenance(status)
        ),
      getLog: (
        itemId: string,
        status?: MaintenanceFilterStatus
      ): Promise<CollectionReadResult<OfflineMaintenanceEntryWithDetails[]>> =>
        localRead(
          () =>
            api().items.maintenance.getLog(itemId, { status }) as Promise<
              CollectionReadResult<OfflineMaintenanceEntryWithDetails[]>
            >,
          reader => reader.getItemMaintenance(itemId, status)
        ),
    },
    templates: {
      getAll: (): Promise<CollectionReadResult<EntityTemplateSummary[]>> =>
        localRead(
          () => api().templates.getAll() as Promise<CollectionReadResult<EntityTemplateSummary[]>>,
          reader => reader.getTemplates()
        ),
      get: (id: string): Promise<CollectionReadResult<EntityTemplateOut>> =>
        localRead(
          () => api().templates.get(id) as Promise<CollectionReadResult<EntityTemplateOut>>,
          reader => {
            const template = reader.getTemplate(id);
            if (!template) {
              throw new OfflineQueryError("not found");
            }
            return template;
          }
        ),
    },

    assets: {
      get: (id: string, page = 1, pageSize = 50): Promise<CollectionReadResult<PaginationResult<EntitySummary>>> =>
        localRead(
          () => api().assets.get(id, page, pageSize) as Promise<CollectionReadResult<PaginationResult<EntitySummary>>>,
          reader => reader.getAsset(id, page, pageSize)
        ),
    },

    stats: {
      group: (): Promise<CollectionReadResult<GroupStatistics>> =>
        localRead(
          () => api().stats.group() as Promise<CollectionReadResult<GroupStatistics>>,
          reader => reader.getStats()
        ),
    },
  };
}

export type CollectionReader = ReturnType<typeof useCollectionReader>;
