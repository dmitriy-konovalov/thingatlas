import { computed, ref, shallowRef } from "vue";
import type { UserOut } from "~~/lib/api/types/data-contracts";
import {
  HttpOfflineCommandSource,
  HttpOfflineFileSource,
  HttpOfflineSnapshotSource,
  createOfflineSyncClient,
  isOfflineWriteBlocked,
  type OfflineCollectionState,
  type OfflineDisplayStatus,
  type OfflineQueueSummary,
  type OfflineSyncClient,
} from "~~/lib/offline";
import { clearCachedUser, offlineInstanceId, storeCachedUser } from "~~/lib/offline/session-cache";

const collectionState = shallowRef<OfflineCollectionState | null>(null);
const queueSummary = shallowRef<OfflineQueueSummary | null>(null);
const activeCollectionId = ref<string | null>(null);
const unavailableCollectionId = ref<string | null>(null);
const ready = ref(false);

let client: OfflineSyncClient | null = null;
let clientPrincipalId: string | null = null;
let stopLifecycle: (() => void) | null = null;
let unsubscribe: (() => void) | null = null;
let openingPromise: Promise<void> | null = null;
let openingFor: string | null = null;
let initializationToken = 0;
let stateToken = 0;

function teardownClient(clearIdentity: boolean): void {
  stopLifecycle?.();
  stopLifecycle = null;
  unsubscribe?.();
  unsubscribe = null;
  if (client) {
    try {
      client.close();
    } catch {
      // Closing an already closed store must not block sign-out or user change.
    }
  }
  client = null;
  clientPrincipalId = null;
  ready.value = false;
  collectionState.value = null;
  queueSummary.value = null;
  activeCollectionId.value = null;
  unavailableCollectionId.value = null;
  stateToken += 1;
  if (clearIdentity) {
    clearCachedUser();
  }
}

async function refreshCollectionState(collectionId: string | null = activeCollectionId.value): Promise<void> {
  const token = ++stateToken;
  if (!client || !collectionId) {
    collectionState.value = null;
    return;
  }
  try {
    const next = await client.getState(collectionId);
    if (token === stateToken && activeCollectionId.value === collectionId) {
      collectionState.value = next;
    }
  } catch {
    if (token === stateToken && activeCollectionId.value === collectionId) {
      collectionState.value = null;
    }
  }
}

async function refreshQueueSummary(): Promise<void> {
  if (!client) {
    queueSummary.value = null;
    return;
  }
  try {
    queueSummary.value = await client.getQueueSummary();
  } catch {
    queueSummary.value = null;
  }
}

