import { ref, watch } from "vue";
import { useOfflineMode } from "./use-offline-mode";

/**
 * Monotonic counter bumped whenever the active collection's offline state,
 * local view or queue changes. Screens that read local data through
 * useCollectionReader watch it to refresh cards, search results and trees
 * after a local save or server confirmation.
 */
export function useOfflineViewVersion() {
  const offline = useOfflineMode();
  const version = ref(0);
  watch(
    () => [offline.state.value, offline.queueSummary.value, offline.activeCollectionId.value],
    () => {
      version.value += 1;
    }
  );
  return version;
}

/** Refresh local reader-backed data when the collection view or queue changes. */
export function useOfflineRefresh(refresh: () => unknown, enabled: () => boolean = () => true) {
  const version = useOfflineViewVersion();
  watch(version, () => {
    if (enabled()) {
      void refresh();
    }
  });
}
