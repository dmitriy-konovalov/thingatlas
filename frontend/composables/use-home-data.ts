import type { EntityListResult, EntitySummary, Group, GroupStatistics, TagOut } from "~~/lib/api/types/data-contracts";
import type { CollectionReadResult } from "~/composables/use-collection-reader";
import { useCollectionReader } from "~/composables/use-collection-reader";
import { useCollections } from "~/composables/use-collections";
import { useLocationStore } from "~/stores/locations";
import { useTagStore } from "~/stores/tags";
import { setCurrency } from "~/composables/use-formatters";

export type HomeSnapshot = {
  collectionId: string;
  currency: string;
  stats: GroupStatistics;
  recentItems: EntitySummary[];
  locations: EntitySummary[];
  tags: TagOut[];
};

export type HomeSnapshotSources = {
  group: () => Promise<CollectionReadResult<Group>>;
  stats: () => Promise<CollectionReadResult<GroupStatistics>>;
  recentItems: () => Promise<CollectionReadResult<EntityListResult>>;
  locations: () => Promise<EntitySummary[] | null>;
  tags: () => Promise<TagOut[] | null>;
};

/**
 * Build one complete home snapshot from parallel collection reads. Any failed
 * source rejects the whole snapshot so the page never renders partial data or
 * loading fallbacks.
 */
export async function fetchHomeSnapshot(sources: HomeSnapshotSources): Promise<HomeSnapshot> {
  const [groupResult, statsResult, itemsResult, locations, tags] = await Promise.all([
    sources.group(),
    sources.stats(),
    sources.recentItems(),
    sources.locations(),
    sources.tags(),
  ]);

  if (groupResult.error) {
    throw new Error(`Failed to load collection metadata (${groupResult.status})`);
  }
  if (statsResult.error) {
    throw new Error(`Failed to load collection statistics (${statsResult.status})`);
  }
  if (itemsResult.error) {
    throw new Error(`Failed to load recent items (${itemsResult.status})`);
  }
  if (locations === null) {
    throw new Error("Failed to load storage locations");
  }
  if (tags === null) {
    throw new Error("Failed to load tags");
  }

  return {
    collectionId: groupResult.data.id,
    currency: groupResult.data.currency,
    stats: statsResult.data,
    recentItems: itemsResult.data.items,
    locations,
    tags,
  };
}

export type HomeLoadOptions = {
  /** Re-read stores that are already loaded so background updates stay fresh. */
  refresh?: boolean;
};

export function useHomeData() {
  const reader = useCollectionReader();
  const tagStore = useTagStore();
  const locationStore = useLocationStore();
  const { ensureCollectionsReady } = useCollections();

  const load = async (options: HomeLoadOptions = {}): Promise<HomeSnapshot> => {
    await ensureCollectionsReady();

    const snapshot = await fetchHomeSnapshot({
      group: () => reader.group.get(),
      stats: () => reader.stats.group(),
      recentItems: () =>
        reader.items.getAll({
          page: 1,
          pageSize: 5,
          orderBy: "createdAt",
          orderDirection: "desc",
        }),
      locations: async () => {
        const result = await locationStore.ensureParentsFetched({ refresh: options.refresh });
        return result.error ? null : result.data;
      },
      tags: async () => {
        const result = await tagStore.ensureAllTagsFetched({ refresh: options.refresh });
        return result.error ? null : result.data;
      },
    });

    setCurrency(snapshot.currency);
    return snapshot;
  };

  return { load };
}
