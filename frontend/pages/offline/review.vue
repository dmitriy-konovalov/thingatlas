<script setup lang="ts">
  import { computed, onMounted, onUnmounted, reactive, ref, shallowRef, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiArrowLeft from "~icons/mdi/arrow-left";
  import MdiAlertCircleOutline from "~icons/mdi/alert-circle-outline";
  import MdiCheckCircleOutline from "~icons/mdi/check-circle-outline";
  import MdiLoading from "~icons/mdi/loading";
  import MdiPencilOutline from "~icons/mdi/pencil-outline";
  import MdiShieldAlertOutline from "~icons/mdi/shield-alert-outline";
  import MdiSwapHorizontal from "~icons/mdi/swap-horizontal";
  import BaseContainer from "@/components/Base/Container.vue";
  import { Button } from "@/components/ui/button";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import {
    classifyTransferCandidate,
    editableOperationFields,
    isOperationOnOldBasis,
    localCreateSummary,
    operationCompareRows,
    operationLocalValues,
    operationRecordName,
    readWriteBasis,
    type OfflineCollectionState,
    type OfflineCompareRow,
    type OfflineLocalView,
    type OfflineTransferCandidate,
    type OfflineWriteSnapshot,
    type StoredOfflineOperation,
  } from "~~/lib/offline";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t } = useI18n();
  const route = useRoute();
  const offline = useOfflineMode();

  const loading = ref(true);
  const collectionId = ref("");
  const collectionName = ref("");
  const state = shallowRef<OfflineCollectionState | null>(null);
  const view = shallowRef<OfflineLocalView | null>(null);
  const busyCommand = ref<string | null>(null);
  const transferring = ref(false);
  const selectedTransfer = ref<string[]>([]);
  const reconciledTransfer = ref<string[]>([]);
  const edits = reactive<Record<string, Record<string, unknown>>>({});

  useHead({ title: () => t("offline.queue.review.title") });

  let unsubscribe: (() => void) | null = null;
  let subscribedClient: ReturnType<typeof offline.getClient> | null = null;

  const snapshot = computed(() => view.value?.confirmedSnapshot ?? null);
  const basis = computed(() => {
    const current = snapshot.value;
    return current ? readWriteBasis(current) : null;
  });

  const oldBasisOperations = computed(() => {
    const current = view.value;
    if (!current || !current.visible || !current.writePrepared || !basis.value) {
      return [];
    }
    return current.operations.filter(
      operation => operation.status !== "accepted" && isOperationOnOldBasis(operation, basis.value!)
    );
  });

  const oldBasisIds = computed(() => new Set(oldBasisOperations.value.map(operation => operation.commandId)));

  const transferCandidates = computed<OfflineTransferCandidate[]>(() => {
    const currentSnapshot = snapshot.value as unknown as OfflineWriteSnapshot | null;
    if (!currentSnapshot || !view.value?.writePrepared) {
      return [];
    }
    return oldBasisOperations.value.map(operation => classifyTransferCandidate(operation, currentSnapshot));
  });

  const problemOperations = computed(() => {
    const current = view.value;
    if (!current) return [];
    return current.operations.filter(
      operation =>
        (operation.status === "conflict" || operation.status === "requires_review") &&
        !oldBasisIds.value.has(operation.commandId)
    );
  });

  const otherOperations = computed(() => {
    const current = view.value;
    if (!current) return [];
    return current.operations.filter(
      operation =>
        (operation.status === "pending" || operation.status === "paused") && !oldBasisIds.value.has(operation.commandId)
    );
  });

  const membershipNeedsFreshSnapshot = computed(() => {
    const ops = view.value?.operations ?? [];
    return (
      !oldBasisOperations.value.length &&
      !view.value?.writePrepared &&
      ops.some(
        operation =>
          operation.status !== "accepted" &&
          (operation.lastError?.code === "membership_changed" || operation.result?.status === "membership_changed")
      )
    );
  });

  const selectedTransferCount = computed(
    () =>
      selectedTransfer.value.filter(id => {
        const candidate = transferCandidates.value.find(entry => entry.operation.commandId === id);
        if (!candidate?.eligible) return false;
        return !candidate.uncertainCreation || reconciledTransfer.value.includes(id);
      }).length
  );

  function translate(key: string, fallback: string): string {
    const translated = t(key);
    return translated === key ? fallback : translated;
  }

  function operationTypeLabel(operation: StoredOfflineOperation): string {
    const key = operation.type
      .replaceAll(".", "_")
      .replace(/([a-z])([A-Z])/g, "$1_$2")
      .toLowerCase();
    return translate(`offline.queue.operation_types.${key}`, t("offline.queue.operation_types.unknown"));
  }

  function fieldLabel(field: string): string {
    return translate(`offline.queue.fields.${field}`, field);
  }

  function formatValue(value: unknown): string {
    if (value === undefined) return t("offline.queue.review.empty_value");
    if (value === null) return t("offline.queue.review.empty_value");
    if (typeof value === "boolean") {
      return value ? t("offline.queue.review.yes") : t("offline.queue.review.no");
    }
    if (typeof value === "string") return value.length > 0 ? value : t("offline.queue.review.empty_value");
    if (typeof value === "number") return String(value);
    if (Array.isArray(value)) {
      if (value.length === 0) return t("offline.queue.review.empty_value");
      return value.map(entry => (typeof entry === "object" ? JSON.stringify(entry) : String(entry))).join(", ");
    }
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }

  function reasonText(operation: StoredOfflineOperation): string {
    const raw = operation.lastError?.code ?? operation.result?.code ?? operation.result?.status ?? "unknown";
    return translate(`offline.queue.reasons.${raw}`, t("offline.queue.reasons.unknown"));
  }

  function transferReasonText(reason: string | null): string {
    if (!reason) return "";
    return translate(
      `offline.queue.review.transfer_reason.${reason}`,
      t("offline.queue.review.transfer_reason.unsupported")
    );
  }

  function candidateState(candidate: OfflineTransferCandidate): "eligible" | "uncertain" | "excluded" {
    if (!candidate.eligible) return "excluded";
    return candidate.uncertainCreation ? "uncertain" : "eligible";
  }

  function canSelectCandidate(candidate: OfflineTransferCandidate): boolean {
    if (!candidate.eligible) return false;
    return !candidate.uncertainCreation || reconciledTransfer.value.includes(candidate.operation.commandId);
  }

  function isSelectedTransfer(commandId: string): boolean {
    return selectedTransfer.value.includes(commandId);
  }

  function toggleTransfer(commandId: string, checked: boolean): void {
    if (checked) {
      if (!selectedTransfer.value.includes(commandId)) {
        selectedTransfer.value = [...selectedTransfer.value, commandId];
      }
    } else {
      selectedTransfer.value = selectedTransfer.value.filter(id => id !== commandId);
    }
  }

  function toggleReconciled(candidate: OfflineTransferCandidate): void {
    const commandId = candidate.operation.commandId;
    if (reconciledTransfer.value.includes(commandId)) {
      reconciledTransfer.value = reconciledTransfer.value.filter(id => id !== commandId);
      selectedTransfer.value = selectedTransfer.value.filter(id => id !== commandId);
    } else {
      reconciledTransfer.value = [...reconciledTransfer.value, commandId];
    }
  }

  function compareRows(operation: StoredOfflineOperation): OfflineCompareRow[] {
    return operationCompareRows(operation, snapshot.value);
  }

  function localSummary(operation: StoredOfflineOperation): Array<{ field: string; value: unknown }> {
    return localCreateSummary(operation).fields;
  }

  function editableFields(operation: StoredOfflineOperation): string[] {
    return editableOperationFields(operation);
  }

  function syncEdits(): void {
    const current = view.value;
    if (!current) return;
    for (const operation of current.operations) {
      if (!edits[operation.commandId]) {
        edits[operation.commandId] = {};
      }
      const values = operationLocalValues(operation);
      for (const field of editableOperationFields(operation)) {
        if (!(field in edits[operation.commandId]!)) {
          edits[operation.commandId]![field] = values[field] ?? "";
        }
      }
    }
  }

  function editInputType(operation: StoredOfflineOperation, field: string): string {
    const value = operationLocalValues(operation)[field];
    if (typeof value === "number") return "number";
    if (typeof value === "boolean") return "checkbox";
    return "text";
  }

  function updateEdit(operation: StoredOfflineOperation, field: string, event: Event): void {
    const target = event.target as HTMLInputElement;
    if (!edits[operation.commandId]) edits[operation.commandId] = {};
    edits[operation.commandId]![field] = editInputType(operation, field) === "checkbox" ? target.checked : target.value;
  }

  function editValue(operation: StoredOfflineOperation, field: string): string | number {
    const value = edits[operation.commandId]?.[field];
    if (typeof value === "boolean") return value ? "true" : "";
    if (value === undefined || value === null) return "";
    return typeof value === "number" ? value : String(value);
  }

  function isEditChecked(operation: StoredOfflineOperation, field: string): boolean {
    return Boolean(edits[operation.commandId]?.[field]);
  }

  async function refresh(): Promise<void> {
    const current = offline.getClient();
    if (!current) {
      loading.value = false;
      return;
    }
    let ids = await current.listSavedCollectionIds().catch(() => [] as string[]);
    if (!collectionId.value) {
      const queryCollection = typeof route.query.collection === "string" ? route.query.collection : "";
      if (queryCollection) {
        collectionId.value = queryCollection;
      } else {
        for (const id of ids) {
          const localView = await current.getLocalView(id).catch(() => null);
          if (
            localView?.operations.some(
              operation => operation.status === "conflict" || operation.status === "requires_review"
            )
          ) {
            collectionId.value = id;
            break;
          }
        }
        if (!collectionId.value) {
          ids = await current.listSavedCollectionIds().catch(() => []);
          collectionId.value = ids[0] ?? "";
        }
      }
    }
    if (!collectionId.value) {
      loading.value = false;
      return;
    }
    const [nextState, nextView] = await Promise.all([
      current.getState(collectionId.value).catch(() => null),
      current.getLocalView(collectionId.value).catch(() => null),
    ]);
    state.value = nextState;
    view.value = nextView;
    collectionName.value = nextView?.snapshot?.collection.name || t("offline.settings.unknown_collection");
    syncEdits();
    loading.value = false;
  }

  function attachSubscription(): void {
    const current = offline.getClient();
    if (subscribedClient === current) return;
    unsubscribe?.();
    unsubscribe = null;
    subscribedClient = current;
    if (current) {
      unsubscribe = current.subscribe(id => {
        if (!collectionId.value || id === collectionId.value) {
          void refresh();
        }
      });
    }
  }

  watch(
    () => offline.ready.value,
    ready => {
      if (!ready) return;
      attachSubscription();
      void refresh();
    }
  );

  watch(
    () => route.query.collection,
    value => {
      if (typeof value === "string" && value && value !== collectionId.value) {
        collectionId.value = value;
        void refresh();
      }
    }
  );

  onMounted(() => {
    if (offline.ready.value) {
      attachSubscription();
      void refresh();
    }
  });

  onUnmounted(() => {
    unsubscribe?.();
    unsubscribe = null;
  });

  async function refreshAfterAction(): Promise<void> {
    await refresh();
    await offline.refreshQueueSummary();
    await offline.refresh();
    selectedTransfer.value = selectedTransfer.value.filter(id =>
      oldBasisOperations.value.some(operation => operation.commandId === id)
    );
    reconciledTransfer.value = reconciledTransfer.value.filter(id =>
      oldBasisOperations.value.some(operation => operation.commandId === id)
    );
  }

  async function acceptServer(operation: StoredOfflineOperation): Promise<void> {
    const current = offline.getClient();
    if (!current || busyCommand.value) return;
    busyCommand.value = operation.commandId;
    try {
      const result = await current.acceptServerState(collectionId.value, operation.commandId);
      if (result.applied) {
        toast.success(t("offline.queue.review.accepted_server"));
      } else {
        toast.error(t("offline.queue.review.transfer_failed"));
      }
      await refreshAfterAction();
    } finally {
      busyCommand.value = null;
    }
  }

  async function discardOperation(operation: StoredOfflineOperation): Promise<void> {
    const current = offline.getClient();
    if (!current || busyCommand.value) return;
    busyCommand.value = operation.commandId;
    try {
      const result = await current.discardOperation(collectionId.value, operation.commandId);
      if (result.discarded) {
        toast.success(t("offline.queue.review.discarded"));
      } else {
        toast.error(t("offline.queue.review.transfer_failed"));
      }
      await refreshAfterAction();
    } finally {
      busyCommand.value = null;
    }
  }

  async function resubmit(operation: StoredOfflineOperation): Promise<void> {
    const current = offline.getClient();
    if (!current || busyCommand.value) return;
    const originalValues = operationLocalValues(operation);
    const values = edits[operation.commandId] ?? {};
    const payload: Record<string, unknown> = {};
    for (const field of editableOperationFields(operation)) {
      const raw = values[field];
      const original = originalValues[field];
      if (typeof original === "number") {
        const numeric = typeof raw === "number" ? raw : Number(raw);
        payload[field] = Number.isFinite(numeric) ? numeric : original;
      } else if (typeof original === "boolean") {
        payload[field] = Boolean(raw);
      } else {
        payload[field] = raw ?? "";
      }
    }
    busyCommand.value = operation.commandId;
    try {
      const result = await current.resubmitOperation(collectionId.value, operation.commandId, payload);
      if (result.saved) {
        toast.success(t("offline.queue.review.resubmitted"));
      } else {
        const reason = result.reason ?? "unknown";
        toast.error(translate(`offline.queue.reasons.${reason}`, t("offline.queue.reasons.unknown")));
      }
      await refreshAfterAction();
    } finally {
      busyCommand.value = null;
    }
  }

  async function applyTransfer(): Promise<void> {
    const current = offline.getClient();
    if (!current || transferring.value) return;
    const ids = selectedTransfer.value.filter(id =>
      transferCandidates.value.some(candidate => candidate.operation.commandId === id && candidate.eligible)
    );
    if (ids.length === 0) return;
    transferring.value = true;
    try {
      const result = await current.transferOperations(collectionId.value, ids, [...reconciledTransfer.value]);
      if (result.transferred.length > 0) {
        toast.success(t("offline.queue.review.transfer_done", { count: result.transferred.length }));
      }
      if (result.failures.length > 0) {
        toast.error(t("offline.queue.review.transfer_failed"));
      }
      selectedTransfer.value = [];
      await refreshAfterAction();
    } finally {
      transferring.value = false;
    }
  }
