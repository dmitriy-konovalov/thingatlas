<template>
  <div
    v-if="visible"
    role="status"
    aria-live="polite"
    aria-atomic="true"
    data-testid="offline-status"
    :data-status="status ?? 'offline'"
    :data-queue="queueTone"
    class="offline-shell offline-status-rail shrink-0"
  >
    <NuxtLink
      to="/offline"
      class="mx-auto flex min-h-9 w-full max-w-7xl items-center gap-2 px-3 py-1.5 sm:px-6"
      :aria-label="$t('offline.status.open_settings')"
    >
      <span class="offline-status-state inline-flex shrink-0 items-center gap-2">
        <component
          :is="icon"
          class="size-4 shrink-0"
          :class="{ 'animate-spin [animation-direction:reverse]': status === 'syncing' }"
          aria-hidden="true"
        />
        <span class="offline-display text-sm font-semibold">{{ primaryLabel }}</span>
      </span>
      <span
        v-if="collectionName && status !== null"
        class="hidden min-w-0 truncate text-xs text-[color:var(--offline-muted)] sm:inline"
      >
        {{ collectionName }}
      </span>
      <span class="ml-auto flex min-w-0 items-center gap-2 pl-2 text-xs font-medium text-[color:var(--offline-muted)]">
        <span
          data-testid="offline-status-detail"
          class="truncate"
          :class="{ 'hidden sm:inline': outstanding > 0 && status !== null }"
        >
          {{ detail }}
        </span>
        <span
          v-if="outstanding > 0"
          data-testid="offline-status-queue"
          class="offline-status-queue-chip shrink-0"
          :data-tone="queueTone"
        >
          <MdiTrayArrowUp class="size-3.5 shrink-0" aria-hidden="true" />
          <span data-testid="offline-status-queue-remaining" class="whitespace-nowrap">
            {{ t("offline.status.queue_remaining", { count: outstanding }) }}
          </span>
          <template v-if="problemCount > 0">
            <span aria-hidden="true">·</span>
            <span data-testid="offline-status-queue-problems" class="whitespace-nowrap">
              {{ t("offline.status.queue_problems", { count: problemCount }) }}
            </span>
          </template>
        </span>
        <span
          class="size-1.5 shrink-0 -rotate-45 border-b-[1.5px] border-r-[1.5px] border-current opacity-70"
          aria-hidden="true"
        />
      </span>
    </NuxtLink>
  </div>
</template>

<script setup lang="ts">
  import { computed, onMounted } from "vue";
  import { useI18n } from "vue-i18n";
  import MdiAlertCircleOutline from "~icons/mdi/alert-circle-outline";
  import MdiCloudCheckOutline from "~icons/mdi/cloud-check-outline";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiSync from "~icons/mdi/sync";
  import MdiTrayArrowUp from "~icons/mdi/tray-arrow-up";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useCollections } from "~/composables/use-collections";
  import { fmtDate } from "~/composables/use-formatters";

  const { t } = useI18n();
  const offline = useOfflineMode();
  const { selectedCollection } = useCollections();

  const status = computed(() => offline.status.value);
  const queueSummary = computed(() => offline.queueSummary.value);
  const outstanding = computed(() => queueSummary.value?.totalOutstanding ?? 0);
  const problemCount = computed(() =>
    queueSummary.value ? queueSummary.value.conflict + queueSummary.value.requiresReview : 0
  );
  const pausedCount = computed(() => queueSummary.value?.paused ?? 0);
  const visible = computed(() => (offline.saved.value && status.value !== null) || outstanding.value > 0);
  const collectionName = computed(() => selectedCollection.value?.name ?? "");

  onMounted(() => {
    if (offline.ready.value) {
      void offline.refreshQueueSummary();
    }
  });

  const progress = computed(() => {
    const state = offline.state.value;
    if (!state) return 0;
    if (state.requiredBytes > 0) {
      return Math.min(100, Math.round((state.downloadedBytes / state.requiredBytes) * 100));
    }
    if (state.requiredFileCount > 0) {
      return Math.min(100, Math.round((state.committedFileCount / state.requiredFileCount) * 100));
    }
    return state.dataReady ? 100 : 0;
  });

  const offlineSavedAt = computed(() => {
    const state = offline.state.value;
    const date = state?.confirmedAt ?? state?.capturedAt;
    return date ? fmtDate(date, "short", "date") : "";
  });

  const detail = computed(() => {
    if (status.value === null) {
      return outstanding.value > 0 ? "" : t("offline.status.read_only");
    }
    if (status.value === "syncing") {
      if (offline.state.value?.filesSyncing) return `${progress.value}%`;
      return t("offline.status.checking");
    }
    if (status.value === "online") {
      const state = offline.state.value;
      if (state?.filesSyncing || state?.syncing) return t("offline.status.syncing");
      if (
        !state ||
        state.visibility !== "visible" ||
        Boolean(state.fileSyncError) ||
        (state.dataReady && !state.filesReady)
      ) {
        return t("offline.status.problems");
      }
      return t("offline.status.synced");
    }
    if (offlineSavedAt.value) return t("offline.status.offline_saved_at", { date: offlineSavedAt.value });
    return t("offline.status.read_only");
  });

  const primaryLabel = computed(() => {
    if (status.value !== null) {
      return t(`offline.status.${status.value}`);
    }
    return t("offline.status.queue");
  });

  const queueTone = computed(() => {
    if (problemCount.value > 0) return "problem";
    if (pausedCount.value > 0) return "paused";
    return "pending";
  });

  const icon = computed(() => {
    if (status.value === "syncing") return MdiSync;
    if (status.value === "online") {
      return problemCount.value > 0 ? MdiAlertCircleOutline : MdiCloudCheckOutline;
    }
    if (status.value === "offline") return MdiCloudOffOutline;
    return MdiTrayArrowUp;
  });
</script>
