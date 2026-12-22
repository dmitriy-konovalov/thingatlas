<script setup lang="ts">
  import { computed, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiChevronLeft from "~icons/mdi/chevron-left";
  import MdiCloudCheckOutline from "~icons/mdi/cloud-check-outline";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import MdiCloudSyncOutline from "~icons/mdi/cloud-sync-outline";
  import MdiDownload from "~icons/mdi/download";
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import MdiLinkVariant from "~icons/mdi/link-variant";
  import MdiImageOffOutline from "~icons/mdi/image-off-outline";
  import MdiImageOutline from "~icons/mdi/image-outline";
  import MdiPaperclip from "~icons/mdi/paperclip";
  import MdiLoading from "~icons/mdi/loading";
  import BaseContainer from "@/components/Base/Container.vue";
  import { Button } from "@/components/ui/button";
  import { Checkbox } from "@/components/ui/checkbox";
  import { Input } from "@/components/ui/input";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useOfflineCollectionFiles } from "~/composables/use-offline-collection-files";
  import {
    DEFAULT_FILE_SELECTION,
    findSnapshotAttachment,
    listOfflineAttachmentTypes,
    type OfflineCollectionState,
    type OfflineFileSelection,
    type OfflineSnapshotAttachment,
    type OfflineSnapshotV1,
    type StoredOfflineFileSummary,
  } from "~~/lib/offline";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t } = useI18n();
  const route = useRoute();
  const offline = useOfflineMode();

  const collectionId = computed(() => (typeof route.query.collection === "string" ? route.query.collection : ""));

  useHead({ title: () => t("offline.files.title") });

  const { state, snapshot, selection, committedFiles, refresh, openFile, downloadFile, client } =
    useOfflineCollectionFiles(collectionId);
  const loading = ref(true);
  const query = ref("");
  const filter = ref<"all" | "saved" | "missing">("all");

  const selected = computed<OfflineFileSelection>(() => selection.value ?? { ...DEFAULT_FILE_SELECTION });
  const collectionName = computed(() => snapshot.value?.collection.name || t("offline.settings.unknown_collection"));

  watch(
    () => offline.ready.value,
    ready => {
      if (!ready) return;
      void refresh().finally(() => {
        loading.value = false;
      });
    },
    { immediate: true }
  );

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

  function typeLabel(type: string): string {
    const key = `items.${type}`;
    const translated = t(key);
    return translated === key ? type : translated;
  }

  type OfflineFileRow = {
    attachment: OfflineSnapshotAttachment;
    entityName: string;
    thumbnail?: OfflineSnapshotAttachment | null;
    saved: boolean;
    thumbnailSaved: boolean;
    selectedByType: boolean;
    selectedIndividually: boolean;
    downloading: boolean;
    failed: boolean;
  };

  function buildRows(snapshotValue: OfflineSnapshotV1 | null): OfflineFileRow[] {
    if (!snapshotValue) return [];
    const stateValue: OfflineCollectionState | null = state.value;
    const selectionValue = selected.value;
    const committed = new Map((committedFiles.value as StoredOfflineFileSummary[]).map(file => [file.fileId, file]));
    const rows: OfflineFileRow[] = [];
    for (const entity of snapshotValue.entities) {
      for (const attachment of entity.attachments) {
        if (attachment.kind !== "original") continue;
        const thumbnailId = attachment.thumbnailId ?? null;
        const thumbnail = thumbnailId
          ? (findSnapshotAttachment(snapshotValue, thumbnailId) ??
            entity.attachments.find(item => item.id === thumbnailId) ??
            null)
          : (entity.attachments.find(item => item.kind === "thumbnail" && item.parentAttachmentId === attachment.id) ??
            null);
        const downloading =
          stateValue?.downloadingFileId === attachment.id ||
          (thumbnailId !== null && stateValue?.downloadingFileId === thumbnailId) ||
          false;
        const failed =
          stateValue?.failedFileIds.includes(attachment.id) ||
          (thumbnailId !== null && stateValue?.failedFileIds.includes(thumbnailId)) ||
          false;
        rows.push({
          attachment,
          entityName: entity.name,
          thumbnail,
          saved: committed.has(attachment.id),
          thumbnailSaved: thumbnail ? committed.has(thumbnail.id) : false,
          selectedByType: selectionValue.originalTypes.includes(attachment.type),
          selectedIndividually: selectionValue.originalIds.includes(attachment.id),
          downloading,
          failed,
        });
      }
    }
    return rows;
  }

  const rows = computed(() => buildRows(snapshot.value));

  const filteredRows = computed(() => {
    const needle = query.value.trim().toLowerCase();
    return rows.value.filter(row => {
      if (filter.value === "saved" && !row.saved) return false;
      if (filter.value === "missing" && (row.saved || row.attachment.externalLink)) return false;
      if (!needle) return true;
      const haystack = [row.attachment.title, row.entityName, typeLabel(row.attachment.type)].join(" ").toLowerCase();
      return haystack.includes(needle);
    });
  });

  const types = computed(() => (snapshot.value ? listOfflineAttachmentTypes(snapshot.value, selected.value) : []));

  const filterOptions = computed(() => [
    { value: "all" as const, label: t("offline.files.filter_all") },
    { value: "saved" as const, label: t("offline.files.filter_saved") },
    { value: "missing" as const, label: t("offline.files.filter_missing") },
  ]);

  function fileStatusText(row: OfflineFileRow): string {
    if (row.attachment.externalLink) return t("offline.settings.external_link");
    if (row.saved) return t("offline.settings.status_saved");
    if (row.downloading) return t("offline.settings.status_downloading");
    if (row.failed) return t("offline.settings.status_failed");
    return t("offline.settings.status_missing");
  }

  function fileStatusStyle(row: OfflineFileRow): Record<string, string> {
    if (row.attachment.externalLink) {
      return { color: "var(--offline-muted)", backgroundColor: "transparent", borderColor: "var(--offline-line)" };
    }
    if (row.saved) {
      return { color: "var(--offline-ok)", backgroundColor: "var(--offline-ok-bg)", borderColor: "var(--offline-ok)" };
    }
    if (row.failed) {
      return {
        color: "var(--offline-danger)",
        backgroundColor: "var(--offline-danger-bg)",
        borderColor: "var(--offline-danger)",
      };
    }
    if (row.downloading) {
      return {
        color: "var(--offline-info)",
        backgroundColor: "var(--offline-info-bg)",
        borderColor: "var(--offline-info)",
      };
    }
    return { color: "var(--offline-muted)", backgroundColor: "transparent", borderColor: "var(--offline-line)" };
  }

  function fileIcon(row: OfflineFileRow) {
    if (row.attachment.externalLink) return MdiLinkVariant;
    if (row.attachment.type === "photo" && !row.thumbnail) return MdiImageOffOutline;
    if (row.attachment.type === "photo") return MdiImageOutline;
    return MdiPaperclip;
  }

  function progressPercent(stateValue: OfflineCollectionState | null): number {
    if (!stateValue) return 0;
    if (stateValue.requiredBytes > 0) {
      return Math.min(100, Math.round((stateValue.downloadedBytes / stateValue.requiredBytes) * 100));
    }
    if (stateValue.requiredFileCount > 0) {
      return Math.min(100, Math.round((stateValue.committedFileCount / stateValue.requiredFileCount) * 100));
    }
    return stateValue.dataReady ? 100 : 0;
  }

  function fileErrorText(stateValue: OfflineCollectionState): string {
    switch (stateValue.fileSyncError) {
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

  async function persistSelection(next: OfflineFileSelection): Promise<void> {
    const current = client.value;
    if (!current || !collectionId.value) return;
    try {
      await current.setFileSelection(collectionId.value, next);
      await refresh();
    } catch {
      toast.error(t("offline.settings.toast_failed_selection"));
    }
  }

  async function toggleType(type: string, checked: boolean): Promise<void> {
    const typesSet = new Set(selected.value.originalTypes);
    if (checked) {
      typesSet.add(type);
    } else {
      typesSet.delete(type);
    }
    await persistSelection({
      originalTypes: [...typesSet],
      originalIds: [...selected.value.originalIds],
    });
  }

  async function toggleIndividual(fileId: string, checked: boolean): Promise<void> {
    const ids = new Set(selected.value.originalIds);
    if (checked) {
      ids.add(fileId);
    } else {
      ids.delete(fileId);
    }
    await persistSelection({
      originalTypes: [...selected.value.originalTypes],
      originalIds: [...ids],
    });
  }

  async function handleFile(row: OfflineFileRow, mode: "open" | "download"): Promise<void> {
    if (mode === "open") {
      openFile(row.attachment.id, row.attachment.title);
      return;
    }
    const downloaded = await downloadFile(row.attachment.id, row.attachment.title);
    if (!downloaded) {
      toast.error(t("offline.settings.status_missing"));
    }
  }

  function retryFiles(): void {
    if (!client.value || !collectionId.value) return;
    void client.value.syncFiles(collectionId.value);
    void refresh();
  }

  function cancelFiles(): void {
    if (!collectionId.value) return;
    client.value?.cancelFileSync(collectionId.value);
  }
</script>

<template>
  <BaseContainer class="offline-shell flex max-w-4xl flex-col gap-4 pb-12 sm:gap-5">
    <Title>{{ t("offline.files.title") }}</Title>

    <div class="px-1 pt-1">
      <NuxtLink
        to="/offline"
        data-testid="offline-files-back"
        class="inline-flex items-center gap-1 rounded text-sm font-semibold text-[color:var(--offline-action)] underline-offset-4 hover:underline"
      >
        <MdiChevronLeft class="size-4" aria-hidden="true" />
        {{ t("offline.files.back") }}
      </NuxtLink>
    </div>

    <header class="px-1">
      <h1 class="offline-display text-2xl font-bold leading-tight text-[color:var(--offline-text)] sm:text-[2rem]">
        {{ t("offline.files.title") }}
      </h1>
      <p class="mt-1.5 text-sm text-[color:var(--offline-muted)]">{{ collectionName }}</p>
    </header>

    <div v-if="loading" class="offline-tile flex items-center gap-2 p-4 text-sm text-[color:var(--offline-muted)]">
      <MdiLoading class="size-4 animate-spin" aria-hidden="true" />
      {{ t("global.loading") }}
    </div>

    <div
      v-else-if="!snapshot"
      class="offline-tile p-5 text-sm text-[color:var(--offline-muted)]"
      data-testid="offline-files-unavailable"
    >
      {{ t("offline.files.no_collection") }}
    </div>

    <template v-else>
      <section class="offline-tile p-4" data-testid="offline-files-overview">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <p class="text-xs font-medium text-[color:var(--offline-muted)]">
              {{ t("offline.settings.files_readiness") }}
            </p>
            <p class="offline-display mt-1 text-xl font-semibold leading-tight">
              {{
                state?.filesReady
                  ? t("offline.settings.files_ready")
                  : t("offline.settings.files_partial", {
                      committed: state?.committedFileCount ?? 0,
                      required: state?.requiredFileCount ?? 0,
                    })
              }}
            </p>
          </div>
          <span
            class="grid size-9 shrink-0 place-items-center rounded-xl"
            :style="
              state?.filesReady
                ? { color: 'var(--offline-ok)', backgroundColor: 'var(--offline-ok-bg)' }
                : { color: 'var(--offline-info)', backgroundColor: 'var(--offline-info-bg)' }
            "
          >
            <MdiCloudCheckOutline v-if="state?.filesReady" class="size-5" aria-hidden="true" />
            <MdiCloudDownloadOutline v-else class="size-5" aria-hidden="true" />
          </span>
        </div>
        <div class="offline-meter mt-3" aria-hidden="true">
          <div class="offline-meter__fill" :style="{ width: `${progressPercent(state)}%` }" />
        </div>
        <div
          class="mt-2 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-[color:var(--offline-muted)]"
        >
          <span>
            {{
              t("offline.settings.bytes_progress", {
                downloaded: formatBytes(state?.downloadedBytes ?? 0),
                required: formatBytes(state?.requiredBytes ?? 0),
              })
            }}
          </span>
          <span v-if="state?.downloadingFileId" class="font-medium text-[color:var(--offline-info)]">
            {{ t("offline.settings.downloading_file") }}
          </span>
        </div>
      </section>

      <div
        v-if="state?.fileSyncError"
        class="offline-callout offline-callout-danger flex items-start gap-2 p-3 text-sm"
        role="alert"
        data-testid="offline-file-error"
      >
        <MdiCloudSyncOutline class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span>{{ fileErrorText(state) }}</span>
      </div>

      <div class="flex flex-wrap gap-2">
        <Button
          v-if="state?.filesSyncing"
          size="sm"
          variant="outline"
          class="h-9 border-[color:var(--offline-line)]"
          data-testid="offline-cancel-files"
          @click="cancelFiles"
        >
          {{ t("offline.settings.cancel_files") }}
        </Button>
        <Button
          v-else-if="!state?.filesReady && state?.visibility === 'visible'"
          size="sm"
          variant="outline"
          class="h-9 border-[color:var(--offline-line)]"
          data-testid="offline-retry-files"
          @click="retryFiles"
        >
          {{ t("offline.settings.retry_files") }}
        </Button>
      </div>

      <section class="space-y-2.5">
        <h2 class="offline-display text-base font-semibold">{{ t("offline.settings.types_title") }}</h2>
        <p class="text-xs leading-relaxed text-[color:var(--offline-muted)] sm:text-sm">
          {{ t("offline.settings.types_description") }}
        </p>
        <div v-if="types.length" class="flex flex-wrap gap-2">
          <label
            v-for="type in types"
            :key="type.type"
            class="flex cursor-pointer items-center gap-3 rounded-2xl border px-3.5 py-2.5 text-sm transition-colors"
            :class="
              type.selected
                ? 'border-[color:var(--offline-action)] bg-[color:var(--offline-selection)]'
                : 'border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] hover:border-[color:var(--offline-line-strong)]'
            "
          >
            <Checkbox
              :model-value="type.selected"
              :data-testid="`offline-type-${collectionId}-${type.type}`"
              :disabled="false"
              @update:model-value="value => toggleType(type.type, Boolean(value))"
            />
            <span class="flex min-w-0 flex-col">
              <span class="font-semibold leading-tight">{{ typeLabel(type.type) }}</span>
              <span class="mt-0.5 text-xs text-[color:var(--offline-muted)]">
                {{
                  t("offline.settings.type_count", {
                    count: type.count,
                    size: formatBytes(type.sizeBytes),
                  })
                }}
              </span>
            </span>
          </label>
        </div>
        <p v-else class="text-sm text-[color:var(--offline-muted)]">{{ t("offline.settings.no_types") }}</p>
      </section>

      <section class="space-y-3">
        <div class="space-y-2.5">
          <h2 class="offline-display text-base font-semibold">{{ t("offline.settings.files_title") }}</h2>
          <p class="text-xs leading-relaxed text-[color:var(--offline-muted)] sm:text-sm">
            {{ t("offline.settings.files_description") }}
          </p>
        </div>

        <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div class="w-full sm:max-w-xs">
            <Input
              v-model="query"
              type="search"
              :placeholder="t('offline.files.search_placeholder')"
              :aria-label="t('offline.files.search_placeholder')"
              data-testid="offline-files-search"
            />
          </div>
          <div class="flex flex-wrap gap-2" role="group" :aria-label="t('offline.files.filter_label')">
            <button
              v-for="option in filterOptions"
              :key="option.value"
              type="button"
              class="offline-chip cursor-pointer transition-colors"
              :class="
                filter === option.value
                  ? 'border-[color:var(--offline-action)] bg-[color:var(--offline-selection)] text-[color:var(--offline-text)]'
                  : 'border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] text-[color:var(--offline-muted)] hover:border-[color:var(--offline-line-strong)]'
              "
              :aria-pressed="filter === option.value"
              :data-testid="`offline-files-filter-${option.value}`"
              @click="filter = option.value"
            >
              {{ option.label }}
            </button>
          </div>
        </div>

        <p class="text-xs text-[color:var(--offline-muted)]" data-testid="offline-files-count">
          {{ t("offline.files.shown", { shown: filteredRows.length, total: rows.length }) }}
        </p>

        <ul
          v-if="filteredRows.length"
          class="divide-y divide-[color:var(--offline-line)] overflow-hidden rounded-2xl border border-[color:var(--offline-line)] bg-[color:var(--offline-surface)]"
        >
          <li
            v-for="row in filteredRows"
            :key="row.attachment.id"
            class="p-3.5 text-sm sm:px-4"
            :data-testid="`offline-file-row-${row.attachment.id}`"
          >
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
              <div class="flex min-w-0 flex-1 items-start gap-3 sm:items-center">
                <span
                  class="grid size-10 shrink-0 place-items-center rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] text-[color:var(--offline-muted)]"
                >
                  <component :is="fileIcon(row)" class="size-5" aria-hidden="true" />
                </span>
                <div class="min-w-0 flex-1">
                  <p class="break-words font-semibold leading-tight">
                    {{ row.attachment.title || row.attachment.type }}
                  </p>
                  <p class="mt-1 break-words text-xs leading-snug text-[color:var(--offline-muted)]">
                    {{ row.entityName }} · {{ typeLabel(row.attachment.type) }} ·
                    {{ formatBytes(row.attachment.sizeBytes) }}
                    <template v-if="row.attachment.type === 'photo'">
                      ·
                      {{
                        row.thumbnail
                          ? row.thumbnailSaved
                            ? t("offline.settings.thumbnail_saved")
                            : t("offline.settings.thumbnail_saving")
                          : t("offline.settings.no_thumbnail")
                      }}
                    </template>
                  </p>
                </div>
              </div>

              <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:max-w-[55%] sm:justify-end">
                <span class="offline-chip shrink-0" :style="fileStatusStyle(row)" data-testid="offline-file-status">
                  <span class="size-1.5 rounded-full bg-current" aria-hidden="true" />
                  {{ fileStatusText(row) }}
                </span>
                <template v-if="!row.attachment.externalLink">
                  <label
                    class="flex shrink-0 cursor-pointer items-center gap-1.5 text-xs text-[color:var(--offline-muted)]"
                  >
                    <Checkbox
                      :model-value="row.selectedIndividually"
                      :data-testid="`offline-file-individual-${row.attachment.id}`"
                      @update:model-value="value => toggleIndividual(row.attachment.id, Boolean(value))"
                    />
                    <span>{{ t("offline.settings.individual_toggle") }}</span>
                  </label>
                  <div v-if="row.saved" class="flex shrink-0 gap-1.5">
                    <Button
                      size="icon"
                      variant="outline"
                      class="size-8 border-[color:var(--offline-line)]"
                      :aria-label="t('offline.settings.open')"
                      :title="t('offline.settings.open')"
                      :data-testid="`offline-file-open-${row.attachment.id}`"
                      @click="handleFile(row, 'open')"
                    >
                      <MdiOpenInNew />
                    </Button>
                    <Button
                      size="icon"
                      variant="outline"
                      class="size-8 border-[color:var(--offline-line)]"
                      :aria-label="t('offline.settings.download')"
                      :title="t('offline.settings.download')"
                      :data-testid="`offline-file-download-${row.attachment.id}`"
                      @click="handleFile(row, 'download')"
                    >
                      <MdiDownload />
                    </Button>
                  </div>
                </template>
                <a
                  v-else
                  class="text-primary underline underline-offset-2"
                  :href="row.attachment.url ?? '#'"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {{ t("offline.settings.open_link") }}
                </a>
              </div>
            </div>
          </li>
        </ul>
        <p v-else class="offline-tile p-4 text-sm text-[color:var(--offline-muted)]" data-testid="offline-files-empty">
          {{ rows.length ? t("offline.files.empty") : t("offline.settings.no_files") }}
        </p>
      </section>
    </template>
  </BaseContainer>
</template>
