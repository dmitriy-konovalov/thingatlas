import type { CollectionReader } from "~/composables/use-collection-reader";
import { bindOfflineStoreRefresh } from "~/composables/use-offline-store-sync";
import { useCollections } from "~/composables/use-collections";
import { defineStore } from "pinia";
import type { EntitySummary, TreeItem } from "~~/lib/api/types/data-contracts";

type LocationsReadResult = Awaited<ReturnType<CollectionReader["items"]["getLocations"]>>;
type TreeReadResult = Awaited<ReturnType<CollectionReader["items"]["getTree"]>>;

export const useLocationStore = defineStore("locations", {
  state: () => ({
    parents: null as EntitySummary[] | null,
    Locations: null as EntitySummary[] | null,
    client: useCollectionReader(),
    tree: null as TreeItem[] | null,
    refreshLocationsPromise: null as Promise<LocationsReadResult> | null,
    refreshParentsPromise: null as Promise<LocationsReadResult> | null,
    generation: 0,
  }),
  getters: {
    /**
     * locations represents the locations that are currently in the store. The store is
     * synched with the server by intercepting the API calls and updating on the
     * response
     */
    parentLocations(state): EntitySummary[] {
      return state.parents ?? [];
    },
    loaded(state): boolean {
      return state.parents !== null;
    },
    parentsLoaded(state): boolean {
      return state.parents !== null;
    },
    allLocations(state): EntitySummary[] {
      return state.Locations ?? [];
    },
    locationsLoaded(state): boolean {
      return state.Locations !== null;
    },
  },
  actions: {
    reset() {
      this.generation += 1;
      this.parents = null;
      this.Locations = null;
      this.tree = null;
      this.refreshLocationsPromise = null;
      this.refreshParentsPromise = null;
    },
    async ensureLocationsFetched(options: { refresh?: boolean } = {}): Promise<LocationsReadResult> {
      bindOfflineStoreRefresh("locations", () => this.refreshAll());
      await useCollections().ensureCollectionsReady();
      if (!options.refresh && this.Locations !== null) {
        return { status: 200, error: false, data: this.Locations };
      }

      return this.refreshChildren();
    },
    async ensureParentsFetched(options: { refresh?: boolean } = {}): Promise<LocationsReadResult> {
      bindOfflineStoreRefresh("locations", () => this.refreshAll());
      await useCollections().ensureCollectionsReady();
      if (!options.refresh && this.parents !== null) {
        return { status: 200, error: false, data: this.parents };
      }

      return this.refreshParents();
    },
    async refreshAll() {
      await Promise.allSettled([this.refreshChildren(), this.refreshParents(), this.refreshTree()]);
    },
    async refreshParents(): Promise<LocationsReadResult> {
      if (this.refreshParentsPromise !== null) {
        return this.refreshParentsPromise;
      }

      const generation = this.generation;
      const promise = (async () => {
        try {
          const result = await this.client.items.getLocations({ filterChildren: true });
          if (!result.error && this.generation === generation) {
            this.parents = result.data;
          }
          return result;
        } finally {
          if (this.generation === generation) {
            this.refreshParentsPromise = null;
          }
        }
      })();
      this.refreshParentsPromise = promise;
      return promise;
    },
    async refreshChildren(): Promise<LocationsReadResult> {
      if (this.refreshLocationsPromise !== null) {
        return this.refreshLocationsPromise;
      }

      const generation = this.generation;
      const promise = (async () => {
        try {
          const result = await this.client.items.getLocations({ filterChildren: false });
          if (!result.error && this.generation === generation) {
            this.Locations = result.data;
          }
          return result;
        } finally {
          if (this.generation === generation) {
            this.refreshLocationsPromise = null;
          }
        }
      })();
      this.refreshLocationsPromise = promise;
      return promise;
    },
    async refreshTree(): Promise<TreeReadResult> {
      const generation = this.generation;
      const result = await this.client.items.getTree();
      if (result.error) {
        return result;
      }

      if (this.generation === generation) {
        this.tree = result.data;
      }
      return result;
    },
  },
});
