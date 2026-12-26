import type { CollectionReader } from "~/composables/use-collection-reader";
import { bindOfflineStoreRefresh } from "~/composables/use-offline-store-sync";
import { defineStore } from "pinia";
import type { EntitySummary, TreeItem } from "~~/lib/api/types/data-contracts";

export const useLocationStore = defineStore("locations", {
  state: () => ({
    parents: null as EntitySummary[] | null,
    Locations: null as EntitySummary[] | null,
    client: useCollectionReader(),
    tree: null as TreeItem[] | null,
    refreshLocationsPromise: null as Promise<void> | null,
  }),
  getters: {
    /**
     * locations represents the locations that are currently in the store. The store is
     * synched with the server by intercepting the API calls and updating on the
     * response
     */
    parentLocations(state): EntitySummary[] {
      if (state.parents === null) {
        this.client.items.getLocations({ filterChildren: true }).then(result => {
          if (result.error) {
            console.error(result.error);
            return;
          }

          this.parents = result.data;
        });
      }
      return state.parents ?? [];
    },
    allLocations(state): EntitySummary[] {
      return state.Locations ?? [];
    },
  },
  actions: {
    async ensureLocationsFetched() {
      bindOfflineStoreRefresh("locations", () => this.refreshAll());
      if (this.Locations !== null) {
        return;
      }

      if (this.refreshLocationsPromise === null) {
        this.refreshLocationsPromise = this.refreshChildren().then(() => {});
      }
      await this.refreshLocationsPromise;
    },
    async refreshAll() {
      await Promise.allSettled([this.refreshChildren(), this.refreshParents(), this.refreshTree()]);
    },
    async refreshParents(): ReturnType<CollectionReader["items"]["getLocations"]> {
      const result = await this.client.items.getLocations({ filterChildren: true });
      if (result.error) {
        return result;
      }

      this.parents = result.data;
      return result;
    },
    async refreshChildren(): ReturnType<CollectionReader["items"]["getLocations"]> {
      const result = await this.client.items.getLocations({ filterChildren: false });
      if (result.error) {
        return result;
      }

      this.Locations = result.data;
      return result;
    },
    async refreshTree(): ReturnType<CollectionReader["items"]["getTree"]> {
      const result = await this.client.items.getTree();
      if (result.error) {
        return result;
      }

      this.tree = result.data;
      return result;
    },
  },
});
