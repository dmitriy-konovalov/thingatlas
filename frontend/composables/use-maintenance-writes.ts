import type { MaintenanceEntry, MaintenanceEntryCreate, MaintenanceEntryUpdate } from "~~/lib/api/types/data-contracts";
import type { OfflineCommandType } from "~~/lib/offline/write-interface";
import {
  generateCommandId,
  submitCollectionWrite,
  supportsOnlineFallback,
  type OfflineWriteSnapshot,
  type StoredOfflineOperation,
} from "~~/lib/offline";
import {
  buildMaintenanceCompleteDraft,
  buildMaintenanceCreateDraft,
  buildMaintenanceDeleteDraft,
  buildMaintenanceUpdateDraft,
  maintenanceRecordFromSnapshotEntry,
  normalizeMaintenanceCostInput,
  normalizeMaintenanceWriteValues,
  type MaintenanceDraftBuildResult,
  type MaintenanceRecordInput,
  type MaintenanceWriteValues,
} from "~~/lib/offline/maintenance-forms";
import { toDateOnlyString } from "~/lib/datelib/dateOnly";
import { useOfflineMode } from "./use-offline-mode";
import { useUserApi } from "./use-api";
import { useViewPreferences } from "./use-preferences";

export interface MaintenanceWriteOnlineResult<T> {
  data?: T;
  error?: unknown;
  status?: number;
}

export type MaintenanceWriteOutcome<T> =
  | { kind: "queued"; recordId: string | null }
  | { kind: "online"; result: MaintenanceWriteOnlineResult<T> }
  | { kind: "failed"; reason: string; code?: string; recordId?: string };

export interface MaintenanceEntryFormValues {
  completedDate: string;
  scheduledDate: string;
  name: string;
  description: string;
  cost: string;
}

interface LocalWriteContext {
  snapshot: OfflineWriteSnapshot;
  operations: StoredOfflineOperation[];
}

const KNOWN_REASON_CODES = new Set([
  "precondition_conflict",
  "record_missing",
  "dependency_missing",
  "rule_violation",
  "invalid_request",
  "record_id_conflict",
  "limit_exceeded",
  "outcome_unknown",
  "replay_window_closed",
  "epoch_closed",
  "receipt_closed",
  "command_id_conflict",
  "membership_changed",
  "timeout",
  "network_error",
  "offline",
  "session_unverified",
  "write_paused",
  "incompatible_server",
  "unknown",
]);

const LOCAL_BUILDER_CODES = new Set([
  "invalid_name",
  "description_too_long",
  "invalid_cost",
  "maintenance_dates_required",
  "target_missing",
]);

export function maintenanceWriteErrorTranslationKey(outcome: { reason?: string; code?: string }): string {
  const code = outcome.code ?? outcome.reason ?? "unknown";
  if (code === "maintenance_dates_required") {
    return "maintenance.toast.dates_required";
  }
  if (LOCAL_BUILDER_CODES.has(code)) {
    return `offline.maintenance.errors.${code}`;
  }
  if (KNOWN_REASON_CODES.has(code)) {
    return `offline.queue.reasons.${code}`;
  }
  if (
    code === "dependency_blocked" ||
    code === "not_write_prepared" ||
    code === "write_basis_mismatch" ||
    code === "transaction_failed"
  ) {
    return `offline.maintenance.errors.${code}`;
  }
  if (code === "not_saved" || code === "not_visible") {
    return "offline.maintenance.errors.not_saved";
  }
  return "offline.queue.reasons.unknown";
}

function normalizeOnlineResult<T>(result: unknown): MaintenanceWriteOnlineResult<T> {
  if (typeof result === "object" && result !== null) {
    const typed = result as { data?: T; error?: unknown; status?: number };
    return { data: typed.data, error: typed.error, status: typed.status };
  }
  return { error: result };
}

async function callOnline<T>(fallback: () => Promise<unknown>): Promise<MaintenanceWriteOutcome<T>> {
  try {
    return {
      kind: "online",
      result: normalizeOnlineResult<T>(await fallback()),
    };
  } catch (error) {
    return { kind: "online", result: { error } };
  }
}

function apiValues(values: MaintenanceWriteValues | MaintenanceEntryFormValues): {
  completedDate: string;
  scheduledDate: string;
  name: string;
  description: string;
  cost: string;
} {
  return {
    completedDate: values.completedDate ?? "",
    scheduledDate: values.scheduledDate ?? "",
    name: values.name,
    description: values.description,
    cost: normalizeMaintenanceCostInput(values.cost) ?? values.cost ?? "0",
  };
}

type MaintenanceEntryInput = MaintenanceEntry & {
  entityId?: string;
  itemID?: string;
  version?: string;
};

function recordFromEntry(entry: MaintenanceEntryInput): MaintenanceRecordInput {
  return maintenanceRecordFromSnapshotEntry({
    id: entry.id,
    version: entry.version,
    entityId: entry.entityId ?? entry.itemID ?? "",
    completedDate: typeof entry.completedDate === "string" && entry.completedDate.trim() ? entry.completedDate : null,
    scheduledDate: typeof entry.scheduledDate === "string" && entry.scheduledDate.trim() ? entry.scheduledDate : null,
    name: entry.name,
    description: entry.description,
    cost: entry.cost,
  })!;
}

