import { useI18n } from "vue-i18n";
import { toast } from "@/components/ui/sonner";
import {
  buildEntityBatchDrafts,
  buildEntityDeleteDraft,
  buildEntityDuplicateDraft,
  buildEntityMoveActionDraft,
  buildEntityUpdateActionDraft,
  entityBatchCommandType,
  type EntityActionContext,
  type EntityBatchAction,
  type EntityDuplicateValues,
  type EntityMoveActionValues,
} from "~~/lib/offline/entity-actions";
import { createUuid, type OfflineEntityUpdateValues } from "~~/lib/offline/entity-forms";
import { supportsOnlineFallback, type OfflineWriteAvailability } from "~~/lib/offline/write-interface";
import type { OfflineOperationDraft, StoredOfflineOperation } from "~~/lib/offline";
import { setActiveEntityBatch } from "./use-entity-batch-results";
import { useEntityWrite } from "./use-entity-write";

export type EntityActionOutcome<T = unknown> =
  | { kind: "queued"; operation: StoredOfflineOperation }
  | { kind: "online"; result: T }
  | { kind: "no_changes" }
  | { kind: "failed"; reason: string };

export interface EntityBatchOutcome {
  kind: "queued" | "online" | "no_changes" | "failed";
  batchId?: string;
  collectionId?: string;
  saved: number;
  failed: number;
  skipped: string[];
  reason?: string;
}

type OnlineFallback<T> = () => Promise<T>;

function queueTypeUnavailableReason(availability: OfflineWriteAvailability): string {
  return availability.reason ?? "not_write_prepared";
}

/**
 * Shared UI action layer for entity card/list operations (#253). On a visible
 * write-prepared copy every supported action builds a durable domain command
 * from the local base frozen when the action starts; otherwise the ordinary
 * online REST fallback runs exactly as before. Once a queue attempt starts it
 * never falls through to REST.
 */
