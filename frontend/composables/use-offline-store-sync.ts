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
  const refreshWritePrepared = async (collectionId: string): Promise<void> => {
    const client = offline.getClient();
    if (!client) {
      return;
    }
    const state = await client.getState(collectionId).catch(() => null);
    // Only write-prepared copies have editable local overlays. Read-only or
    // online copies keep ordinary REST reads and must not issue extra requests
    // from background sync notifications.
    if (!state?.writePrepared) {
      return;
    }
    const active = offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
    if (active && active !== collectionId) {
      return;
    }
    await offline.refresh().catch(() => undefined);
    run();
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
      void refreshWritePrepared(collectionId);
    });
    unsubscribers.set(storeKey, unsubscribe);
  };
  watch(() => offline.ready.value, attach);
  watch(
    () => offline.activeCollectionId.value,
    collectionId => {
      attach();
      if (collectionId) {
        void refreshWritePrepared(collectionId);
      }
    }
  );
  watch(
    () => offline.state.value?.snapshotVersion,
    () => {
      if (offline.state.value?.writePrepared && offline.activeCollectionId.value) {
        void refreshWritePrepared(offline.activeCollectionId.value);
      }
    }
  );
  attach();
}