</script>

<template>
  <BaseContainer class="offline-shell flex max-w-5xl flex-col gap-4 pb-12 sm:gap-5">
    <Title>{{ t("offline.queue.review.title") }}</Title>

    <header class="flex flex-col gap-3 px-1 pt-1">
      <NuxtLink
        to="/offline"
        data-testid="offline-review-back"
        class="inline-flex w-fit items-center gap-1.5 text-sm font-semibold text-[color:var(--offline-muted)] underline-offset-4 hover:underline"
      >
        <MdiArrowLeft class="size-4" aria-hidden="true" />
        {{ t("offline.queue.review.back") }}
      </NuxtLink>
      <div class="min-w-0">
        <h1 class="offline-display text-2xl font-bold leading-tight text-[color:var(--offline-text)] sm:text-[2rem]">
          {{ t("offline.queue.review.title") }}
        </h1>
        <p class="mt-1.5 max-w-2xl text-sm leading-relaxed text-[color:var(--offline-muted)]">
          {{ t("offline.queue.review.subtitle") }}
        </p>
        <p v-if="collectionName" class="mt-1 text-sm font-semibold text-[color:var(--offline-text)]">
          {{ t("offline.queue.scope_collection", { name: collectionName }) }}
        </p>
      </div>
    </header>

    <div v-if="loading" class="offline-tile flex items-center gap-2 p-4 text-sm text-[color:var(--offline-muted)]">
      <MdiLoading class="size-4 animate-spin" aria-hidden="true" />
      {{ t("offline.queue.review.loading") }}
    </div>

    <div
      v-else-if="!collectionId || !view"
      class="offline-tile p-5 text-sm text-[color:var(--offline-muted)]"
      data-testid="offline-review-no-collection"
    >
      {{ t("offline.queue.review.no_collection") }}
    </div>

    <div
      v-else-if="state && state.visibility === 'hidden'"
      class="offline-callout flex items-start gap-2 p-4 text-sm"
      data-testid="offline-review-hidden"
    >
      <MdiShieldAlertOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>{{ t("offline.queue.review.hidden_copy") }}</span>
    </div>

    <template v-else>
      <section
        v-if="transferCandidates.length > 0 || membershipNeedsFreshSnapshot"
        class="offline-card overflow-hidden"
        data-testid="offline-transfer-panel"
      >
        <header
          class="flex flex-col gap-2 border-b border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] p-4 sm:flex-row sm:items-start sm:justify-between sm:p-5"
        >
          <div class="flex min-w-0 items-start gap-3">
            <span
              class="grid size-10 shrink-0 place-items-center rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] text-[color:var(--offline-info)]"
            >
              <MdiSwapHorizontal class="size-5" aria-hidden="true" />
            </span>
            <div class="min-w-0">
              <h2 class="offline-display text-lg font-semibold leading-tight">
                {{ t("offline.queue.review.transfer_title") }}
              </h2>
              <p class="mt-1 max-w-2xl text-xs leading-relaxed text-[color:var(--offline-muted)] sm:text-sm">
                {{ t("offline.queue.review.transfer_body") }}
              </p>
            </div>
          </div>
        </header>

        <div class="space-y-4 p-4 sm:p-5">
          <div
            v-if="membershipNeedsFreshSnapshot"
            class="offline-callout offline-callout-info flex items-start gap-2 p-3 text-sm"
            data-testid="offline-transfer-needs-snapshot"
          >
            <MdiAlertCircleOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>{{ t("offline.queue.review.need_write_snapshot") }}</span>
          </div>

          <p
            v-else-if="transferCandidates.every(candidate => !candidate.eligible)"
            class="text-sm text-[color:var(--offline-muted)]"
            data-testid="offline-transfer-none"
          >
            {{ t("offline.queue.review.transfer_none") }}
          </p>

          <div v-if="transferCandidates.length > 0" class="space-y-3">
            <article
              v-for="candidate in transferCandidates"
              :key="candidate.operation.commandId"
              class="offline-review-card p-4"
              :data-testid="`offline-transfer-${candidate.operation.commandId}`"
              :data-state="candidateState(candidate)"
            >
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="flex flex-wrap items-center gap-2">
                    <h3 class="offline-display text-base font-semibold">
                      {{ operationTypeLabel(candidate.operation) }}
                    </h3>
                    <span
                      class="offline-chip"
                      :style="
                        candidateState(candidate) === 'eligible'
                          ? {
                              color: 'var(--offline-ok)',
                              backgroundColor: 'var(--offline-ok-bg)',
                              borderColor: 'var(--offline-ok)',
                            }
                          : candidateState(candidate) === 'uncertain'
                            ? {
                                color: 'var(--offline-warn)',
                                backgroundColor: 'var(--offline-warn-bg)',
                                borderColor: 'var(--offline-warn)',
                              }
                            : {
                                color: 'var(--offline-muted)',
                                backgroundColor: 'var(--offline-canvas)',
                                borderColor: 'var(--offline-line)',
                              }
                      "
                    >
                      {{
                        candidateState(candidate) === "eligible"
                          ? t("offline.queue.review.transfer_eligible")
                          : candidateState(candidate) === "uncertain"
                            ? t("offline.queue.review.transfer_uncertain")
                            : t("offline.queue.review.transfer_excluded")
                      }}
                    </span>
                  </div>
                  <p class="mt-1 text-sm text-[color:var(--offline-text)]">
                    {{ operationRecordName(candidate.operation, snapshot as unknown as OfflineWriteSnapshot) }}
                  </p>
                  <p class="mt-0.5 text-xs text-[color:var(--offline-muted)]">
                    {{ t("offline.queue.operation_id", { id: candidate.operation.commandId.slice(0, 8) }) }}
                  </p>
                </div>

                <label
                  v-if="candidate.eligible"
                  class="inline-flex cursor-pointer items-center gap-2 text-sm font-semibold"
                  :class="{ 'cursor-not-allowed opacity-60': !canSelectCandidate(candidate) }"
                >
                  <input
                    type="checkbox"
                    class="size-4 accent-[var(--offline-action)]"
                    :data-testid="`transfer-select-${candidate.operation.commandId}`"
                    :checked="isSelectedTransfer(candidate.operation.commandId)"
                    :disabled="!canSelectCandidate(candidate)"
                    @change="toggleTransfer(candidate.operation.commandId, ($event.target as HTMLInputElement).checked)"
                  />
                  {{ t("offline.queue.review.transfer_select") }}
                </label>
              </div>

              <p v-if="!candidate.eligible" class="mt-3 text-sm text-[color:var(--offline-muted)]">
                {{ transferReasonText(candidate.reason) }}
              </p>

              <div
                v-if="!candidate.eligible && candidate.reason === 'record_exists'"
                class="offline-callout offline-callout-info mt-3 flex items-start gap-2 p-3 text-sm"
              >
                <MdiAlertCircleOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span>{{ t("offline.queue.review.transfer_uncertain_server") }}</span>
              </div>

              <div
                v-if="candidate.uncertainCreation"
                class="offline-callout offline-callout-info mt-3 space-y-2 p-3 text-sm"
                :data-testid="`transfer-uncertain-${candidate.operation.commandId}`"
              >
                <div class="flex items-start gap-2">
                  <MdiAlertCircleOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                  <div class="min-w-0">
                    <p class="font-semibold">{{ t("offline.queue.review.uncertain_create_title") }}</p>
                    <p class="mt-0.5 text-xs leading-relaxed">
                      {{ t("offline.queue.review.uncertain_create_body") }}
                    </p>
                  </div>
                </div>
                <dl v-if="localSummary(candidate.operation).length > 0" class="grid gap-1 text-xs">
                  <div
                    v-for="item in localSummary(candidate.operation)"
                    :key="item.field"
                    class="flex flex-wrap gap-x-2"
                  >
                    <dt class="font-semibold">{{ fieldLabel(item.field) }}:</dt>
                    <dd class="min-w-0 break-words">{{ formatValue(item.value) }}</dd>
                  </div>
                </dl>
                <p class="text-xs leading-relaxed">{{ t("offline.queue.review.transfer_reconciliation_note") }}</p>
                <div v-if="candidate.eligible" class="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    class="h-9 border-current bg-transparent"
                    :data-testid="`transfer-reconcile-${candidate.operation.commandId}`"
                    @click="toggleReconciled(candidate)"
                  >
                    <MdiCheckCircleOutline
                      v-if="reconciledTransfer.includes(candidate.operation.commandId)"
                      class="mr-1 size-4"
                    />
                    {{
                      reconciledTransfer.includes(candidate.operation.commandId)
                        ? t("offline.queue.review.transfer_uncertain_done")
                        : t("offline.queue.review.transfer_uncertain_action")
                    }}
                  </Button>
                </div>
              </div>

              <div class="mt-3 flex flex-wrap gap-2 border-t border-[color:var(--offline-line)] pt-3">
                <Button
                  size="sm"
                  variant="outline"
                  class="h-9 border-[color:var(--offline-line)]"
                  :disabled="busyCommand === candidate.operation.commandId"
                  :data-testid="`transfer-accept-server-${candidate.operation.commandId}`"
                  @click="acceptServer(candidate.operation)"
                >
                  {{ t("offline.queue.review.accept_server") }}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  class="h-9 border-[color:var(--offline-line)] text-[color:var(--offline-danger)]"
                  :disabled="busyCommand === candidate.operation.commandId"
                  :data-testid="`transfer-discard-${candidate.operation.commandId}`"
                  @click="discardOperation(candidate.operation)"
                >
                  {{ t("offline.queue.review.discard_local") }}
                </Button>
              </div>
            </article>
          </div>

          <div
            v-if="transferCandidates.some(candidate => candidate.eligible)"
            class="flex flex-wrap items-center justify-between gap-3 border-t border-[color:var(--offline-line)] pt-4"
          >
            <p class="text-xs text-[color:var(--offline-muted)]">
              {{ t("offline.queue.review.transfer_eligible") }}: {{ selectedTransferCount }}
            </p>
            <Button
              data-testid="transfer-apply"
              :disabled="selectedTransferCount === 0 || transferring"
              @click="applyTransfer"
            >
              <MdiLoading v-if="transferring" class="mr-1 size-4 animate-spin" />
              {{ t("offline.queue.review.transfer_apply", { count: selectedTransferCount }) }}
            </Button>
          </div>
        </div>
      </section>

      <section v-if="problemOperations.length > 0" class="space-y-3" data-testid="offline-problem-list">
        <h2 class="offline-display px-1 text-lg font-semibold">
          {{ t("offline.queue.problems_title", { count: problemOperations.length }) }}
        </h2>

        <article
          v-for="operation in problemOperations"
          :key="operation.commandId"
          class="offline-review-card overflow-hidden"
          :data-status="operation.status"
          :data-testid="`offline-problem-${operation.commandId}`"
        >
          <header
            class="flex flex-col gap-2 border-b border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] p-4 sm:flex-row sm:items-start sm:justify-between"
          >
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <h3 class="offline-display text-base font-semibold">{{ operationTypeLabel(operation) }}</h3>
                <span
                  class="offline-queue-stamp"
                  :style="
                    operation.status === 'conflict'
                      ? { color: 'var(--offline-danger)' }
                      : { color: 'var(--offline-info)' }
                  "
                  :data-testid="`offline-problem-status-${operation.commandId}`"
                >
                  {{ t(`offline.queue.states.${operation.status}`) }}
                </span>
              </div>
              <p class="mt-1 text-sm font-medium">
                {{ operationRecordName(operation, snapshot as unknown as OfflineWriteSnapshot) }}
              </p>
              <p class="mt-0.5 text-xs text-[color:var(--offline-muted)]">
                {{ t("offline.queue.operation_id", { id: operation.commandId }) }}
              </p>
            </div>
            <div class="max-w-md text-sm sm:text-right">
              <p class="font-medium">{{ reasonText(operation) }}</p>
              <p class="mt-0.5 text-xs text-[color:var(--offline-muted)]">
                {{
                  t("offline.queue.review.conflict_code", {
                    code: operation.lastError?.code ?? operation.result?.code ?? operation.result?.status ?? "unknown",
                  })
                }}
              </p>
            </div>
          </header>

          <div class="space-y-4 p-4">
            <div v-if="compareRows(operation).length > 0" :data-testid="`compare-${operation.commandId}`">
              <p class="mb-2 text-xs font-semibold text-[color:var(--offline-muted)]">
                {{ t("offline.queue.review.compare_title") }}
              </p>
              <div class="offline-tile p-3">
                <div
                  v-for="row in compareRows(operation)"
                  :key="row.field"
                  class="offline-compare-row"
                  :data-field="row.field"
                  :data-testid="`compare-row-${operation.commandId}-${row.field}`"
                >
                  <p class="offline-compare-field">{{ fieldLabel(row.field) }}</p>
                  <div class="offline-compare-value" data-side="local">
                    <span>{{ t("offline.queue.review.local") }}</span>
                    <p class="break-words">{{ formatValue(row.local) }}</p>
                  </div>
                  <div class="offline-compare-value" data-side="server">
                    <span>{{ t("offline.queue.review.server") }}</span>
                    <p class="break-words">{{ formatValue(row.server) }}</p>
                  </div>
                </div>
              </div>
            </div>

            <div
              v-else-if="localSummary(operation).length > 0"
              class="offline-tile p-3"
              :data-testid="`local-record-${operation.commandId}`"
            >
              <p class="mb-2 text-xs font-semibold text-[color:var(--offline-muted)]">
                {{ t("offline.queue.review.local_record") }}
              </p>
              <dl class="grid gap-1 text-sm">
                <div v-for="item in localSummary(operation)" :key="item.field" class="flex flex-wrap gap-x-2">
                  <dt class="font-semibold">{{ fieldLabel(item.field) }}:</dt>
                  <dd class="min-w-0 break-words">{{ formatValue(item.value) }}</dd>
                </div>
              </dl>
            </div>

            <div
              v-if="operation.status === 'requires_review' && operation.result?.status === 'outcome_unknown'"
              class="offline-callout offline-callout-info flex items-start gap-2 p-3 text-sm"
              :data-testid="`uncertain-outcome-${operation.commandId}`"
            >
              <MdiAlertCircleOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <div class="min-w-0">
                <p class="font-semibold">{{ t("offline.queue.review.uncertain_create_title") }}</p>
                <p class="mt-0.5 text-xs leading-relaxed">
                  {{ t("offline.queue.review.uncertain_create_body") }}
                </p>
              </div>
            </div>

            <div
              v-if="editableFields(operation).length > 0"
              class="offline-tile space-y-3 p-3"
              :data-testid="`edit-form-${operation.commandId}`"
            >
              <div class="flex items-center gap-2 text-xs font-semibold text-[color:var(--offline-muted)]">
                <MdiPencilOutline class="size-4 shrink-0" aria-hidden="true" />
                {{ t("offline.queue.review.fix_local") }}
              </div>
              <div class="grid gap-2 sm:grid-cols-2">
                <label
                  v-for="field in editableFields(operation)"
                  :key="field"
                  class="flex flex-col gap-1 text-xs font-medium"
                >
                  <span>{{ fieldLabel(field) }}</span>
                  <input
                    v-if="editInputType(operation, field) === 'checkbox'"
                    type="checkbox"
                    class="size-5 accent-[var(--offline-action)]"
                    :data-testid="`offline-edit-${operation.commandId}-${field}`"
                    :checked="isEditChecked(operation, field)"
                    @change="updateEdit(operation, field, $event)"
                  />
                  <input
                    v-else
                    :type="editInputType(operation, field)"
                    class="h-10 w-full rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] px-3 text-sm text-[color:var(--offline-text)] outline-none focus-visible:border-[color:var(--offline-action)] focus-visible:outline-none"
                    :aria-label="t('offline.queue.review.edit_label', { field: fieldLabel(field) })"
                    :data-testid="`offline-edit-${operation.commandId}-${field}`"
                    :value="editValue(operation, field)"
                    @input="updateEdit(operation, field, $event)"
                  />
                </label>
              </div>
            </div>

            <div class="flex flex-wrap gap-2">
              <Button
                size="sm"
                variant="outline"
                class="h-9 border-[color:var(--offline-line)]"
                :disabled="busyCommand === operation.commandId"
                :data-testid="`accept-server-${operation.commandId}`"
                @click="acceptServer(operation)"
              >
                {{ t("offline.queue.review.accept_server") }}
              </Button>
              <Button
                v-if="editableFields(operation).length > 0"
                size="sm"
                class="h-9"
                :disabled="busyCommand === operation.commandId"
                :data-testid="`resubmit-${operation.commandId}`"
                @click="resubmit(operation)"
              >
                {{ t("offline.queue.review.send_new") }}
              </Button>
              <Button
                size="sm"
                variant="outline"
                class="h-9 border-[color:var(--offline-line)] text-[color:var(--offline-danger)]"
                :disabled="busyCommand === operation.commandId"
                :data-testid="`discard-operation-${operation.commandId}`"
                @click="discardOperation(operation)"
              >
                {{ t("offline.queue.review.discard_local") }}
              </Button>
            </div>
          </div>
        </article>
      </section>

      <section
        v-if="problemOperations.length === 0"
        class="offline-tile p-5 text-sm text-[color:var(--offline-muted)]"
        data-testid="offline-problems-empty"
      >
        {{ t("offline.queue.review.empty") }}
      </section>

      <section v-if="otherOperations.length > 0" class="space-y-2" data-testid="offline-other-operations">
        <h2 class="offline-display px-1 text-lg font-semibold">
          {{ t("offline.queue.other_title", { count: otherOperations.length }) }}
        </h2>
        <div class="offline-card divide-y divide-[color:var(--offline-line)] overflow-hidden">
          <div
            v-for="operation in otherOperations"
            :key="operation.commandId"
            class="flex flex-wrap items-center gap-2 p-4"
            :data-testid="`offline-other-${operation.commandId}`"
          >
            <div class="min-w-0 flex-1">
              <p class="text-sm font-semibold">{{ operationTypeLabel(operation) }}</p>
              <p class="text-xs text-[color:var(--offline-muted)]">
                {{ operationRecordName(operation, snapshot as unknown as OfflineWriteSnapshot) }}
              </p>
            </div>
            <span class="offline-chip">
              <span class="size-1.5 rounded-full bg-current" aria-hidden="true"></span>
              {{ t(`offline.queue.states.${operation.status}`) }}
            </span>
          </div>
        </div>
      </section>
    </template>
  </BaseContainer>
</template>
