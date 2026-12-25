import { computed, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import { submitCollectionWrite, type OfflineWriteGatewayResult } from "~~/lib/offline/write-interface";
import type { OfflineOperationDraft, OfflineSyncClient, StoredOfflineOperation } from "~~/lib/offline";
import { useOfflineMode } from "./use-offline-mode";
import { useViewPreferences } from "./use-preferences";

export type EntityWritePhase =
  | "idle"
  | "saving"
  | "local"
  | "paused"
  | "accepted"
  | "conflict"
  | "requires_review"
  | "error"
  | "online"
  | "no_changes";

export interface EntityWriteStatus {
  phase: EntityWritePhase;
  labelKey: string;
  reason: string | null;
  commandIds: string[];
  operation: StoredOfflineOperation | null;
}

export type EntityWriteSaveResult<T> =
  | OfflineWriteGatewayResult<T>
  | {
      kind: "failed";
      saved: false;
      reason: string;
      availability: null;
    };

function statusLabelKey(phase: EntityWritePhase): string {
  switch (phase) {
    case "saving":
      return "offline.entity_form.status_saving";
    case "local":
      return "offline.entity_form.status_local";
    case "paused":
      return "offline.entity_form.status_paused";
    case "accepted":
      return "offline.entity_form.status_accepted";
    case "conflict":
      return "offline.entity_form.status_conflict";
    case "requires_review":
      return "offline.entity_form.status_requires_review";
    case "error":
      return "offline.entity_form.status_error";
    case "online":
      return "offline.entity_form.status_online";
    case "no_changes":
      return "offline.entity_form.status_no_changes";
    case "idle":
    default:
      return "";
  }
}

function statusFromOperation(operation: StoredOfflineOperation): EntityWriteStatus {
  let phase: EntityWritePhase = "error";
  switch (operation.status) {
    case "pending":
      phase = "local";
      break;
    case "paused":
      phase = "paused";
      break;
    case "accepted":
      phase = "accepted";
      break;
    case "conflict":
      phase = "conflict";
      break;
    case "requires_review":
      phase = "requires_review";
      break;
  }
  const reason =
    operation.status === "accepted"
      ? null
      : (operation.lastError?.code ?? operation.result?.code ?? operation.result?.reason ?? null);
  return {
    phase,
    labelKey: statusLabelKey(phase),
    reason,
    commandIds: [operation.commandId],
    operation,
  };
}

function entityIdOfOperation(operation: StoredOfflineOperation): string | null {
  const effect = operation.localEffect;
  if (typeof effect.entityId === "string" && effect.entityId.length > 0) {
    return effect.entityId;
  }
  if (effect.entity && typeof effect.entity.id === "string" && effect.entity.id.length > 0) {
    return effect.entity.id;
  }
  if (typeof effect.newEntityId === "string" && effect.newEntityId.length > 0) {
    return effect.newEntityId;
  }
  return null;
}

export function makeErrorWriteStatus(reason: string): EntityWriteStatus {
  return {
    phase: "error",
    labelKey: statusLabelKey("error"),
    reason,
    commandIds: [],
    operation: null,
  };
}

/**
 * Shared form write controller (#246). It is the single UI entry point to
 * submitCollectionWrite for entity forms, tracks the resulting queue state and
 * exposes labels for local save, pause, server acceptance, conflict and error.
 * Attachments (#254) and extra actions (#253) can reuse the same controller.
 */
export function useEntityWrite() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();

  const collectionId = computed<string | null>(
    () => offline.activeCollectionId.value ?? preferences.value.collectionId ?? null
  );
  const localWriteMode = computed(() => {
    const state = offline.state.value;
    return Boolean(
      state &&
      state.collectionId === collectionId.value &&
      state.principalActive &&
      state.saved &&
      state.readAvailable &&
      state.writePrepared &&
      !offline.isReadOnly.value
    );
  });

  const status = ref<EntityWriteStatus | null>(null);
  let trackedCollectionId: string | null = null;
  let trackedCommandIds: string[] = [];
  let connectedClient: OfflineSyncClient | null = null;
  let unsubscribe: (() => void) | null = null;

  function disconnectClient(): void {
    unsubscribe?.();
    unsubscribe = null;
    connectedClient = null;
  }

  function connectClient(current: OfflineSyncClient | null): void {
    if (current === connectedClient) {
      return;
    }
    disconnectClient();
    connectedClient = current;
    if (current) {
      unsubscribe = current.subscribe(id => {
        if (id === trackedCollectionId) {
          void refreshTrackedStatus();
        }
      });
    }
  }

  async function refreshTrackedStatus(): Promise<void> {
    if (!trackedCollectionId || trackedCommandIds.length === 0) {
      return;
    }
    const current = offline.getClient();
    if (!current) {
      return;
    }
    const view = await current.getLocalView(trackedCollectionId).catch(() => null);
    if (!view) {
      return;
    }
    const byId = new Map(view.operations.map(operation => [operation.commandId, operation]));
    const operations = trackedCommandIds
      .map(commandId => byId.get(commandId))
      .filter((operation): operation is StoredOfflineOperation => Boolean(operation));
    if (operations.length === 0) {
      return;
    }
    if (operations.some(operation => operation.status === "requires_review")) {
      const operation = operations.find(entry => entry.status === "requires_review")!;
      status.value = statusFromOperation(operation);
      return;
    }
    if (operations.some(operation => operation.status === "conflict")) {
      const operation = operations.find(entry => entry.status === "conflict")!;
      status.value = statusFromOperation(operation);
      return;
    }
    if (operations.some(operation => operation.status === "pending")) {
      const operation = operations.find(entry => entry.status === "pending")!;
      status.value = statusFromOperation(operation);
      return;
    }
    if (operations.some(operation => operation.status === "paused")) {
      const operation = operations.find(entry => entry.status === "paused")!;
      status.value = statusFromOperation(operation);
      return;
    }
    const accepted = operations[operations.length - 1]!;
    status.value = statusFromOperation(accepted);
  }

  function trackOperations(collectionIdToTrack: string, commandIds: readonly string[]): void {
    trackedCollectionId = collectionIdToTrack;
    trackedCommandIds = [...commandIds];
    connectClient(offline.getClient());
    if (commandIds.length > 0) {
      status.value = {
        phase: "local",
        labelKey: statusLabelKey("local"),
        reason: null,
        commandIds: trackedCommandIds,
        operation: null,
      };
      void refreshTrackedStatus();
    }
  }

  async function saveDraft<T = unknown>(
    draft: OfflineOperationDraft,
    options: {
      collectionId?: string | null;
      onlineFallback?: () => Promise<T>;
    } = {}
  ): Promise<EntityWriteSaveResult<T>> {
    const targetCollectionId = options.collectionId ?? collectionId.value;
    if (!targetCollectionId) {
      status.value = makeErrorWriteStatus("not_saved");
      return {
        kind: "failed",
        saved: false,
        reason: "not_saved",
        availability: null,
      };
    }
    if (offline.isReadOnly.value) {
      const state = offline.state.value;
      const reason = state?.visibility === "hidden" ? "hidden" : state?.writePrepared ? "write_paused" : "read_only";
      status.value = makeErrorWriteStatus(reason);
      return { kind: "failed", saved: false, reason, availability: null };
    }

    status.value = {
      phase: "saving",
      labelKey: statusLabelKey("saving"),
      reason: null,
      commandIds: [],
      operation: null,
    };

    let result: EntityWriteSaveResult<T>;
    try {
      result = await submitCollectionWrite(offline.getClient(), {
        collectionId: targetCollectionId,
        draft,
        onlineFallback: options.onlineFallback,
      });
    } catch (error) {
      const reason = error instanceof Error ? error.message : "online_fallback_failed";
      status.value = makeErrorWriteStatus("online_failed");
      return { kind: "failed", saved: false, reason, availability: null };
    }

    if (result.kind === "queued") {
      trackOperations(targetCollectionId, [result.operation.commandId]);
      return result;
    }
    if (result.kind === "online") {
      status.value = {
        phase: "online",
        labelKey: statusLabelKey("online"),
        reason: null,
        commandIds: [],
        operation: null,
      };
      return result;
    }
    status.value = makeErrorWriteStatus(String(result.reason ?? "unknown"));
    return result;
  }

  function markNoChanges(): void {
    status.value = {
      phase: "no_changes",
      labelKey: statusLabelKey("no_changes"),
      reason: null,
      commandIds: [],
      operation: null,
    };
  }

  function clearStatus(): void {
    trackedCollectionId = null;
    trackedCommandIds = [];
    status.value = null;
  }

  watch(
    () => [offline.ready.value, offline.getClient(), offline.activeCollectionId.value],
    () => {
      connectClient(offline.getClient());
      void refreshTrackedStatus();
    },
    { immediate: true }
  );
  watch(
    () => offline.state.value,
    () => {
      void refreshTrackedStatus();
    }
  );

  onScopeDispose(() => {
    disconnectClient();
  });

  return {
    offline,
    collectionId,
    localWriteMode,
    status,
    saveDraft,
    trackOperations,
    refreshTrackedStatus,
    markNoChanges,
    clearStatus,
  };
}