export function useEntityActions() {
  const entityWrite = useEntityWrite();
  const { t } = useI18n();

  function collectionId(): string | null {
    return entityWrite.collectionId.value;
  }

  function setErrorStatus(reason: string): void {
    entityWrite.status.value = {
      phase: "error",
      labelKey: "offline.entity_form.status_error",
      reason,
      commandIds: [],
      operation: null,
    };
  }

  async function loadContext(targetCollectionId: string): Promise<EntityActionContext | null> {
    const client = entityWrite.offline.getClient();
    if (!client) {
      return null;
    }
    const view = await client.getLocalView(targetCollectionId).catch(() => null);
    if (!view?.visible || !view.snapshot) {
      return null;
    }
    return {
      snapshot: view.snapshot,
      operations: view.operations,
    };
  }

  async function captureActionContext(): Promise<{
    targetCollectionId: string | null;
    context: EntityActionContext | null;
  }> {
    const targetCollectionId = collectionId();
    return {
      targetCollectionId,
      context: targetCollectionId ? await loadContext(targetCollectionId) : null,
    };
  }

  async function availabilityFor(type: string): Promise<
    | {
        kind: "client";
        client: NonNullable<ReturnType<typeof entityWrite.offline.getClient>>;
        collectionId: string;
        availability: OfflineWriteAvailability;
      }
    | { kind: "unavailable" }
    | { kind: "failed"; reason: string }
  > {
    const client = entityWrite.offline.getClient();
    const targetCollectionId = collectionId();
    if (!client || !targetCollectionId) {
      return { kind: "unavailable" };
    }
    let availability: OfflineWriteAvailability;
    try {
      availability = await client.checkWriteAvailability(targetCollectionId, { type });
    } catch {
      return { kind: "failed", reason: "transaction_failed" };
    }
    return { kind: "client", client, collectionId: targetCollectionId, availability };
  }

  async function callOnline<T>(fallback: OnlineFallback<T>): Promise<EntityActionOutcome<T>> {
    try {
      return { kind: "online", result: await fallback() };
    } catch {
      return { kind: "failed", reason: "online_failed" };
    }
  }

  async function saveSingle<T>(
    type: string,
    buildDraft: (context: EntityActionContext) => OfflineOperationDraft | null,
    onlineFallback?: OnlineFallback<T>
  ): Promise<EntityActionOutcome<T>> {
    const { context: actionContext } = await captureActionContext();
    const resolved = await availabilityFor(type);
    if (resolved.kind === "failed") {
      setErrorStatus(resolved.reason);
      return { kind: "failed", reason: resolved.reason };
    }
    if (resolved.kind === "unavailable") {
      if (!onlineFallback) {
        return { kind: "failed", reason: "not_saved" };
      }
      return callOnline(onlineFallback);
    }
    if (!resolved.availability.available) {
      if (supportsOnlineFallback(resolved.availability) && onlineFallback) {
        return callOnline(onlineFallback);
      }
      const reason = queueTypeUnavailableReason(resolved.availability);
      setErrorStatus(reason);
      return { kind: "failed", reason };
    }

    if (!actionContext) {
      return { kind: "failed", reason: "not_write_prepared" };
    }
    const draft = buildDraft(actionContext);
    if (!draft) {
      return { kind: "no_changes" };
    }
    const saved = await entityWrite.saveDraft(draft, { collectionId: resolved.collectionId });
    if (saved.kind === "queued") {
      return { kind: "queued", operation: saved.operation };
    }
    if (saved.kind === "online") {
      return { kind: "online", result: saved.result as T };
    }
    return { kind: "failed", reason: String(saved.reason ?? "unknown") };
  }

  async function updateEntity<T = unknown>(
    entityId: string,
    values: OfflineEntityUpdateValues,
    options: { onlineFallback?: OnlineFallback<T> } = {}
  ): Promise<EntityActionOutcome<T>> {
    return saveSingle(
      "entity.update",
      context => buildEntityUpdateActionDraft(entityId, context, values),
      options.onlineFallback
    );
  }

  async function moveEntity<T = unknown>(
    entityId: string,
    values: EntityMoveActionValues,
    options: { onlineFallback?: OnlineFallback<T> } = {}
  ): Promise<EntityActionOutcome<T>> {
    return saveSingle(
      "entity.move",
      context => buildEntityMoveActionDraft(entityId, context, values),
      options.onlineFallback
    );
  }

  async function deleteEntity<T = unknown>(
    entityId: string,
    options: { onlineFallback?: OnlineFallback<T> } = {}
  ): Promise<EntityActionOutcome<T>> {
    return saveSingle("entity.delete", context => buildEntityDeleteDraft(entityId, context), options.onlineFallback);
  }

  async function duplicateEntity<T = unknown>(
    sourceId: string,
    values: EntityDuplicateValues,
    options: { onlineFallback?: OnlineFallback<T> } = {}
  ): Promise<EntityActionOutcome<T> & { newEntityId?: string }> {
    const newEntityId = values.newEntityId ?? createUuid();
    const outcome = await saveSingle(
      "entity.duplicate",
      context => buildEntityDuplicateDraft(sourceId, context, { ...values, newEntityId }),
      options.onlineFallback
    );
    if (outcome.kind === "queued" || outcome.kind === "online") {
      return { ...outcome, newEntityId };
    }
    return outcome;
  }

  /**
   * Run a bulk action over explicitly frozen selected IDs. Each selected record
   * becomes its own command with a shared batchId; the caller can watch the
   * partial result through the batch panel or /offline.
   */
  async function runBatch(
    selectedIds: readonly string[],
    action: EntityBatchAction,
    options: {
      onlineFallback?: () => Promise<void>;
      copyPrefix?: string;
      copyAttachments?: boolean;
      copyMaintenance?: boolean;
      copyCustomFields?: boolean;
    } = {}
  ): Promise<EntityBatchOutcome> {
    const fail = (reason: string, extra: Partial<EntityBatchOutcome> = {}): EntityBatchOutcome => ({
      kind: "failed",
      saved: 0,
      failed: 0,
      skipped: [],
      reason,
      ...extra,
    });
    const frozenIds = [...new Set(selectedIds.filter(id => typeof id === "string" && id.length > 0))];
    if (frozenIds.length === 0) {
      return fail("no_selection");
    }
    if (action.kind === "tags" && action.add.length === 0 && action.remove.length === 0) {
      return { kind: "no_changes", saved: 0, failed: 0, skipped: [] };
    }
    const { context: actionContext } = await captureActionContext();
    const type = entityBatchCommandType(action);
    const resolved = await availabilityFor(type);
    if (resolved.kind === "unavailable") {
      if (options.onlineFallback) {
        await options.onlineFallback();
        return { kind: "online", saved: 0, failed: 0, skipped: [] };
      }
      return fail("not_saved");
    }
    if (resolved.kind === "failed") {
      return fail(resolved.reason);
    }
    if (!resolved.availability.available) {
      if (supportsOnlineFallback(resolved.availability) && options.onlineFallback) {
        await options.onlineFallback();
        return { kind: "online", saved: 0, failed: 0, skipped: [] };
      }
      return fail(queueTypeUnavailableReason(resolved.availability));
    }
    if (!actionContext) {
      return fail("not_write_prepared");
    }
    const batchId = createUuid();
    const built = buildEntityBatchDrafts(frozenIds, actionContext, action, {
      batchId,
      copyPrefix: options.copyPrefix,
      copyAttachments: options.copyAttachments,
      copyMaintenance: options.copyMaintenance,
      copyCustomFields: options.copyCustomFields,
    });
    if (built.drafts.length === 0) {
      return fail("no_matching_records", { skipped: built.skipped });
    }
    setActiveEntityBatch(resolved.collectionId, batchId, built.skipped);
    let saved = 0;
    let failed = 0;
    let lastFailure = "";
    for (const draft of built.drafts) {
      const result = await entityWrite.saveDraft(draft, { collectionId: resolved.collectionId });
      if (result.kind === "queued") {
        saved += 1;
      } else {
        failed += 1;
        lastFailure = result.kind === "failed" ? String(result.reason ?? "unknown") : "online_failed";
      }
    }
    if (built.skipped.length > 0 && saved === 0 && failed === 0) {
      toast.error(t("offline.batch.nothing_selected"));
    }
    if (saved === 0 && failed > 0) {
      return fail(lastFailure || "unknown", {
        batchId,
        collectionId: resolved.collectionId,
        failed,
        skipped: built.skipped,
      });
    }
    return {
      kind: "queued",
      batchId,
      collectionId: resolved.collectionId,
      saved,
      failed,
      skipped: built.skipped,
      ...(failed > 0 ? { reason: lastFailure } : {}),
    };
  }

  return {
    updateEntity,
    moveEntity,
    deleteEntity,
    duplicateEntity,
    runBatch,
  };
}
