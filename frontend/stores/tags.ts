import { defineStore } from "pinia";
import type { TagOut, TagSummary } from "~~/lib/api/types/data-contracts";
import { bindOfflineStoreRefresh } from "~/composables/use-offline-store-sync";
import { useCollections } from "~/composables/use-collections";

type TagReadResult = Awaited<ReturnType<ReturnType<typeof useCollectionReader>["tags"]["getAll"]>>;

export const useTagStore = defineStore("tags", {
  state: () => ({
    allTags: null as TagOut[] | null,
    client: useCollectionReader(),
    refreshAllTagsPromise: null as Promise<TagReadResult> | null,
    generation: 0,
  }),
  getters: {
    /**
     * tags represents the tags that are currently in the store. The store is
     * synched with the server by intercepting the API calls and updating on the
     * response.
     */
    tags(state): TagOut[] {
      return state.allTags ?? [];
    },
    loaded(state): boolean {
      return state.allTags !== null;
    },
  },
  actions: {
    reset() {
      this.generation += 1;
      this.allTags = null;
      this.refreshAllTagsPromise = null;
    },
    async ensureAllTagsFetched(options: { refresh?: boolean } = {}): Promise<TagReadResult> {
      bindOfflineStoreRefresh("tags", () => this.refresh());
      await useCollections().ensureCollectionsReady();
      if (!options.refresh && this.allTags !== null) {
        return { status: 200, error: false, data: this.allTags };
      }

      return this.refresh();
    },
    async refresh() {
      if (this.refreshAllTagsPromise !== null) {
        return this.refreshAllTagsPromise;
      }

      const generation = this.generation;
      const promise = (async () => {
        try {
          const result = await this.client.tags.getAll();
          if (!result.error && this.generation === generation) {
            this.allTags = result.data;
          }
          return result;
        } finally {
          if (this.generation === generation) {
            this.refreshAllTagsPromise = null;
          }
        }
      })();
      this.refreshAllTagsPromise = promise;
      return promise;
    },
    getAncestors(tags: string[]) {
      if (this.allTags === null) {
        return [];
      }

      // recursively find all ancestors of all input tags
      const toCheck = [this.allTags.filter(t => tags.includes(t.id))];
      const ancestors: TagOut[] = [];

      while (toCheck.length > 0) {
        const next = toCheck.pop();
        if (next === undefined) {
          break;
        }
        for (const tag of next) {
          if (ancestors.includes(tag)) {
            continue;
          }
          ancestors.push(tag);
          toCheck.push(this.allTags.filter(t => t.id === tag.parentId));
        }
      }

      // filter out tags from ancestors
      return ancestors.filter(t => !tags.includes(t.id));
    },
    withAncestors(tags: TagOut[] | TagSummary[]) {
      if (!tags) {
        return [];
      }
      const ancestors = this.getAncestors(tags.map(t => t.id)).map(t => ({ ...t, ancestors: true }));

      return [...tags.map(t => ({ ...t, ancestors: false })), ...ancestors].sort((a, b) =>
        a.name.localeCompare(b.name)
      );
    },
  },
});
