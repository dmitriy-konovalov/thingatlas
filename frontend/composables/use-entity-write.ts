import { computed, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import { useI18n } from "vue-i18n";
import { toast } from "@/components/ui/sonner";
import { submitCollectionWrite, type OfflineWriteGatewayResult } from "~~/lib/offline/write-interface";
import type {
  OfflineOperationDraft,
  OfflineOutgoingFileInput,
  OfflineSnapshotField,
  OfflineSyncClient,
  OfflineWriteEntity,
  OfflineWriteSnapshot,
  StoredOfflineOperation,
} from "~~/lib/offline";
import {
  buildEntityUpdateDraft,
  collectEntityDependencyCommandIds,
  createUuid,
  normalizeOfflineEntityFields,
  offlineOperationEntityId,
  rebaseOfflineEntityFields,
  rebaseOfflineEntityPlacement,
  rebaseOfflineEntityScalars,
  rebaseOfflineEntityTags,
  type OfflineEntityPlacement,
  type OfflineEntityUpdateValues,
} from "~~/lib/offline/entity-forms";
import { buildEntityMoveActionDraft, type EntityMoveActionValues } from "~~/lib/offline/entity-actions";
import { useOfflineMode } from "./use-offline-mode";
import { useOfflineRefresh } from "./use-offline-view-version";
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

export type EntityWritePhaseTone = "neutral" | "success" | "warning" | "danger";
export type EntityWritePhaseIcon = "info" | "loading" | "local" | "offline" | "check" | "alert";

export interface EntityWritePhaseMeta {
  labelKey: string;
  tone: EntityWritePhaseTone;
  icon: EntityWritePhaseIcon;
  /** The optimistic local value (for example a pending asset ID) is still unconfirmed. */
  unconfirmed: boolean;
}

export const ENTITY_WRITE_PHASE_META: Record<EntityWritePhase, EntityWritePhaseMeta> = {
  idle: { labelKey: "", tone: "neutral", icon: "info", unconfirmed: false },
  saving: {
    labelKey: "offline.entity_form.status_saving",
    tone: "neutral",
    icon: "loading",
    unconfirmed: false,
  },
  local: {
    labelKey: "offline.entity_form.status_local",
    tone: "neutral",
    icon: "local",
    unconfirmed: true,
  },
  paused: {
    labelKey: "offline.entity_form.status_paused",
    tone: "warning",
    icon: "offline",
    unconfirmed: true,
  },
  accepted: {
    labelKey: "offline.entity_form.status_accepted",
    tone: "success",
    icon: "check",
    unconfirmed: false,
  },
  conflict: {
    labelKey: "offline.entity_form.status_conflict",
    tone: "danger",
    icon: "alert",
    unconfirmed: true,
  },
  requires_review: {
    labelKey: "offline.entity_form.status_requires_review",
    tone: "danger",
    icon: "alert",
    unconfirmed: true,
  },
  error: {
    labelKey: "offline.entity_form.status_error",
    tone: "danger",
    icon: "alert",
    unconfirmed: false,
  },
  online: {
    labelKey: "offline.entity_form.status_online",
    tone: "success",
    icon: "check",
    unconfirmed: false,
  },
  no_changes: {
    labelKey: "offline.entity_form.status_no_changes",
    tone: "neutral",
    icon: "info",
    unconfirmed: false,
  },
};

export function isUnconfirmedEntityWritePhase(phase: EntityWritePhase | null | undefined): boolean {
  return Boolean(phase && ENTITY_WRITE_PHASE_META[phase].unconfirmed);
}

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

const OPERATION_STATUS_PHASE: Record<StoredOfflineOperation["status"], EntityWritePhase> = {
  pending: "local",
  paused: "paused",
  accepted: "accepted",
  conflict: "conflict",
  requires_review: "requires_review",
};

const STATUS_PRIORITY: readonly StoredOfflineOperation["status"][] = [
  "requires_review",
  "conflict",
  "pending",
  "paused",
  "accepted",
];

function statusFromOperation(operation: StoredOfflineOperation): EntityWriteStatus {
  const phase = OPERATION_STATUS_PHASE[operation.status] ?? "error";
  const detailReason = operation.lastError?.reason ?? operation.result?.reason ?? null;
  const reason =
    operation.status === "accepted"
      ? null
      : detailReason === "upload_too_large"
        ? detailReason
        : (operation.lastError?.code ?? operation.result?.code ?? detailReason);
  return {
    phase,
    labelKey: ENTITY_WRITE_PHASE_META[phase].labelKey,
    reason,
    commandIds: [operation.commandId],
    operation,
  };
}

function latestOperation(operations: readonly StoredOfflineOperation[]): StoredOfflineOperation {
  return [...operations].sort(
    (left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId)
  )[operations.length - 1]!;
}

/**
 * One precedence rule for form and detail status so both surfaces agree on
 * which operation describes the record: problems and pending work win over
 * accepted history, and ties pick the latest sequence.
 */
export function resolveEntityWriteStatus(operations: readonly StoredOfflineOperation[]): EntityWriteStatus | null {
  if (operations.length === 0) {
    return null;
  }
  for (const status of STATUS_PRIORITY) {
    const matches = operations.filter(operation => operation.status === status);
    if (matches.length > 0) {
      return statusFromOperation(latestOperation(matches));
    }
  }
  return statusFromOperation(latestOperation(operations));
}

export function makeErrorWriteStatus(reason: string): EntityWriteStatus {
  return {
    phase: "error",
    labelKey: ENTITY_WRITE_PHASE_META.error.labelKey,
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
    const resolved = resolveEntityWriteStatus(operations);
    if (resolved) {
      status.value = resolved;
    }
  }

  function trackOperations(collectionIdToTrack: string, commandIds: readonly string[]): void {
    trackedCollectionId = collectionIdToTrack;
    trackedCommandIds = [...commandIds];
    connectClient(offline.getClient());
    if (commandIds.length > 0) {
      status.value = {
        phase: "local",
        labelKey: ENTITY_WRITE_PHASE_META.local.labelKey,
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
      outgoingFiles?: OfflineOutgoingFileInput[];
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
      labelKey: ENTITY_WRITE_PHASE_META.saving.labelKey,
      reason: null,
      commandIds: [],
      operation: null,
    };

    let result: EntityWriteSaveResult<T>;
    try {
      result = await submitCollectionWrite(offline.getClient(), {
        collectionId: targetCollectionId,
        draft,
        outgoingFiles: options.outgoingFiles,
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
        labelKey: ENTITY_WRITE_PHASE_META.online.labelKey,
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
      labelKey: ENTITY_WRITE_PHASE_META.no_changes.labelKey,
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

export interface EntityEditWriteOptions {
  entityId: MaybeRefOrGetter<string>;
  failureMessageKey: MaybeRefOrGetter<string>;
  /** Toast shown when an unchanged form closes back to the detail page. */
  savedMessageKey?: MaybeRefOrGetter<string>;
  /** Current form values, or null before the form data is loaded. */
  values: () => OfflineEntityUpdateValues | null;
  /** Current placement/type values for an entity.move command, if the form exposes them. */
  moveValues?: () => EntityMoveActionValues | null;
  /** Apply server-confirmed scalar values for fields the user has not touched. */
  onScalarsRebased?: (values: Partial<Record<string, unknown>>) => void;
  /** Apply server-confirmed tag changes merged with the user's tag edits. */
  onTagsRebased?: (tagIds: string[]) => void;
  /** Apply normalized fields or server-confirmed field changes merged with user edits. */
  onFieldsNormalized?: (fields: OfflineSnapshotField[]) => void;
  /** Apply server-confirmed placement/type values for controls the user has not changed. */
  onPlacementRebased?: (placement: OfflineEntityPlacement, snapshot: OfflineWriteSnapshot) => void;
  /** Page-specific guard; return false when the save must be aborted. */
  beforeSave?: (baseline: OfflineWriteEntity) => boolean;
  detailPath?: (entityId: string) => string;
}

export type EntityEditSaveOutcome = "saved" | "no_changes" | "failed";

export type EntityWriteController = ReturnType<typeof useEntityWrite>;

/**
 * Shared baseline and save flow for the item/location editors. It always
 * refreshes the baseline from the local view before building an update so a
 * server-confirmed value (such as an assigned asset ID) is rebased into fields
 * the user has not edited and never sent back as an empty edit.
 */
export function useEntityEditWrite(entityWrite: EntityWriteController, options: EntityEditWriteOptions) {
  const { t } = useI18n();
  const baseline = ref<OfflineWriteEntity | null>(null);
  const saving = ref(false);
  let captureToken = 0;

  const entityId = computed(() => toValue(options.entityId) ?? "");

  async function captureBaseline(): Promise<OfflineWriteEntity | null> {
    if (!entityWrite.localWriteMode.value) {
      baseline.value = null;
      return null;
    }
    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    const id = entityId.value;
    if (!client || !collectionId || !id) {
      baseline.value = null;
      return null;
    }
    const token = ++captureToken;
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (token !== captureToken) {
      return baseline.value;
    }
    const entity = view?.snapshot?.entities.find(entry => entry.id === id);
    const next = entity ? (structuredClone(entity) as unknown as OfflineWriteEntity) : null;
    const previous = baseline.value;
    baseline.value = next;
    if (previous && next && previous.id === next.id) {
      const formValues = options.values();
      if (formValues) {
        const rebased = rebaseOfflineEntityScalars(previous, next, formValues.scalars ?? {});
        if (Object.keys(rebased).length > 0) {
          options.onScalarsRebased?.(rebased);
        }
        const rebasedTags = rebaseOfflineEntityTags(previous, next, formValues.tagIds);
        if (rebasedTags) {
          options.onTagsRebased?.(rebasedTags);
        }
        const rebasedFields = rebaseOfflineEntityFields(
          previous,
          next,
          formValues.fields as OfflineSnapshotField[] | undefined
        );
        if (rebasedFields) {
          options.onFieldsNormalized?.(rebasedFields);
        }
      }
      const placement = options.moveValues?.();
      if (placement && options.onPlacementRebased && view?.snapshot) {
        const rebasedPlacement = rebaseOfflineEntityPlacement(previous, next, placement);
        if (rebasedPlacement) {
          options.onPlacementRebased(rebasedPlacement, view.snapshot);
        }
      }
    }
    return next;
  }

  async function saveLocalEdit(redirect = false): Promise<EntityEditSaveOutcome> {
    const id = entityId.value;
    if (!id) {
      return "failed";
    }
    await captureBaseline();
    const currentBaseline = baseline.value;
    if (!currentBaseline) {
      toast.error(t(toValue(options.failureMessageKey)));
      return "failed";
    }
    if (options.beforeSave && !options.beforeSave(currentBaseline)) {
      return "failed";
    }
    const formValues = options.values();
    if (!formValues) {
      toast.error(t(toValue(options.failureMessageKey)));
      return "failed";
    }

    const normalizedFields = normalizeOfflineEntityFields(formValues.fields, createUuid);
    options.onFieldsNormalized?.(normalizedFields);

    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    const view = client && collectionId ? await client.getLocalView(collectionId).catch(() => null) : null;
    const draftBase = buildEntityUpdateDraft(
      id,
      currentBaseline,
      {
        scalars: formValues.scalars,
        tagIds: formValues.tagIds ?? currentBaseline.tagIds,
        fields: normalizedFields,
      },
      { dependsOn: [] }
    );
    const draft = draftBase
      ? {
          ...draftBase,
          dependsOn: collectEntityDependencyCommandIds(view?.operations, {
            entityId: id,
            tagIds: [...(draftBase.localEffect.tags?.add ?? []), ...(draftBase.localEffect.tags?.remove ?? [])],
            effect: draftBase.localEffect,
          }),
        }
      : null;
    const moveValues = options.moveValues?.();
    const moveDraft =
      moveValues && view?.snapshot
        ? buildEntityMoveActionDraft(id, { snapshot: view.snapshot, operations: view.operations }, moveValues)
        : null;
    const drafts = [draft, moveDraft].filter((entry): entry is NonNullable<typeof entry> => entry !== null);
    if (drafts.length === 0) {
      entityWrite.markNoChanges();
      const messageKey = options.savedMessageKey ? toValue(options.savedMessageKey) : null;
      if (redirect && options.detailPath) {
        if (messageKey) {
          toast.success(t(messageKey));
        } else {
          toast.info(t("offline.entity_form.status_no_changes"));
        }
        await navigateTo(options.detailPath(id));
      } else {
        toast.info(t("offline.entity_form.status_no_changes"));
      }
      return "no_changes";
    }

    saving.value = true;
    const savedCommandIds: string[] = [];
    let failed = false;
    for (const candidate of drafts) {
      const result = await entityWrite.saveDraft(candidate, { collectionId });
      if (result.kind === "queued") {
        savedCommandIds.push(result.operation.commandId);
      } else {
        failed = true;
        break;
      }
    }
    saving.value = false;

    if (failed) {
      const retainedCommandIds: string[] = [];
      for (const commandId of savedCommandIds) {
        const discarded =
          client && collectionId
            ? await client.discardOperation(collectionId, commandId).catch(() => ({ discarded: false }))
            : { discarded: false };
        if (!discarded.discarded) {
          retainedCommandIds.push(commandId);
        }
      }
      if (retainedCommandIds.length > 0 && collectionId) {
        entityWrite.trackOperations(collectionId, retainedCommandIds);
      }
      toast.error(t(toValue(options.failureMessageKey)));
      await captureBaseline();
      return "failed";
    }

    if (savedCommandIds.length > 0 && collectionId) {
      entityWrite.trackOperations(collectionId, savedCommandIds);
    }

    toast.success(t("offline.entity_form.status_local"));
    await captureBaseline();
    if (redirect && options.detailPath) {
      await navigateTo(options.detailPath(id));
    }
    return "saved";
  }

  useOfflineRefresh(
    () => captureBaseline(),
    () => entityWrite.localWriteMode.value && Boolean(entityId.value)
  );

  return {
    baseline,
    saving,
    captureBaseline,
    saveLocalEdit,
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
    operations.value = view?.operations.filter(operation => offlineOperationEntityId(operation) === id) ?? [];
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

  const status = computed<EntityWriteStatus | null>(() => resolveEntityWriteStatus(operations.value));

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
