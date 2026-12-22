<script setup lang="ts">
  import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import MdiCloudCheckOutline from "~icons/mdi/cloud-check-outline";
  import MdiCloudSyncOutline from "~icons/mdi/cloud-sync-outline";
  import MdiCheckCircleOutline from "~icons/mdi/check-circle-outline";
  import MdiRefresh from "~icons/mdi/refresh";
  import MdiDelete from "~icons/mdi/delete";
  import MdiPaperclip from "~icons/mdi/paperclip";
  import MdiPackageVariantClosed from "~icons/mdi/package-variant-closed";
  import MdiProgressClock from "~icons/mdi/progress-clock";
  import MdiShieldAlertOutline from "~icons/mdi/shield-alert-outline";
  import MdiHarddisk from "~icons/mdi/harddisk";
  import MdiEyeOffOutline from "~icons/mdi/eye-off-outline";
  import MdiChevronRight from "~icons/mdi/chevron-right";
  import MdiLoading from "~icons/mdi/loading";
  import BaseContainer from "@/components/Base/Container.vue";
  import { Button } from "@/components/ui/button";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import {
    checkOfflineColdStartReadiness,
    type OfflineColdStartState,
    type OfflineCollectionState,
    type OfflineSnapshotV1,
    type OfflineSyncClient,
  } from "~~/lib/offline";
  import { fmtDate } from "~/composables/use-formatters";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t } = useI18n();
  const offline = useOfflineMode();
  const { collections, load: loadCollections } = useCollections();

  useHead({ title: () => t("offline.settings.title") });

  const savedIds = ref<string[]>([]);
  const states = reactive<Record<string, OfflineCollectionState | null>>({});
  const snapshots = reactive<Record<string, OfflineSnapshotV1 | null>>({});
  const busy = reactive<Record<string, boolean>>({});
  const storageEstimate = ref<{ usage: number; quota: number } | null>(null);
  const loading = ref(true);
  const coldStartState = ref<OfflineColdStartState>("pending");

  let unsubscribe: (() => void) | null = null;
  let subscribedClient: OfflineSyncClient | null = null;
  let coldStartTimer: ReturnType<typeof setInterval> | undefined;

  type CollectionEntry = { id: string; name: string; fromServer: boolean };

  const entries = computed<CollectionEntry[]>(() => {
    const result = new Map<string, CollectionEntry>();
    for (const collection of collections.value) {
      result.set(collection.id, { id: collection.id, name: collection.name, fromServer: true });
    }
    for (const id of savedIds.value) {
      if (result.has(id)) continue;
      const snapshot = snapshots[id];
      result.set(id, {
        id,
        name: snapshot?.collection.name || t("offline.settings.unknown_collection"),
        fromServer: false,
      });
    }
    return [...result.values()];
  });

  function formatBytes(bytes: number): string {
    if (!bytes) return "0 B";
    const units = ["B", "KB", "MB", "GB", "TB"];
    let value = bytes;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
      value /= 1024;
      unit += 1;
    }
    return `${new Intl.NumberFormat(getLocaleCode(), { maximumFractionDigits: unit === 0 ? 0 : 1 }).format(value)} ${units[unit]}`;
  }

  function stateFor(id: string): OfflineCollectionState | null {
    return states[id] ?? null;
  }

  function isSaved(id: string): boolean {
    const state = stateFor(id);
    if (state) return state.saved;
    return savedIds.value.includes(id);
  }

  function statusText(state: OfflineCollectionState | null): string {
    if (!state || !state.saved) return "";
    if (state.visibility === "hidden") return t("offline.settings.status_hidden");
    if (state.filesSyncing || state.syncing) return t("offline.status.syncing");
    if (state.accessStatus === "confirmed" && state.status === "online") return t("offline.status.online");
    return t("offline.status.offline");
  }

  function statusStyle(state: OfflineCollectionState | null): Record<string, string> {
    if (!state || !state.saved) return {};
    if (state.visibility === "hidden" || state.accessStatus === "final_refusal") {
      return {
        color: "var(--offline-danger)",
        backgroundColor: "var(--offline-danger-bg)",
        borderColor: "var(--offline-danger)",
      };
    }
    if (state.filesSyncing || state.syncing) {
      return {
        color: "var(--offline-info)",
        backgroundColor: "var(--offline-info-bg)",
        borderColor: "var(--offline-info)",
      };
    }
    if (state.accessStatus === "confirmed" && state.status === "online") {
      return { color: "var(--offline-ok)", backgroundColor: "var(--offline-ok-bg)", borderColor: "var(--offline-ok)" };
    }
    return {
      color: "var(--offline-warn)",
      backgroundColor: "var(--offline-warn-bg)",
      borderColor: "var(--offline-warn)",
    };
  }

  const coldStartIcon = computed(() => {
    if (coldStartState.value === "ready") return MdiCheckCircleOutline;
    if (coldStartState.value === "pending" || coldStartState.value === "shell_missing") return MdiProgressClock;
    return MdiShieldAlertOutline;
  });
  const coldStartIconStyle = computed(() => {
    if (coldStartState.value === "ready") {
      return { color: "var(--offline-ok)", backgroundColor: "var(--offline-ok-bg)" };
    }
    if (coldStartState.value === "pending" || coldStartState.value === "shell_missing") {
      return { color: "var(--offline-warn)", backgroundColor: "var(--offline-warn-bg)" };
    }
    return { color: "var(--offline-danger)", backgroundColor: "var(--offline-danger-bg)" };
  });

  function hiddenText(state: OfflineCollectionState): string {
    switch (state.hiddenReason) {
      case "personal_data_consent_required":
        return t("offline.settings.hidden_consent_required");
      case "personal_data_consent_unavailable":
        return t("offline.settings.hidden_consent_unavailable");
      case "collection_suspended":
        return t("offline.settings.hidden_suspended");
      default:
        return t("offline.settings.hidden_unknown");
    }
  }

  function fileErrorText(state: OfflineCollectionState): string {
    switch (state.fileSyncError) {
      case "quota_exceeded":
        return t("offline.settings.error_quota");
      case "interrupted":
        return t("offline.settings.error_interrupted");
      case "file_unavailable":
        return t("offline.settings.error_file_unavailable");
      case "session_unverified":
        return t("offline.settings.error_session");
      case "temporary_refusal":
        return t("offline.settings.error_temporary");
      case "final_refusal":
        return t("offline.settings.error_final");
      case "invalid_request":
        return t("offline.settings.error_invalid");
      default:
        return "";
    }
  }

  function progressPercent(state: OfflineCollectionState): number {
    if (state.requiredBytes > 0) {
      return Math.min(100, Math.round((state.downloadedBytes / state.requiredBytes) * 100));
    }
    if (state.requiredFileCount > 0) {
      return Math.min(100, Math.round((state.committedFileCount / state.requiredFileCount) * 100));
    }
    return state.dataReady ? 100 : 0;
  }

  function fileCountFor(id: string): number {
    const snapshot = snapshots[id];
    if (!snapshot) return 0;
    let count = 0;
    for (const entity of snapshot.entities) {
      for (const attachment of entity.attachments) {
        if (attachment.kind === "original") count += 1;
      }
    }
    return count;
  }

  function client(): OfflineSyncClient | null {
    return offline.getClient();
  }

  async function refreshCollection(id: string): Promise<void> {
    const current = client();
    if (!current) return;
    try {
      const [state, snapshot] = await Promise.all([current.getState(id), current.getVisibleSnapshot(id)]);
      states[id] = state;
      snapshots[id] = snapshot;
    } catch {
      // Keep the last rendered state if storage is momentarily unavailable.
    }
  }

  async function refreshAll(): Promise<void> {
    const current = client();
    if (!current) return;
    const ids = await current.listSavedCollectionIds().catch(() => []);
    savedIds.value = ids;
    const allIds = new Set([...collections.value.map(collection => collection.id), ...ids]);
    await Promise.all([...allIds].map(id => refreshCollection(id)));
  }

  async function refreshStorageEstimate(): Promise<void> {
    try {
      if (navigator.storage?.estimate) {
        const estimate = await navigator.storage.estimate();
        if (typeof estimate.usage === "number" && typeof estimate.quota === "number") {
          storageEstimate.value = { usage: estimate.usage, quota: estimate.quota };
        }
      }
    } catch {
      storageEstimate.value = null;
    }
  }

  function stopColdStartWatch(): void {
    if (coldStartTimer) {
      clearInterval(coldStartTimer);
      coldStartTimer = undefined;
    }
  }

  async function refreshColdStartReadiness(): Promise<void> {
    const readiness = await checkOfflineColdStartReadiness();
    coldStartState.value = readiness.state;
    if (readiness.state !== "pending" && readiness.state !== "shell_missing") {
      stopColdStartWatch();
    }
  }

  async function startColdStartWatch(): Promise<void> {
    await refreshColdStartReadiness();
    if (!coldStartTimer && (coldStartState.value === "pending" || coldStartState.value === "shell_missing")) {
      coldStartTimer = setInterval(() => {
        void refreshColdStartReadiness();
      }, 1500);
    }
  }

  function attachSubscription(): void {
    const current = client();
    if (subscribedClient === current) return;
    unsubscribe?.();
    unsubscribe = null;
    subscribedClient = current;
    if (current) {
      unsubscribe = current.subscribe(id => {
        if (entries.value.some(entry => entry.id === id)) {
          void refreshCollection(id);
        }
      });
    }
  }

  watch(
    () => offline.ready.value,
    () => {
      attachSubscription();
      void refreshAll();
    }
  );

  onMounted(async () => {
    loading.value = true;
    try {
      await loadCollections();
      attachSubscription();
      await refreshAll();
      await refreshStorageEstimate();
      await startColdStartWatch();
    } finally {
      loading.value = false;
    }
  });

  onUnmounted(() => {
    stopColdStartWatch();
    unsubscribe?.();
    unsubscribe = null;
  });

  async function toggleCollectionSaved(entry: CollectionEntry): Promise<void> {
    const current = client();
    if (!current || busy[entry.id]) return;
    busy[entry.id] = true;
    try {
      if (isSaved(entry.id)) {
        await current.removeCollection(entry.id);
        toast.success(t("offline.settings.toast_removed"));
      } else {
        if (typeof navigator !== "undefined" && navigator.storage?.persist) {
          // Best effort: ask the browser to keep the copy out of eviction.
          void navigator.storage.persist().catch(() => false);
        }
        const outcome = await current.saveCollection(entry.id);
        if (outcome.kind === "confirmed") {
          toast.success(t("offline.settings.toast_saved"));
        } else if (outcome.kind === "temporary_refusal") {
          toast.error(t("offline.settings.error_temporary"));
        } else if (outcome.kind === "final_refusal") {
          toast.error(t("offline.settings.error_final"));
        } else if (outcome.kind === "session_unverified") {
          toast.error(t("offline.settings.error_session"));
        } else {
          toast.error(t("offline.settings.toast_failed_save"));
        }
      }
      await refreshAll();
      await offline.refresh();
    } finally {
      busy[entry.id] = false;
    }
  }

  async function refreshSavedCollection(collectionId: string): Promise<void> {
    const current = client();
    if (!current || busy[collectionId]) return;
    busy[collectionId] = true;
    try {
      await current.refreshCollection(collectionId);
      await refreshCollection(collectionId);
      await refreshStorageEstimate();
    } finally {
      busy[collectionId] = false;
    }
  }

  async function retryFiles(collectionId: string): Promise<void> {
    const current = client();
    if (!current) return;
    void current.syncFiles(collectionId);
    await refreshCollection(collectionId);
  }

  function cancelFiles(collectionId: string): void {
    client()?.cancelFileSync(collectionId);
  }