export function useMaintenanceWrites() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const api = useUserApi();

  function activeCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function runQueuedOrOnline<T>(
    type: OfflineCommandType,
    buildDraft: (context: LocalWriteContext) => MaintenanceDraftBuildResult,
    onlineFallback: () => Promise<unknown>
  ): Promise<MaintenanceWriteOutcome<T>> {
    const client = offline.getClient();
    const collectionId = activeCollectionId();
    if (!client || !collectionId) {
      return callOnline(onlineFallback);
    }
    let availability: Awaited<ReturnType<typeof client.checkWriteAvailability>>;
    try {
      availability = await client.checkWriteAvailability(collectionId, {
        type,
      });
    } catch {
      return { kind: "failed", reason: "transaction_failed" };
    }
    if (!availability.available) {
      if (supportsOnlineFallback(availability)) {
        return callOnline(onlineFallback);
      }
      return {
        kind: "failed",
        reason: availability.reason ?? "not_write_prepared",
      };
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (!view?.visible || !view.snapshot) {
      return { kind: "failed", reason: "not_write_prepared" };
    }
    const built = buildDraft({
      snapshot: view.snapshot,
      operations: view.operations,
    });
    if (!built.ok) {
      if (built.reason === "unchanged") {
        return { kind: "queued", recordId: null };
      }
      return { kind: "failed", reason: built.reason, code: built.reason };
    }
    const saved = await submitCollectionWrite(client, {
      collectionId,
      draft: built.draft,
    });
    if (saved.kind === "queued") {
      await offline.refresh().catch(() => undefined);
      return {
        kind: "queued",
        recordId:
          (built.draft.intent.maintenanceId as string | undefined) ??
          built.draft.localEffect.maintenanceEntry?.id ??
          null,
      };
    }
    if (saved.kind === "failed") {
      return { kind: "failed", reason: saved.reason };
    }
    return { kind: "online", result: normalizeOnlineResult<T>(saved.result) };
  }

  async function createEntry(
    itemId: string,
    values: MaintenanceEntryFormValues,
    options: { batchId?: string | null } = {}
  ): Promise<MaintenanceWriteOutcome<MaintenanceEntry>> {
    const normalized = normalizeMaintenanceWriteValues(values);
    if (!normalized.ok) {
      return {
        kind: "failed",
        reason: normalized.reason,
        code: normalized.reason,
      };
    }
    const maintenanceId = generateCommandId();
    const commandId = generateCommandId();
    return runQueuedOrOnline<MaintenanceEntry>(
      "maintenance.create",
      ({ snapshot, operations }) =>
        buildMaintenanceCreateDraft(
          {
            maintenanceId,
            entityId: itemId,
            commandId,
            batchId: options.batchId ?? null,
            entityAvailable: snapshot.entities.some(entity => entity.id === itemId),
            values: normalized.values,
          },
          operations
        ),
      () => api.items.maintenance.create(itemId, apiValues(normalized.values) as MaintenanceEntryCreate)
    );
  }

  async function createEntries(
    itemIds: string[],
    values: MaintenanceEntryFormValues
  ): Promise<Array<MaintenanceWriteOutcome<MaintenanceEntry>>> {
    const batchId = itemIds.length > 1 ? generateCommandId() : null;
    const outcomes: Array<MaintenanceWriteOutcome<MaintenanceEntry>> = [];
    for (const itemId of itemIds) {
      outcomes.push(await createEntry(itemId, values, { batchId }));
    }
    return outcomes;
  }

  function snapshotRecord(
    context: LocalWriteContext,
    maintenanceId: string,
    fallback?: MaintenanceEntryInput | null
  ): MaintenanceRecordInput | null {
    const fromSnapshot = maintenanceRecordFromSnapshotEntry(
      context.snapshot.maintenanceEntries?.find(entry => entry.id === maintenanceId)
    );
    if (fromSnapshot) {
      return fromSnapshot;
    }
    return fallback ? recordFromEntry(fallback) : null;
  }

  async function updateEntry(
    entry: MaintenanceEntryInput,
    values: MaintenanceEntryFormValues | MaintenanceWriteValues
  ): Promise<MaintenanceWriteOutcome<MaintenanceEntry>> {
    const normalized = normalizeMaintenanceWriteValues(values);
    if (!normalized.ok) {
      return {
        kind: "failed",
        reason: normalized.reason,
        code: normalized.reason,
      };
    }
    const commandId = generateCommandId();
    return runQueuedOrOnline<MaintenanceEntry>(
      "maintenance.update",
      context =>
        buildMaintenanceUpdateDraft(
          {
            commandId,
            current: snapshotRecord(context, entry.id, entry),
            values: normalized.values,
          },
          context.operations
        ),
      () => api.maintenance.update(entry.id, apiValues(normalized.values) as MaintenanceEntryUpdate)
    );
  }

  async function completeEntry(entry: MaintenanceEntryInput): Promise<MaintenanceWriteOutcome<MaintenanceEntry>> {
    const completedDate = toDateOnlyString(new Date());
    const commandId = generateCommandId();
    const onlineValues = {
      completedDate,
      scheduledDate: (entry.scheduledDate as string) ?? "",
      name: entry.name,
      description: entry.description,
      cost: entry.cost,
    };
    return runQueuedOrOnline<MaintenanceEntry>(
      "maintenance.update",
      context =>
        buildMaintenanceCompleteDraft(
          {
            commandId,
            current: snapshotRecord(context, entry.id, entry),
            completedDate,
          },
          context.operations
        ),
      () => api.maintenance.update(entry.id, apiValues(onlineValues) as MaintenanceEntryUpdate)
    );
  }

  async function deleteEntry(entry: MaintenanceEntryInput): Promise<MaintenanceWriteOutcome<void>> {
    const commandId = generateCommandId();
    return runQueuedOrOnline<void>(
      "maintenance.delete",
      context =>
        buildMaintenanceDeleteDraft(
          {
            commandId,
            current: snapshotRecord(context, entry.id, entry),
          },
          context.operations
        ),
      () => api.maintenance.delete(entry.id)
    );
  }

  return {
    createEntry,
    createEntries,
    updateEntry,
    completeEntry,
    deleteEntry,
  };
}
