import { computed, onScopeDispose, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  operationRecordName,
  operationTarget,
  type OfflineQueueStatus,
  type OfflineSyncClient,
  type OfflineWriteSnapshot,
  type StoredOfflineOperation,
} from "~~/lib/offline";
import { useOfflineMode } from "./use-offline-mode";
import { useViewPreferences } from "./use-preferences";

export interface ActiveEntityBatch {
  collectionId: string;
  batchId: string;
}

export interface EntityBatchEntry {
  commandId: string;
  recordId: string;
  name: string;
  status: OfflineQueueStatus;
  statusLabelKey: string;
  reason: string | null;
  reasonLabelKey: string | null;
}

export interface EntityBatchSummary {
  total: number;
  applied: number;
  attention: number;
  waiting: number;
  entries: EntityBatchEntry[];
}

const activeBatch = ref<ActiveEntityBatch | null>(null);
const activeSkipped = ref<(ActiveEntityBatch & { ids: string[] }) | null>(null);
let dismissedBatchKey: string | null = null;

function batchKey(collectionId: string, batchId: string): string {
  return `${collectionId}:${batchId}`;
}

export function setActiveEntityBatch(collectionId: string, batchId: string, skippedIds: string[] = []): void {
  activeBatch.value = { collectionId, batchId };
  activeSkipped.value = skippedIds.length > 0 ? { collectionId, batchId, ids: [...new Set(skippedIds)] } : null;
  dismissedBatchKey = null;
}

export function clearActiveEntityBatch(): void {
  activeBatch.value = null;
  activeSkipped.value = null;
}

export function useEntityBatchResults() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const { te } = useI18n();

  const operations = ref<StoredOfflineOperation[]>([]);
  const snapshot = ref<OfflineWriteSnapshot | null>(null);
  const active = ref<ActiveEntityBatch | null>(activeBatch.value);
  let connectedClient: OfflineSyncClient | null = null;
  let unsubscribe: (() => void) | null = null;
  let refreshToken = 0;

  function currentCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function refresh(): Promise<void> {
    const token = ++refreshToken;
    const collectionId = currentCollectionId();
    const client = offline.getClient();
    if (!collectionId || !client) {
      operations.value = [];
      snapshot.value = null;
      active.value = null;
      return;
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (token !== refreshToken) {
      return;
    }
    if (!view?.snapshot) {
      operations.value = [];
      snapshot.value = null;
      active.value = null;
      return;
    }
    let current = activeBatch.value;
    if (current && current.collectionId !== collectionId) {
      activeBatch.value = null;
      current = null;
    }
    if (!current) {
      const latestByBatch = new Map<string, { sequence: number; hasOpen: boolean }>();
      for (const operation of view.operations) {
        if (!operation.batchId) {
          continue;
        }
        const entry = latestByBatch.get(operation.batchId) ?? { sequence: 0, hasOpen: false };
        entry.sequence = Math.max(entry.sequence, operation.sequence);
        if (operation.status !== "accepted") {
          entry.hasOpen = true;
        }
        latestByBatch.set(operation.batchId, entry);
      }
      let chosen: string | null = null;
      let chosenSequence = -1;
      for (const [batchId, entry] of latestByBatch) {
        if (entry.hasOpen && entry.sequence > chosenSequence && batchKey(collectionId, batchId) !== dismissedBatchKey) {
          chosen = batchId;
          chosenSequence = entry.sequence;
        }
      }
      if (chosen) {
        activeBatch.value = { collectionId, batchId: chosen };
        current = activeBatch.value;
      }
    }
    active.value = current;
    snapshot.value = view.snapshot;
    if (current) {
      operations.value = view.operations
        .filter(operation => operation.batchId === current!.batchId)
        .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId));
    } else {
      operations.value = [];
    }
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
        if (id === currentCollectionId()) {
          void refresh();
        }
      });
    }
  }

  const summary = computed<EntityBatchSummary>(() => {
    const entries: EntityBatchEntry[] = operations.value.map(operation => {
      const target = operationTarget(operation);
      const reason = operation.lastError?.code ?? operation.result?.code ?? operation.result?.reason ?? null;
      const reasonKey = reason ? `offline.queue.reasons.${reason}` : null;
      return {
        commandId: operation.commandId,
        recordId: target?.recordId ?? "",
        name: operationRecordName(operation, snapshot.value) || target?.recordId || operation.commandId,
        status: operation.status,
        statusLabelKey: `offline.queue.states.${operation.status}`,
        reason,
        reasonLabelKey: reasonKey && te(reasonKey) ? reasonKey : null,
      };
    });
    const current = active.value;
    const skipped =
      current &&
      activeSkipped.value &&
      activeSkipped.value.collectionId === current.collectionId &&
      activeSkipped.value.batchId === current.batchId
        ? activeSkipped.value.ids
        : [];
    for (const recordId of skipped) {
      entries.push({
        commandId: `skipped:${recordId}`,
        recordId,
        name: recordId,
        status: "conflict",
        statusLabelKey: "offline.queue.states.conflict",
        reason: "record_missing",
        reasonLabelKey: te("offline.queue.reasons.record_missing") ? "offline.queue.reasons.record_missing" : null,
      });
    }
    return {
      total: entries.length,
      applied: entries.filter(entry => entry.status === "accepted").length,
      attention: entries.filter(entry => entry.status === "conflict" || entry.status === "requires_review").length,
      waiting: entries.filter(entry => entry.status === "pending" || entry.status === "paused").length,
      entries,
    };
  });

  const visible = computed(
    () => Boolean(active.value) && active.value!.collectionId === currentCollectionId() && operations.value.length > 0
  );

  function dismiss(): void {
    if (active.value) {
      dismissedBatchKey = batchKey(active.value.collectionId, active.value.batchId);
    }
    clearActiveEntityBatch();
    active.value = null;
    operations.value = [];
  }

  watch(
    () => [
      offline.ready.value,
      offline.state.value,
      offline.activeCollectionId.value,
      preferences.value.collectionId,
      activeBatch.value,
    ],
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

  return {
    active,
    operations,
    snapshot,
    summary,
    visible,
    refresh,
    dismiss,
  };
}
