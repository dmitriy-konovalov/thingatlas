import { defineStore } from "pinia";
import { watch } from "vue";
import type { TagOut, TagSummary } from "~~/lib/api/types/data-contracts";
import { useOfflineMode } from "~/composables/use-offline-mode";
import { useViewPreferences } from "~/composables/use-preferences";

let offlineSyncBound = false;
let offlineSyncUnsubscribe: (() => void) | null = null;

export const useTagStore = defineStore("tags", {
  state: () => ({
    allTags: null as TagOut[] | null,
    client: useCollectionReader(),
    refreshAllTagsPromise: null as Promise<void> | null,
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
  },
  actions: {
    bindOfflineSync() {
      if (offlineSyncBound || !import.meta.client) {
        return;
      }
      offlineSyncBound = true;
      const offline = useOfflineMode();
      const preferences = useViewPreferences();
      const attach = () => {
        offlineSyncUnsubscribe?.();
        offlineSyncUnsubscribe = null;
        const client = offline.getClient();
        if (!client) {
          return;
        }
        offlineSyncUnsubscribe = client.subscribe(collectionId => {
          const active = offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
          if (active && collectionId !== active) {
            return;
          }
          void this.refresh();
        });
      };
      watch(() => offline.ready.value, attach);
      watch(
        () => offline.activeCollectionId.value,
        () => {
          attach();
          void this.refresh();
        }
      );
      watch(
        () => offline.state.value?.snapshotVersion,
        () => {
          void this.refresh();
        }
      );
      attach();
    },
    async ensureAllTagsFetched() {
      this.bindOfflineSync();
      if (this.allTags !== null) {
        return;
      }

      if (this.refreshAllTagsPromise === null) {
        this.refreshAllTagsPromise = this.refresh().then(() => {});
      }
      await this.refreshAllTagsPromise;
    },
    async refresh() {
      const result = await this.client.tags.getAll();
      if (result.error) {
        return result;
      }

      this.allTags = result.data;
      return result;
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