export function useOfflineMode() {
  const selectPreferredCollection = async (collectionId: string | null): Promise<void> => {
    if (collectionId && collectionId !== activeCollectionId.value) {
      await setActiveCollection(collectionId);
    }
  };

  /**
   * Open the per-principal offline client before rendering authenticated pages.
   * Calling it again for the same principal is a no-op; a different principal
   * purges the previous one's copies in IndexedDB.
   */
  const initializeForUser = async (user: UserOut, preferredCollectionId: string | null = null): Promise<void> => {
    if (!user.id || !user.id.trim()) {
      return;
    }
    const instanceId = offlineInstanceId();
    storeCachedUser(instanceId, user);

    if (client && clientPrincipalId === user.id) {
      if (client.isSessionPaused() && (typeof navigator === "undefined" || navigator.onLine !== false)) {
        // A 401 session barrier waits for real server confirmation under the
        // same principal. A fresh snapshot success clears it; another 401 or
        // an offline failure keeps it paused without reopening the queue.
        let target = preferredCollectionId ?? activeCollectionId.value;
        if (!target) {
          const saved = await client.listSavedCollectionIds().catch(() => []);
          target = saved[0] ?? null;
        }
        if (target) {
          await client.refreshCollection(target).catch(() => null);
        }
      }
      await selectPreferredCollection(preferredCollectionId);
      return;
    }

    if (openingPromise && openingFor === user.id) {
      await openingPromise;
      await selectPreferredCollection(preferredCollectionId);
      return;
    }

    const token = ++initializationToken;
    teardownClient(false);

    const nextClient = createOfflineSyncClient({
      instanceId,
      principalId: user.id,
      source: new HttpOfflineSnapshotSource(),
      fileSource: new HttpOfflineFileSource(),
      commandSource: new HttpOfflineCommandSource(),
    });

    const pending = (async () => {
      try {
        await nextClient.open();
      } catch {
        // IndexedDB may be unavailable; keep ordinary online behavior intact.
        return;
      }
      if (token !== initializationToken) {
        nextClient.close();
        return;
      }

      client = nextClient;
      clientPrincipalId = user.id;
      ready.value = true;
      unsubscribe = client.subscribe(collectionId => {
        if (collectionId === activeCollectionId.value) {
          void refreshCollectionState(collectionId);
        }
        void refreshQueueSummary();
      });

      let targetCollectionId = preferredCollectionId;
      if (!targetCollectionId) {
        const saved = await client.listSavedCollectionIds().catch(() => []);
        targetCollectionId = saved[0] ?? null;
      }

      activeCollectionId.value = targetCollectionId;
      client.setActiveCollection(targetCollectionId);
      stopLifecycle = client.startLifecycle();
      await refreshCollectionState(targetCollectionId);
      await refreshQueueSummary();
    })();

    openingPromise = pending;
    openingFor = user.id;
    try {
      await pending;
    } finally {
      if (openingPromise === pending) {
        openingPromise = null;
        openingFor = null;
      }
    }
  };

  const setActiveCollection = async (collectionId: string | null): Promise<void> => {
    const previous = activeCollectionId.value;
    if (previous === collectionId) {
      await refreshCollectionState(collectionId);
      return;
    }

    activeCollectionId.value = collectionId;
    client?.setActiveCollection(collectionId);
    await refreshCollectionState(collectionId);

    if (collectionId && client) {
      const current = await client.getState(collectionId).catch(() => null);
      if (current?.saved) {
        void client.refreshCollection(collectionId).catch(() => undefined);
      }
    }
  };

  const refresh = async (): Promise<void> => {
    await refreshCollectionState();
  };

  const getCollectionState = async (collectionId: string): Promise<OfflineCollectionState | null> => {
    if (!client) {
      return null;
    }
    return client.getState(collectionId).catch(() => null);
  };

  const getClient = (): OfflineSyncClient | null => client;

  const runWriteAction = async (action: (current: OfflineSyncClient) => Promise<void>): Promise<void> => {
    if (!client) {
      return;
    }
    await action(client);
    await Promise.all([refreshCollectionState(), refreshQueueSummary()]);
  };

  const flushWrites = (collectionId?: string | null): Promise<void> =>
    runWriteAction(current => current.flushWrites(collectionId));

  const retryWrites = (collectionId?: string | null): Promise<void> =>
    runWriteAction(current => current.retryWrites(collectionId));

  const retryOperation = (collectionId: string, commandId?: string): Promise<void> =>
    runWriteAction(current => current.retryOperation(collectionId, commandId));

  const removeCollection = async (collectionId: string): Promise<void> => {
    if (!client) {
      return;
    }
    await client.removeCollection(collectionId);
    await Promise.all([refreshCollectionState(), refreshQueueSummary()]);
  };

  const discardOperation = (collectionId: string, commandId: string): Promise<void> =>
    runWriteAction(async current => {
      await current.discardOperation(collectionId, commandId);
    });

  const acceptServerState = (collectionId: string, commandId: string): Promise<void> =>
    runWriteAction(async current => {
      await current.acceptServerState(collectionId, commandId);
    });

  const resubmitOperation = (collectionId: string, commandId: string, edits: Record<string, unknown>): Promise<void> =>
    runWriteAction(async current => {
      await current.resubmitOperation(collectionId, commandId, edits);
    });

  const transferOperations = (
    collectionId: string,
    commandIds: string[],
    reconciledCommandIds: string[] = []
  ): Promise<void> =>
    runWriteAction(async current => {
      await current.transferOperations(collectionId, commandIds, reconciledCommandIds);
    });

  const waitForIdle = async (): Promise<void> => {
    if (client) {
      await client.waitForIdle();
      await refreshCollectionState();
    }
  };

  /** Explicit sign-out: clears the principal's copies even with no network. */
  const signOut = async (): Promise<void> => {
    if (openingPromise) {
      await openingPromise.catch(() => undefined);
    }
    initializationToken += 1;
    const current = client;
    if (current) {
      await current.logout().catch(() => undefined);
    }
    teardownClient(true);
  };

  const setUnavailableCollection = (collectionId: string | null): void => {
    unavailableCollectionId.value = collectionId;
  };

  const state = computed(() => collectionState.value);
  const saved = computed(() => Boolean(collectionState.value?.principalActive && collectionState.value.saved));
  const status = computed<OfflineDisplayStatus | null>(() =>
    saved.value ? (collectionState.value?.status ?? null) : null
  );
  const isReadOnly = computed(() => isOfflineWriteBlocked(collectionState.value));

  return {
    state,
    queueSummary,
    saved,
    status,
    isReadOnly,
    ready,
    activeCollectionId,
    unavailableCollectionId,
    setUnavailableCollection,
    initializeForUser,
    setActiveCollection,
    refresh,
    refreshQueueSummary,
    getCollectionState,
    getClient,
    flushWrites,
    retryWrites,
    retryOperation,
    removeCollection,
    discardOperation,
    acceptServerState,
    resubmitOperation,
    transferOperations,
    waitForIdle,
    signOut,
  };
}
