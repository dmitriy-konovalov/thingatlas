import { watch } from "vue";
import { useOfflineMode } from "./use-offline-mode";
import { useViewPreferences } from "./use-preferences";

const boundStores = new Set<string>();
const unsubscribers = new Map<string, () => void>();

/**
 * Keep a Pinia collection store in sync with local offline-view changes.
 * Online/read-only reads still flow through useCollectionReader; a queued
 * command's local overlay or accepted result triggers one refresh for the
 * active collection.
 */
export function bindOfflineStoreRefresh(storeKey: string, refresh: () => Promise<unknown> | void): void {
  if (boundStores.has(storeKey) || !import.meta.client) {
    return;
  }
  boundStores.add(storeKey);
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const run = () => {
    void Promise.resolve(refresh()).catch(() => undefined);
  };
  const attach = () => {
    unsubscribers.get(storeKey)?.();
    unsubscribers.delete(storeKey);
    const client = offline.getClient();
    if (!client) {
      return;
    }
    const unsubscribe = client.subscribe(collectionId => {
      const active = offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
      if (active && collectionId !== active) {
        return;
      }
      run();
    });
    unsubscribers.set(storeKey, unsubscribe);
  };
  watch(() => offline.ready.value, attach);
  watch(
    () => offline.activeCollectionId.value,
    () => {
      attach();
      run();
    }
  );
  watch(
    () => offline.state.value?.snapshotVersion,
    () => {
      run();
    }
  );
  attach();
}
