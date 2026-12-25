import { defineStore } from "pinia";
import { watch } from "vue";
import type { EntityTypeSummary } from "~~/lib/api/types/data-contracts";
import { defaultEntityTypeIds } from "~/lib/entity-type-name";
import { useOfflineMode } from "~/composables/use-offline-mode";
import { useViewPreferences } from "~/composables/use-preferences";

let offlineSyncBound = false;
let offlineSyncUnsubscribe: (() => void) | null = null;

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
          void this.refresh().catch(() => undefined);
        });
      };
      watch(() => offline.ready.value, attach);
      watch(
        () => offline.activeCollectionId.value,
        () => {
          attach();
          void this.refresh().catch(() => undefined);
        }
      );
      watch(
        () => offline.state.value?.snapshotVersion,
        () => {
          void this.refresh().catch(() => undefined);
        }
      );
      attach();
    },
    async ensureFetched() {
      this.bindOfflineSync();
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
