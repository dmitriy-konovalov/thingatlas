import { defineStore } from "pinia";
import type { EntityTypeSummary } from "~~/lib/api/types/data-contracts";
import { defaultEntityTypeIds } from "~/lib/entity-type-name";
import { bindOfflineStoreRefresh } from "~/composables/use-offline-store-sync";

export const useEntityTypeStore = defineStore("entityTypes", {
  state: () => ({
    types: null as EntityTypeSummary[] | null,
    client: useCollectionReader(),
    refreshPromise: null as Promise<void> | null,
  }),
  getters: {
    allTypes(state): EntityTypeSummary[] {
      return state.types ?? [];
    },
    defaultTypeIds(state): Set<string> {
      return defaultEntityTypeIds(state.types ?? []);
    },
    locationTypes(state): EntityTypeSummary[] {
      return (state.types ?? []).filter(t => t.isLocation);
    },
    itemTypes(state): EntityTypeSummary[] {
      return (state.types ?? []).filter(t => !t.isLocation);
    },
  },
  actions: {
    async ensureFetched() {
      bindOfflineStoreRefresh("entityTypes", () => this.refresh());
      if (this.types !== null) return;

      if (this.refreshPromise === null) {
        this.refreshPromise = this.refresh();
      }

      await this.refreshPromise;
    },

    async refresh() {
      if (this.refreshPromise !== null) return this.refreshPromise;

      this.refreshPromise = (async () => {
        const result = await this.client.entityTypes.getAll();
        if (result.error) throw result.error;
        this.types = result.data ?? [];
      })();

      try {
        await this.refreshPromise;
      } finally {
        this.refreshPromise = null;
      }
    },

    findById(id: string) {
      return (this.types ?? []).find(t => t.id === id) ?? null;
    },
  },
});

export default useEntityTypeStore;
