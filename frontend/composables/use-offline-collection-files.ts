import { computed, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import { useDialog } from "@/components/ui/dialog-provider";
import { DialogID } from "@/components/ui/dialog-provider/utils";
import type {
  OfflineCollectionState,
  OfflineFileSelection,
  OfflineSnapshotV1,
  OfflineSyncClient,
  StoredOfflineFileSummary,
} from "~~/lib/offline";
import { useOfflineMode } from "./use-offline-mode";

/**
 * Download a committed offline file from local IndexedDB without a network
 * request. Returns false when the file is not committed for the copy.
 */
export async function downloadOfflineStoredFile(
  client: OfflineSyncClient,
  collectionId: string,
  fileId: string,
  options: { title?: string } = {}
): Promise<boolean> {
  const stored = await client.getFile(collectionId, fileId).catch(() => null);
  if (!stored) {
    return false;
  }
  const url = URL.createObjectURL(stored.blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.style.display = "none";
  anchor.download = options.title || "attachment";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // Keep the object URL alive long enough for the download to start.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
  return true;
}

/**
 * Resolve one committed offline file to an object URL without a network
 * request. The URL is refreshed when the offline state changes and revoked
 * when the id changes or the calling component is disposed.
 */
export function useOfflineStoredFileUrl(options: {
  offlineLocal: MaybeRefOrGetter<boolean>;
  collectionId: MaybeRefOrGetter<string | null | undefined>;
  fileId: MaybeRefOrGetter<string | null | undefined>;
}) {
  const offline = useOfflineMode();
  const localUrl = ref<string | null>(null);
  let token = 0;

  function revokeLocalUrl() {
    if (localUrl.value) {
      URL.revokeObjectURL(localUrl.value);
      localUrl.value = null;
    }
  }

  async function loadLocalFile() {
    const currentToken = ++token;
    if (!toValue(options.offlineLocal)) {
      revokeLocalUrl();
      return;
    }
    const fileId = toValue(options.fileId);
    const collectionId = toValue(options.collectionId);
    const client = offline.getClient();
    if (!fileId || !collectionId || !client) {
      revokeLocalUrl();
      return;
    }
    const stored = await client.getFile(collectionId, fileId).catch(() => null);
    if (
      currentToken !== token ||
      !toValue(options.offlineLocal) ||
      toValue(options.collectionId) !== collectionId ||
      toValue(options.fileId) !== fileId
    ) {
      return;
    }
    if (!stored) {
      revokeLocalUrl();
      return;
    }
    revokeLocalUrl();
    localUrl.value = URL.createObjectURL(stored.blob);
  }

  watch(
    () => [
      toValue(options.offlineLocal),
      toValue(options.collectionId),
      toValue(options.fileId),
      offline.ready.value,
      offline.state.value,
    ],
    () => {
      void loadLocalFile();
    },
    { immediate: true }
  );

  onScopeDispose(() => {
    token += 1;
    revokeLocalUrl();
  });

  return localUrl;
}

/**
 * Reactive view of one collection's offline copy, file selection and committed
 * files for the collection settings screen and attachment components.
 */
export function useOfflineCollectionFiles(collectionId: MaybeRefOrGetter<string | null | undefined>) {
  const offline = useOfflineMode();
  const { openDialog } = useDialog();
  const client = computed(() => offline.getClient());
  const state = ref<OfflineCollectionState | null>(null);
  const snapshot = ref<OfflineSnapshotV1 | null>(null);
  const selection = ref<OfflineFileSelection | null>(null);
  const committedFiles = ref<StoredOfflineFileSummary[]>([]);
  const availableFileIds = ref<string[]>([]);
  let unsubscribe: (() => void) | null = null;
  let subscribedClient: OfflineSyncClient | null = null;
  let refreshToken = 0;

  async function refresh(): Promise<void> {
    const token = ++refreshToken;
    const id = toValue(collectionId);
    const current = client.value;
    if (!current || !id) {
      state.value = null;
      snapshot.value = null;
      selection.value = null;
      committedFiles.value = [];
      availableFileIds.value = [];
      return;
    }
    try {
      const [nextState, nextSnapshot, nextSelection, nextCommitted, nextAvailable] = await Promise.all([
        current.getState(id),
        current.getVisibleSnapshot(id),
        current.getFileSelection(id),
        current.getCommittedFiles(id),
        current.listAvailableFileIds(id),
      ]);
      if (token !== refreshToken || toValue(collectionId) !== id) {
        return;
      }
      state.value = nextState;
      snapshot.value = nextSnapshot;
      selection.value = nextSelection ?? { originalTypes: [], originalIds: [] };
      committedFiles.value = nextCommitted;
      availableFileIds.value = nextAvailable;
    } catch {
      if (token !== refreshToken) {
        return;
      }
      state.value = null;
      snapshot.value = null;
      selection.value = null;
      committedFiles.value = [];
      availableFileIds.value = [];
    }
  }

  function attachSubscription(): void {
    if (subscribedClient === client.value) {
      return;
    }
    unsubscribe?.();
    unsubscribe = null;
    subscribedClient = client.value;
    if (subscribedClient) {
      unsubscribe = subscribedClient.subscribe(id => {
        if (id === toValue(collectionId)) {
          void refresh();
        }
      });
    }
  }

  watch(
    client,
    () => {
      attachSubscription();
      void refresh();
    },
    { immediate: true }
  );
  watch(
    () => toValue(collectionId),
    () => {
      void refresh();
    }
  );
  watch(
    () => offline.state.value,
    next => {
      if (next && next.collectionId === toValue(collectionId)) {
        void refresh();
      }
    },
    { deep: true }
  );
  onScopeDispose(() => {
    unsubscribe?.();
    unsubscribe = null;
  });

  function openFile(fileId: string, title?: string): void {
    const current = client.value;
    const id = toValue(collectionId);
    if (!current || !id) {
      return;
    }
    openDialog(DialogID.OfflineFile, { params: { collectionId: id, fileId, title } });
  }

  function downloadFile(fileId: string, title?: string): Promise<boolean> {
    const current = client.value;
    const id = toValue(collectionId);
    return current && id ? downloadOfflineStoredFile(current, id, fileId, { title }) : Promise.resolve(false);
  }

  return {
    client,
    state,
    snapshot,
    selection,
    committedFiles,
    availableFileIds,
    refresh,
    openFile,
    downloadFile,
  };
}