/**
 * Reactive status for one record, used by detail screens after a form save
 * navigates away. It reads the same local view and local queue operation as
 * the form status so the user sees the server confirmation or a conflict.
 */
export function useEntityWriteStatus(
  entityId: MaybeRefOrGetter<string | null | undefined>,
  collectionId?: MaybeRefOrGetter<string | null | undefined>
) {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const resolvedCollectionId = computed<string | null>(
    () => toValue(collectionId) ?? offline.activeCollectionId.value ?? preferences.value.collectionId ?? null
  );
  const operations = ref<StoredOfflineOperation[]>([]);
  let connectedClient: OfflineSyncClient | null = null;
  let unsubscribe: (() => void) | null = null;
  let refreshToken = 0;

  async function refresh(): Promise<void> {
    const token = ++refreshToken;
    const id = toValue(entityId);
    const targetCollectionId = resolvedCollectionId.value;
    const current = offline.getClient();
    if (!id || !targetCollectionId || !current) {
      operations.value = [];
      return;
    }
    const view = await current.getLocalView(targetCollectionId).catch(() => null);
    if (token !== refreshToken) {
      return;
    }
    operations.value = view?.operations.filter(operation => entityIdOfOperation(operation) === id) ?? [];
  }

  function connect(current: OfflineSyncClient | null): void {
    if (current === connectedClient) {
      return;
    }
    unsubscribe?.();
    unsubscribe = null;
    connectedClient = current;
    if (current) {
      unsubscribe = current.subscribe(id => {
        if (id === resolvedCollectionId.value) {
          void refresh();
        }
      });
    }
  }

  const status = computed<EntityWriteStatus | null>(() => {
    if (operations.value.length === 0) {
      return null;
    }
    const sorted = [...operations.value].sort(
      (left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId)
    );
    const latest = sorted[sorted.length - 1]!;
    return statusFromOperation(latest);
  });

  watch(
    () => [toValue(entityId), resolvedCollectionId.value, offline.ready.value, offline.state.value],
    () => {
      connect(offline.getClient());
      void refresh();
    },
    { immediate: true }
  );

  onScopeDispose(() => {
    unsubscribe?.();
    unsubscribe = null;
  });

  return { status, operations, refresh };
}