</script>

<template>
  <BaseContainer class="offline-shell flex max-w-5xl flex-col gap-4 pb-12 sm:gap-5">
    <Title>{{ t("offline.settings.title") }}</Title>

    <header class="flex flex-col gap-3 px-1 pt-1 sm:flex-row sm:items-end sm:justify-between">
      <div class="min-w-0">
        <h1 class="offline-display text-2xl font-bold leading-tight text-[color:var(--offline-text)] sm:text-[2rem]">
          {{ t("offline.settings.title") }}
        </h1>
        <p class="mt-1.5 max-w-2xl text-sm leading-relaxed text-[color:var(--offline-muted)]">
          {{ t("offline.settings.description") }}
        </p>
      </div>
      <div
        v-if="storageEstimate"
        class="offline-tile inline-flex w-fit max-w-full items-center gap-2 px-3 py-2 text-xs text-[color:var(--offline-muted)]"
        data-testid="offline-storage-estimate"
      >
        <MdiHarddisk class="size-4 shrink-0" aria-hidden="true" />
        <span class="truncate">
          {{
            t("offline.settings.storage_used", {
              used: formatBytes(storageEstimate.usage),
              quota: formatBytes(storageEstimate.quota),
            })
          }}
        </span>
      </div>
    </header>

    <div role="status" data-testid="offline-cold-start-readiness" :data-state="coldStartState">
      <details class="offline-card group overflow-hidden">
        <summary
          class="flex cursor-pointer list-none items-center gap-3 px-4 py-3.5 sm:px-5 [&::-webkit-details-marker]:hidden"
        >
          <span class="grid size-9 shrink-0 place-items-center rounded-xl" :style="coldStartIconStyle">
            <component :is="coldStartIcon" class="size-5" aria-hidden="true" />
          </span>
          <span class="offline-display min-w-0 flex-1 text-sm font-semibold sm:text-base">
            {{ t(`offline.cold_start.summary_${coldStartState}`) }}
          </span>
          <MdiChevronRight
            class="offline-details-chevron size-4 shrink-0 text-[color:var(--offline-muted)]"
            aria-hidden="true"
          />
        </summary>
        <p
          class="border-t border-[color:var(--offline-line)] px-4 py-3 text-sm leading-relaxed text-[color:var(--offline-muted)] sm:px-5"
        >
          {{ t(`offline.cold_start.${coldStartState}`) }}
        </p>
      </details>
    </div>

    <div v-if="loading" class="offline-tile flex items-center gap-2 p-4 text-sm text-[color:var(--offline-muted)]">
      <MdiLoading class="size-4 animate-spin" aria-hidden="true" />
      {{ t("global.loading") }}
    </div>

    <div
      v-else-if="entries.length === 0"
      class="offline-tile p-5 text-sm text-[color:var(--offline-muted)]"
      data-testid="offline-no-collections"
    >
      {{ t("offline.settings.no_collections") }}
    </div>

    <div
      v-for="entry in entries"
      :key="entry.id"
      :data-testid="`offline-collection-${entry.id}`"
      class="offline-card overflow-hidden"
    >
      <div
        class="flex flex-col gap-3 border-b border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] p-4 sm:flex-row sm:items-center sm:justify-between sm:px-5"
      >
        <div class="flex min-w-0 items-center gap-3">
          <span
            class="grid size-10 shrink-0 place-items-center rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] text-[color:var(--offline-muted)]"
          >
            <component
              :is="isSaved(entry.id) ? MdiPackageVariantClosed : MdiCloudDownloadOutline"
              class="size-5"
              aria-hidden="true"
            />
          </span>
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="offline-display truncate text-lg font-semibold leading-tight">{{ entry.name }}</h2>
              <span
                v-if="isSaved(entry.id)"
                class="offline-chip"
                :style="statusStyle(stateFor(entry.id))"
                data-testid="offline-collection-status"
              >
                <span class="size-1.5 rounded-full bg-current" aria-hidden="true" />
                {{ statusText(stateFor(entry.id)) }}
              </span>
            </div>
            <p class="mt-0.5 text-xs text-[color:var(--offline-muted)]">
              {{
                isSaved(entry.id)
                  ? t("offline.settings.collection_saved_hint")
                  : t("offline.settings.collection_unsaved_hint")
              }}
            </p>
          </div>
        </div>

        <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:shrink-0">
          <Button
            v-if="!isSaved(entry.id)"
            class="h-10 flex-1 sm:flex-none"
            :disabled="busy[entry.id]"
            data-testid="offline-save-collection"
            @click="toggleCollectionSaved(entry)"
          >
            <MdiLoading v-if="busy[entry.id]" class="mr-1 size-4 animate-spin" />
            <MdiCloudDownloadOutline v-else class="size-4" aria-hidden="true" />
            {{ t("offline.settings.save_offline") }}
          </Button>
          <template v-else>
            <Button
              size="sm"
              variant="outline"
              class="h-10 flex-1 border-[color:var(--offline-line)] sm:flex-none"
              :disabled="busy[entry.id]"
              data-testid="offline-refresh-collection"
              @click="refreshSavedCollection(entry.id)"
            >
              <MdiRefresh class="mr-1 size-4" />
              {{ t("offline.settings.refresh") }}
            </Button>
            <Button
              size="sm"
              variant="outline"
              class="h-10 flex-1 border-[color:var(--offline-line)] text-[color:var(--offline-danger)] sm:flex-none"
              :disabled="busy[entry.id]"
              data-testid="offline-remove-collection"
              @click="toggleCollectionSaved(entry)"
            >
              <MdiDelete class="mr-1 size-4" />
              {{ t("offline.settings.remove_copy") }}
            </Button>
          </template>
        </div>
      </div>

      <div v-if="isSaved(entry.id) && stateFor(entry.id)" class="space-y-5 p-4 sm:p-5">
        <div class="grid gap-3 sm:grid-cols-2">
          <div class="offline-tile p-4" data-testid="offline-readiness">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <p class="text-xs font-medium text-[color:var(--offline-muted)]">
                  {{ t("offline.settings.data_readiness") }}
                </p>
                <p class="offline-display mt-1 text-xl font-semibold leading-tight">
                  {{
                    stateFor(entry.id)?.dataReady
                      ? t("offline.settings.data_ready")
                      : t("offline.settings.data_not_ready")
                  }}
                </p>
              </div>
              <span
                class="grid size-9 shrink-0 place-items-center rounded-xl"
                :style="
                  stateFor(entry.id)?.dataReady
                    ? { color: 'var(--offline-ok)', backgroundColor: 'var(--offline-ok-bg)' }
                    : { color: 'var(--offline-warn)', backgroundColor: 'var(--offline-warn-bg)' }
                "
              >
                <MdiCloudCheckOutline v-if="stateFor(entry.id)?.dataReady" class="size-5" aria-hidden="true" />
                <MdiCloudSyncOutline v-else class="size-5" aria-hidden="true" />
              </span>
            </div>
            <div class="mt-3 space-y-0.5 text-xs text-[color:var(--offline-muted)]">
              <p v-if="stateFor(entry.id)?.capturedAt">
                {{ t("offline.settings.captured_at") }}:
                {{ fmtDate(stateFor(entry.id)!.capturedAt!, "short", "datetime") }}
              </p>
              <p v-if="stateFor(entry.id)?.confirmedAt">
                {{ t("offline.settings.confirmed_at") }}:
                {{ fmtDate(stateFor(entry.id)!.confirmedAt!, "short", "datetime") }}
              </p>
            </div>
          </div>

          <div class="offline-tile p-4" data-testid="offline-files-readiness">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <p class="text-xs font-medium text-[color:var(--offline-muted)]">
                  {{ t("offline.settings.files_readiness") }}
                </p>
                <p class="offline-display mt-1 text-xl font-semibold leading-tight">
                  {{
                    stateFor(entry.id)?.filesReady
                      ? t("offline.settings.files_ready")
                      : t("offline.settings.files_partial", {
                          committed: stateFor(entry.id)?.committedFileCount ?? 0,
                          required: stateFor(entry.id)?.requiredFileCount ?? 0,
                        })
                  }}
                </p>
              </div>
              <span
                class="grid size-9 shrink-0 place-items-center rounded-xl"
                :style="
                  stateFor(entry.id)?.filesReady
                    ? { color: 'var(--offline-ok)', backgroundColor: 'var(--offline-ok-bg)' }
                    : { color: 'var(--offline-info)', backgroundColor: 'var(--offline-info-bg)' }
                "
              >
                <MdiPackageVariantClosed v-if="stateFor(entry.id)?.filesReady" class="size-5" aria-hidden="true" />
                <MdiCloudDownloadOutline v-else class="size-5" aria-hidden="true" />
              </span>
            </div>
            <div class="offline-meter mt-3" aria-hidden="true">
              <div class="offline-meter__fill" :style="{ width: `${progressPercent(stateFor(entry.id)!)}%` }" />
            </div>
            <div
              class="mt-2 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-[color:var(--offline-muted)]"
            >
              <span>
                {{
                  t("offline.settings.bytes_progress", {
                    downloaded: formatBytes(stateFor(entry.id)?.downloadedBytes ?? 0),
                    required: formatBytes(stateFor(entry.id)?.requiredBytes ?? 0),
                  })
                }}
              </span>
              <span v-if="stateFor(entry.id)?.downloadingFileId" class="font-medium text-[color:var(--offline-info)]">
                {{ t("offline.settings.downloading_file") }}
              </span>
            </div>
          </div>
        </div>

        <div
          v-if="stateFor(entry.id)?.fileSyncError"
          class="offline-callout offline-callout-danger flex items-start gap-2 p-3 text-sm"
          role="alert"
          data-testid="offline-file-error"
        >
          <MdiShieldAlertOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>{{ fileErrorText(stateFor(entry.id)!) }}</span>
        </div>

        <div class="flex flex-wrap gap-2">
          <Button
            v-if="stateFor(entry.id)?.filesSyncing"
            size="sm"
            variant="outline"
            class="h-9 border-[color:var(--offline-line)]"
            data-testid="offline-cancel-files"
            @click="cancelFiles(entry.id)"
          >
            {{ t("offline.settings.cancel_files") }}
          </Button>
          <Button
            v-else-if="!stateFor(entry.id)?.filesReady && stateFor(entry.id)?.visibility === 'visible'"
            size="sm"
            variant="outline"
            class="h-9 border-[color:var(--offline-line)]"
            data-testid="offline-retry-files"
            @click="retryFiles(entry.id)"
          >
            {{ t("offline.settings.retry_files") }}
          </Button>
        </div>

        <div
          v-if="stateFor(entry.id)?.visibility === 'hidden'"
          class="offline-callout flex items-start gap-2 p-3 text-sm"
          role="status"
          data-testid="offline-hidden-copy"
        >
          <MdiEyeOffOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>{{ hiddenText(stateFor(entry.id)!) }}</span>
        </div>

        <template v-else-if="snapshots[entry.id]">
          <section class="offline-tile flex flex-col gap-4 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div class="flex min-w-0 items-start gap-3">
              <span
                class="grid size-10 shrink-0 place-items-center rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] text-[color:var(--offline-muted)]"
              >
                <MdiPaperclip class="size-5" aria-hidden="true" />
              </span>
              <div class="min-w-0">
                <h3 class="offline-display text-base font-semibold">{{ t("offline.settings.files_title") }}</h3>
                <p class="mt-1 text-xs leading-relaxed text-[color:var(--offline-muted)] sm:text-sm">
                  {{ t("offline.settings.files_summary", { count: fileCountFor(entry.id) }) }}
                </p>
              </div>
            </div>
            <Button as-child variant="outline" class="h-10 shrink-0 border-[color:var(--offline-line)]">
              <NuxtLink
                :to="{ path: '/offline/files', query: { collection: entry.id } }"
                data-testid="offline-open-files"
              >
                {{ t("offline.settings.open_files") }}
                <MdiChevronRight class="size-4" aria-hidden="true" />
              </NuxtLink>
            </Button>
          </section>
        </template>
      </div>
    </div>
  </BaseContainer>
</template>
