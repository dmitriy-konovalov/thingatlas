import { computed, ref, watch } from "vue";
import type { OfflineCollectionState, OfflineQueueSummary } from "~~/lib/offline";
import { useOfflineMode } from "./use-offline-mode";

/**
 * Stable key for the data a screen may render, ignoring transient sync state
 * such as status badges, in-flight flags, file progress and the last outcome.
 */
export function offlineViewVersionKey(
  activeCollectionId: string | null,
  state: OfflineCollectionState | null,
  queueSummary: OfflineQueueSummary | null
): string {
  const stateKey = state
    ? JSON.stringify([
        state.collectionId,
        state.saved,
        state.principalActive,
        state.visibility,
        state.readAvailable,
        state.dataReady,
        state.filesReady,
        state.accessStatus,
        state.hiddenReason,
        state.snapshotVersion,
        state.writePrepared,
        state.writeCompatibility,
        state.writePausedReason,
        state.queueCounts,
      ])
    : "";
  const queueKey = queueSummary
    ? JSON.stringify([
        queueSummary.pending,
        queueSummary.paused,
        queueSummary.conflict,
        queueSummary.requiresReview,
        queueSummary.totalOutstanding,
        queueSummary.accepted,
        queueSummary.collections,
      ])
    : "";
  return `${activeCollectionId ?? ""}::${stateKey}::${queueKey}`;
}

/**
 * Monotonic counter bumped whenever the active collection's offline data,
 * local view or queue changes. Screens that read local data through
 * useCollectionReader watch it to refresh cards, search results and trees
 * after a local save or server confirmation. Returning to the app with only
 * a sync/status change does not bump it.
 */
export function useOfflineViewVersion() {
  const offline = useOfflineMode();
  const version = ref(0);
  const viewKey = computed(() =>
    offlineViewVersionKey(offline.activeCollectionId.value, offline.state.value, offline.queueSummary.value)
  );
  watch(viewKey, () => {
    version.value += 1;
  });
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
