import type { EntityOut, EntitySummary } from "~~/lib/api/types/data-contracts";
import { useCollectionReader } from "~/composables/use-collection-reader";
import { useOfflineMode } from "~/composables/use-offline-mode";
import { useViewPreferences } from "~/composables/use-preferences";
import { isBrowserOffline } from "~/lib/offline/guard";
import {
  buildAssetListPath,
  buildLabelTargetPath,
  collectionIdFromQrValue,
  entityKindFromSnapshot,
  parseQrValue,
  resolveLabelInSnapshot,
  withCollectionQuery,
  type LabelEntityKind,
  type LabelTarget,
  type ParsedAssetLabel,
  type ParsedEntityLabel,
  type ParsedQrLabel,
} from "~/lib/offline/labels";
import { createOfflineCollectionReader, type OfflineCollectionReader } from "~/lib/offline/collection-reader";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "~/lib/offline/types";

export type LabelResolutionSource = "online" | "local";

export interface ResolvedLabelEntity {
  type: "entity";
  entityType: LabelEntityKind;
  entityId: string;
  path: string;
  item?: EntityOut;
  location?: EntityOut;
  children: EntitySummary[];
  collectionId: string;
  source: LabelResolutionSource;
}

export interface ResolvedLabelAssets {
  type: "assets";
  assetId: string;
  matches: EntitySummary[];
  path: string;
  collectionId: string;
  source: LabelResolutionSource;
}

export type LabelResolution =
  | {
      type: "route";
      path: string;
    }
  | ResolvedLabelEntity
  | ResolvedLabelAssets
  | {
      type: "not_found";
      target: "entity" | "asset";
      entityId?: string;
      assetId?: string;
      collectionId: string;
      source: LabelResolutionSource;
    }
  | {
      type: "unavailable";
      collectionId: string | null;
      reason: "explicit_collection_unavailable" | "offline_unavailable";
    }
  | {
      type: "invalid";
    };

interface CollectionContext {
  collectionId: string;
  mode: LabelResolutionSource;
  snapshot: OfflineSnapshotV1 | null;
}

type InternalLabelResolution = LabelResolution | { type: "request_failed"; collectionId: string };

const readersBySnapshot = new WeakMap<OfflineSnapshotV1, OfflineCollectionReader>();

function localReader(snapshot: OfflineSnapshotV1): OfflineCollectionReader {
  let reader = readersBySnapshot.get(snapshot);
  if (!reader) {
    reader = createOfflineCollectionReader(snapshot);
    readersBySnapshot.set(snapshot, reader);
  }
  return reader;
}

function onlineEntityKind(entity: EntityOut, hint: LabelEntityKind | null): LabelEntityKind {
  if (entity.entityType && typeof entity.entityType.isLocation === "boolean") {
    return entity.entityType.isLocation ? "location" : "item";
  }
  if (hint) {
    return hint;
  }
  return entity.children && entity.children.length > 0 ? "location" : "item";
}

export function useLabelResolver() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const reader = useCollectionReader();

  function activeCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function resolveContext(explicitCollectionId: string | null): Promise<CollectionContext | LabelResolution> {
    const activeId = activeCollectionId();
    const requestedId = explicitCollectionId ?? activeId;
    if (!requestedId) {
      return { type: "unavailable", collectionId: null, reason: "offline_unavailable" };
    }

    const client = offline.getClient();
    let state = null;
    if (client) {
      if (offline.state.value?.collectionId === requestedId) {
        state = offline.state.value;
      } else {
        state = await client.getState(requestedId).catch(() => null);
      }
    }
    const saved = Boolean(state && state.collectionId === requestedId && state.principalActive && state.saved);
    const explicitOtherCollection = Boolean(explicitCollectionId && explicitCollectionId !== activeId);
    const unavailableReason = explicitOtherCollection ? "explicit_collection_unavailable" : "offline_unavailable";

    if ((explicitOtherCollection && !saved) || (saved && !state?.readAvailable)) {
      return { type: "unavailable", collectionId: requestedId, reason: unavailableReason };
    }

    const browserOffline = isBrowserOffline();
    if (saved) {
      const useLocal =
        explicitOtherCollection ||
        requestedId !== activeId ||
        state!.status !== "online" ||
        offline.isReadOnly.value ||
        browserOffline;
      if (!useLocal) {
        return { collectionId: requestedId, mode: "online", snapshot: null };
      }
      const snapshot = await client?.getVisibleSnapshot(requestedId).catch(() => null);
      if (!snapshot) {
        return { type: "unavailable", collectionId: requestedId, reason: unavailableReason };
      }
      return { collectionId: requestedId, mode: "local", snapshot };
    }

    if (browserOffline || requestedId !== activeId) {
      return { type: "unavailable", collectionId: requestedId, reason: unavailableReason };
    }
    return { collectionId: requestedId, mode: "online", snapshot: null };
  }

  async function loadLocalEntity(
    context: CollectionContext,
    snapshot: OfflineSnapshotV1,
    entity: OfflineSnapshotEntity,
    parsed: LabelTarget
  ): Promise<LabelResolution> {
    const local = localReader(snapshot);
    const out = local.getEntity(entity.id);
    if (!out) {
      return {
        type: "not_found",
        target: "entity",
        entityId: entity.id,
        collectionId: context.collectionId,
        source: "local",
      };
    }
    const entityType = entityKindFromSnapshot(snapshot, entity);
    const children = local.listEntities({ parentIds: [entity.id] }).items;
    const path = buildLabelTargetPath(entityType, entity.id, parsed.collectionId);
    return {
      type: "entity",
      entityType,
      entityId: entity.id,
      path,
      ...(entityType === "item" ? { item: out } : { location: out }),
      children,
      collectionId: context.collectionId,
      source: "local",
    };
  }

  async function resolveLocal(
    context: CollectionContext,
    snapshot: OfflineSnapshotV1,
    parsed: LabelTarget
  ): Promise<LabelResolution> {
    const resolution = resolveLabelInSnapshot(snapshot, parsed);
    if (resolution.kind === "not_found") {
      return {
        type: "not_found",
        target: resolution.target,
        ...(resolution.target === "entity" ? { entityId: resolution.entityId } : { assetId: resolution.assetId }),
        collectionId: context.collectionId,
        source: "local",
      };
    }
    if (resolution.kind === "entity") {
      return loadLocalEntity(context, snapshot, resolution.entity, parsed);
    }

    if (resolution.matches.length === 1) {
      return loadLocalEntity(context, snapshot, resolution.matches[0]!, parsed);
    }
    return {
      type: "assets",
      assetId: resolution.assetId,
      matches: localReader(snapshot).getAsset(resolution.assetId, 1, -1).items,
      path: buildAssetListPath(resolution.assetId, parsed.collectionId),
      collectionId: context.collectionId,
      source: "local",
    };
  }

  async function loadOnlineEntity(
    context: CollectionContext,
    entityId: string,
    hint: LabelEntityKind | null,
    parsed: LabelTarget
  ): Promise<InternalLabelResolution> {
    const entityResponse = await reader.items.get(entityId);
    if (entityResponse.error) {
      if (entityResponse.status === 404) {
        return {
          type: "not_found",
          target: "entity",
          entityId,
          collectionId: context.collectionId,
          source: "online",
        };
      }
      return { type: "request_failed", collectionId: context.collectionId };
    }
    if (!entityResponse.data) {
      return { type: "request_failed", collectionId: context.collectionId };
    }
    const entity = entityResponse.data;
    const entityType = onlineEntityKind(entity, hint);
    const childrenResponse = await reader.items.getAll({ parentIds: [entityId] });
    const children = childrenResponse.error ? [] : (childrenResponse.data.items ?? []);
    const path = buildLabelTargetPath(entityType, entityId, parsed.collectionId);
    return {
      type: "entity",
      entityType,
      entityId,
      path,
      ...(entityType === "item" ? { item: entity } : { location: entity }),
      children,
      collectionId: context.collectionId,
      source: "online",
    };
  }

  async function resolveOnline(context: CollectionContext, parsed: LabelTarget): Promise<InternalLabelResolution> {
    if (parsed.kind === "entity") {
      return loadOnlineEntity(context, parsed.entityId, parsed.entityKindHint, parsed);
    }

    const assetsResponse = await reader.assets.get(parsed.assetId, 1, 50);
    if (assetsResponse.error) {
      return { type: "request_failed", collectionId: context.collectionId };
    }
    const data = assetsResponse.data;
    if (!data || data.total === 0 || data.items.length === 0) {
      return {
        type: "not_found",
        target: "asset",
        assetId: parsed.assetId,
        collectionId: context.collectionId,
        source: "online",
      };
    }
    if (data.total === 1 && data.items.length === 1) {
      const match = data.items[0]!;
      return loadOnlineEntity(context, match.id, match.entityType?.isLocation ? "location" : "item", parsed);
    }
    return {
      type: "assets",
      assetId: parsed.assetId,
      matches: data.items,
      path: buildAssetListPath(parsed.assetId, parsed.collectionId),
      collectionId: context.collectionId,
      source: "online",
    };
  }

  async function resolveWithLocalFallback(context: CollectionContext, parsed: LabelTarget): Promise<LabelResolution> {
    const client = offline.getClient();
    const snapshot = client ? await client.getVisibleSnapshot(context.collectionId).catch(() => null) : null;
    if (snapshot) {
      return resolveLocal({ collectionId: context.collectionId, mode: "local", snapshot }, snapshot, parsed);
    }
    return { type: "unavailable", collectionId: context.collectionId, reason: "offline_unavailable" };
  }

  async function resolveTarget(parsed: ParsedQrLabel): Promise<LabelResolution> {
    if (parsed.kind === "route") {
      if (parsed.collectionId) {
        const context = await resolveContext(parsed.collectionId);
        if ("type" in context) {
          return context;
        }
      }
      return { type: "route", path: withCollectionQuery(parsed.path, parsed.collectionId) };
    }

    const context = await resolveContext(parsed.collectionId);
    if ("type" in context) {
      return context;
    }
    if (context.mode === "local" && context.snapshot) {
      return resolveLocal(context, context.snapshot, parsed);
    }
    const online = await resolveOnline(context, parsed);
    if (online.type === "request_failed") {
      return resolveWithLocalFallback(context, parsed);
    }
    return online;
  }

  async function legacyLabelOriginsFor(explicitCollectionId: string | null): Promise<string[]> {
    const activeId = activeCollectionId();
    if (explicitCollectionId && explicitCollectionId !== activeId) {
      const explicitContext = await resolveContext(explicitCollectionId);
      if (!("type" in explicitContext) && explicitContext.mode === "local" && explicitContext.snapshot) {
        return [...explicitContext.snapshot.collection.legacyLabelOrigins];
      }
      // The explicit collection is not available on this device; its URL
      // still parses with the active origins so the caller gets the usual
      // unavailable state instead of an invalid-label error.
    }

    const context = await resolveContext(null);
    if ("type" in context) {
      return [];
    }
    if (context.mode === "local" && context.snapshot) {
      return [...context.snapshot.collection.legacyLabelOrigins];
    }
    const response = await reader.group.get();
    if (response.error || !response.data) {
      return [];
    }
    return [...(response.data.legacyLabelOrigins ?? [])];
  }

  const parseQrLabel = async (rawValue: string): Promise<ParsedQrLabel | null> => {
    const explicitCollectionId = collectionIdFromQrValue(rawValue);
    const legacyLabelOrigins = await legacyLabelOriginsFor(explicitCollectionId);
    return parseQrValue(rawValue, { legacyLabelOrigins });
  };

  const resolveQrValue = async (rawValue: string): Promise<LabelResolution> => {
    const parsed = await parseQrLabel(rawValue);
    if (!parsed) {
      return { type: "invalid" };
    }
    return resolveTarget(parsed);
  };

  const resolveAsset = async (assetId: string, collectionId: string | null = null): Promise<LabelResolution> => {
    const parsed: ParsedAssetLabel = {
      kind: "asset",
      rawValue: assetId,
      path: `/assets/${assetId}`,
      assetId,
      collectionId,
    };
    return resolveTarget(parsed);
  };

  const resolveEntity = async (
    entityId: string,
    collectionId: string | null = null,
    hint: LabelEntityKind | null = null
  ): Promise<LabelResolution> => {
    const parsed: ParsedEntityLabel = {
      kind: "entity",
      rawValue: entityId,
      path: hint ? `/${hint}/${entityId}` : "",
      entityId,
      entityKindHint: hint,
      collectionId,
    };
    return resolveTarget(parsed);
  };

  return {
    parseQrValue: parseQrLabel,
    resolveQrValue,
    resolveAsset,
    resolveEntity,
  };
}
