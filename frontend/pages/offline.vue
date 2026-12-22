<script setup lang="ts">
  import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiCloudDownloadOutline from "~icons/mdi/cloud-download-outline";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiDownload from "~icons/mdi/download";
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import MdiRefresh from "~icons/mdi/refresh";
  import MdiDelete from "~icons/mdi/delete";
  import MdiLinkVariant from "~icons/mdi/link-variant";
  import MdiImageOffOutline from "~icons/mdi/image-off-outline";
  import MdiLoading from "~icons/mdi/loading";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import { Button } from "@/components/ui/button";
  import { Badge } from "@/components/ui/badge";
  import { Checkbox } from "@/components/ui/checkbox";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { downloadOfflineStoredFile } from "~/composables/use-offline-collection-files";
  import {
    DEFAULT_FILE_SELECTION,
    checkOfflineColdStartReadiness,
    type OfflineColdStartState,
    type OfflineCollectionState,
    type OfflineFileSelection,
    type OfflineSnapshotAttachment,
    type OfflineSnapshotV1,
    type OfflineSyncClient,
    type StoredOfflineFileSummary,
  } from "~~/lib/offline";
  import { listOfflineAttachmentTypes, findSnapshotAttachment } from "~~/lib/offline";
  import { fmtDate } from "~/composables/use-formatters";

  definePageMeta({
    middleware: ["auth"],
  });

  const { t } = useI18n();
  const offline = useOfflineMode();
  const { openDialog } = useDialog();
  const { collections, load: loadCollections } = useCollections();

  useHead({ title: () => t("offline.settings.title") });

  const savedIds = ref<string[]>([]);
  const states = reactive<Record<string, OfflineCollectionState | null>>({});
  const snapshots = reactive<Record<string, OfflineSnapshotV1 | null>>({});
  const selections = reactive<Record<string, OfflineFileSelection>>({});
  const committedFiles = reactive<Record<string, StoredOfflineFileSummary[]>>({});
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

  function selectionFor(id: string): OfflineFileSelection {
    return selections[id] ?? { ...DEFAULT_FILE_SELECTION };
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

  function statusTone(state: OfflineCollectionState | null): "default" | "secondary" | "destructive" | "outline" {
    if (!state || !state.saved) return "outline";
    if (state.visibility === "hidden" || state.accessStatus === "final_refusal") return "destructive";
    if (state.accessStatus === "confirmed" && state.status === "online" && state.filesReady) return "default";
    return "secondary";
  }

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

  function filesFor(id: string): OfflineFileRow[] {
    const snapshot = snapshots[id];
    if (!snapshot) return [];
    const state = stateFor(id);
    const selection = selectionFor(id);
    const committed = new Map((committedFiles[id] ?? []).map(file => [file.fileId, file]));
    const rows: OfflineFileRow[] = [];
    for (const entity of snapshot.entities) {
      for (const attachment of entity.attachments) {
        if (attachment.kind !== "original") continue;
        const thumbnailId = attachment.thumbnailId ?? null;
        const thumbnail = thumbnailId
          ? (findSnapshotAttachment(snapshot, thumbnailId) ??
            entity.attachments.find(item => item.id === thumbnailId) ??
            null)
          : (entity.attachments.find(item => item.kind === "thumbnail" && item.parentAttachmentId === attachment.id) ??
            null);
        const downloading =
          state?.downloadingFileId === attachment.id ||
          (thumbnailId !== null && state?.downloadingFileId === thumbnailId) ||
          false;
        const failed =
          state?.failedFileIds.includes(attachment.id) ||
          (thumbnailId !== null && state?.failedFileIds.includes(thumbnailId)) ||
          false;
        rows.push({
          attachment,
          entityName: entity.name,
          thumbnail,
          saved: committed.has(attachment.id),
          thumbnailSaved: thumbnail ? committed.has(thumbnail.id) : false,
          selectedByType: selection.originalTypes.includes(attachment.type),
          selectedIndividually: selection.originalIds.includes(attachment.id),
          downloading,
          failed,
        });
      }
    }
    return rows;
  }

  function fileStatusText(row: OfflineFileRow): string {
    if (row.attachment.externalLink) return t("offline.settings.external_link");
    if (row.saved) return t("offline.settings.status_saved");
    if (row.downloading) return t("offline.settings.status_downloading");
    if (row.failed) return t("offline.settings.status_failed");
    return t("offline.settings.status_missing");
  }

  function fileStatusTone(row: OfflineFileRow): "default" | "secondary" | "destructive" | "outline" {
    if (row.attachment.externalLink) return "outline";
    if (row.saved) return "default";
    if (row.failed) return "destructive";
    if (row.downloading) return "secondary";
    return "outline";
  }

  function typesFor(id: string) {
    const snapshot = snapshots[id];
    if (!snapshot) return [];
    return listOfflineAttachmentTypes(snapshot, selectionFor(id));
  }

  function client(): OfflineSyncClient | null {
    return offline.getClient();
  }

  async function refreshCollection(id: string): Promise<void> {
    const current = client();
    if (!current) return;
    try {
      const [state, snapshot, selection, committed] = await Promise.all([
        current.getState(id),
        current.getVisibleSnapshot(id),
        current.getFileSelection(id),
        current.getCommittedFiles(id),
      ]);
      states[id] = state;
      snapshots[id] = snapshot;
      selections[id] = selection ?? { ...DEFAULT_FILE_SELECTION };
      committedFiles[id] = committed;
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

  async function toggleType(collectionId: string, type: string, checked: boolean): Promise<void> {
    const current = client();
    if (!current) return;
    const selection = selectionFor(collectionId);
    const types = new Set(selection.originalTypes);
    if (checked) {
      types.add(type);
    } else {
      types.delete(type);
    }
    try {
      await current.setFileSelection(collectionId, {
        originalTypes: [...types],
        originalIds: [...selection.originalIds],
      });
      await refreshCollection(collectionId);
    } catch {
      toast.error(t("offline.settings.toast_failed_selection"));
    }
  }

  async function toggleIndividual(collectionId: string, fileId: string, checked: boolean): Promise<void> {
    const current = client();
    if (!current) return;
    const selection = selectionFor(collectionId);
    const ids = new Set(selection.originalIds);
    if (checked) {
      ids.add(fileId);
    } else {
      ids.delete(fileId);
    }
    try {
      await current.setFileSelection(collectionId, {
        originalTypes: [...selection.originalTypes],
        originalIds: [...ids],
      });
      await refreshCollection(collectionId);
    } catch {
      toast.error(t("offline.settings.toast_failed_selection"));
    }
  }

  async function openFile(
    collectionId: string,
    fileId: string,
    title: string,
    mode: "open" | "download"
  ): Promise<void> {
    const current = client();
    if (!current) return;
    if (mode === "open") {
      openDialog(DialogID.OfflineFile, { params: { collectionId, fileId, title } });
      return;
    }
    const downloaded = await downloadOfflineStoredFile(current, collectionId, fileId, { title });
    if (!downloaded) {
      toast.error(t("offline.settings.status_missing"));
    }
  }
</script>

<template>
  <BaseContainer class="flex flex-col gap-4">
    <Title>{{ t("offline.settings.title") }}</Title>

    <BaseCard>
      <template #title>
        <BaseSectionHeader>
          <MdiCloudDownloadOutline class="-mt-1 mr-2" />
          <span>{{ t("offline.settings.title") }}</span>
          <template #description>{{ t("offline.settings.subtitle") }}</template>
        </BaseSectionHeader>
      </template>
      <div class="space-y-2 p-4 text-sm text-muted-foreground">
        <p>{{ t("offline.settings.description") }}</p>
        <p v-if="storageEstimate" data-testid="offline-storage-estimate">
          {{
            t("offline.settings.storage_used", {
              used: formatBytes(storageEstimate.usage),
              quota: formatBytes(storageEstimate.quota),
            })
          }}
        </p>
      </div>
    </BaseCard>

    <div
      class="rounded-md border p-4 text-sm"
      :class="{
        'border-destructive/40 bg-destructive/10':
          coldStartState === 'insecure_context' || coldStartState === 'unsupported',
        'border-amber-500/40 bg-amber-500/10': coldStartState === 'pending' || coldStartState === 'shell_missing',
        'border-primary/40 bg-primary/5': coldStartState === 'ready',
      }"
      role="status"
      data-testid="offline-cold-start-readiness"
      :data-state="coldStartState"
    >
      <p class="font-medium">{{ t("offline.cold_start.title") }}</p>
      <p class="mt-1 text-muted-foreground">{{ t(`offline.cold_start.${coldStartState}`) }}</p>
    </div>

    <div v-if="loading" class="flex items-center gap-2 rounded-md border bg-card p-4 text-sm text-muted-foreground">
      <MdiLoading class="size-4 animate-spin" />
      {{ t("global.loading") }}
    </div>

    <div
      v-else-if="entries.length === 0"
      class="rounded-md border bg-card p-4 text-sm text-muted-foreground"
      data-testid="offline-no-collections"
    >
      {{ t("offline.settings.no_collections") }}
    </div>

    <div v-for="entry in entries" :key="entry.id" :data-testid="`offline-collection-${entry.id}`">
      <BaseCard>
        <template #title>
          <div class="flex min-w-0 flex-wrap items-center gap-2">
            <MdiCloudOffOutline class="-mt-1 shrink-0" />
            <span class="truncate">{{ entry.name }}</span>
            <Badge
              v-if="isSaved(entry.id)"
              :variant="statusTone(stateFor(entry.id))"
              data-testid="offline-collection-status"
            >
              {{ statusText(stateFor(entry.id)) }}
            </Badge>
          </div>
        </template>
        <template #title-actions>
          <div class="mt-3 flex flex-wrap items-center gap-2">
            <Button
              v-if="!isSaved(entry.id)"
              size="sm"
              :disabled="busy[entry.id]"
              data-testid="offline-save-collection"
              @click="toggleCollectionSaved(entry)"
            >
              <MdiLoading v-if="busy[entry.id]" class="mr-1 size-4 animate-spin" />
              {{ t("offline.settings.save_offline") }}
            </Button>
            <template v-else>
              <Button
                size="sm"
                variant="outline"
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
                :disabled="busy[entry.id]"
                data-testid="offline-remove-collection"
                @click="toggleCollectionSaved(entry)"
              >
                <MdiDelete class="mr-1 size-4" />
                {{ t("offline.settings.remove_copy") }}
              </Button>
            </template>
          </div>
        </template>

        <div v-if="isSaved(entry.id) && stateFor(entry.id)" class="space-y-4 border-t p-4">
          <div class="grid gap-3 text-sm sm:grid-cols-2" data-testid="offline-readiness">
            <div class="rounded-md border p-3">
              <p class="font-medium">{{ t("offline.settings.data_readiness") }}</p>
              <p class="mt-1">
                {{
                  stateFor(entry.id)?.dataReady
                    ? t("offline.settings.data_ready")
                    : t("offline.settings.data_not_ready")
                }}
              </p>
              <p v-if="stateFor(entry.id)?.capturedAt" class="mt-1 text-muted-foreground">
                {{ t("offline.settings.captured_at") }}:
                {{ fmtDate(stateFor(entry.id)!.capturedAt!, "short", "datetime") }}
              </p>
              <p v-if="stateFor(entry.id)?.confirmedAt" class="text-muted-foreground">
                {{ t("offline.settings.confirmed_at") }}:
                {{ fmtDate(stateFor(entry.id)!.confirmedAt!, "short", "datetime") }}
              </p>
            </div>
            <div class="rounded-md border p-3" data-testid="offline-files-readiness">
              <p class="font-medium">{{ t("offline.settings.files_readiness") }}</p>
              <p class="mt-1">
                {{
                  stateFor(entry.id)?.filesReady
                    ? t("offline.settings.files_ready")
                    : t("offline.settings.files_partial", {
                        committed: stateFor(entry.id)?.committedFileCount ?? 0,
                        required: stateFor(entry.id)?.requiredFileCount ?? 0,
                      })
                }}
              </p>
              <p class="mt-1 text-muted-foreground">
                {{
                  t("offline.settings.bytes_progress", {
                    downloaded: formatBytes(stateFor(entry.id)?.downloadedBytes ?? 0),
                    required: formatBytes(stateFor(entry.id)?.requiredBytes ?? 0),
                  })
                }}
              </p>
              <div class="mt-2 h-2 overflow-hidden rounded bg-secondary">
                <div
                  class="h-full bg-primary transition-all"
                  :style="{ width: `${progressPercent(stateFor(entry.id)!)}%` }"
                />
              </div>
              <p v-if="stateFor(entry.id)?.downloadingFileId" class="mt-1 text-muted-foreground">
                {{ t("offline.settings.downloading_file") }}
              </p>
            </div>
          </div>

          <div
            v-if="stateFor(entry.id)?.fileSyncError"
            class="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-sm"
            role="alert"
            data-testid="offline-file-error"
          >
            {{ fileErrorText(stateFor(entry.id)!) }}
          </div>

          <div class="flex flex-wrap gap-2">
            <Button
              v-if="stateFor(entry.id)?.filesSyncing"
              size="sm"
              variant="outline"
              data-testid="offline-cancel-files"
              @click="cancelFiles(entry.id)"
            >
              {{ t("offline.settings.cancel_files") }}
            </Button>
            <Button
              v-else-if="!stateFor(entry.id)?.filesReady && stateFor(entry.id)?.visibility === 'visible'"
              size="sm"
              variant="outline"
              data-testid="offline-retry-files"
              @click="retryFiles(entry.id)"
            >
              {{ t("offline.settings.retry_files") }}
            </Button>
          </div>

          <div
            v-if="stateFor(entry.id)?.visibility === 'hidden'"
            class="rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-sm"
            role="status"
            data-testid="offline-hidden-copy"
          >
            {{ hiddenText(stateFor(entry.id)!) }}
          </div>

          <template v-else-if="snapshots[entry.id]">
            <section class="space-y-2">
              <h3 class="font-medium">{{ t("offline.settings.types_title") }}</h3>
              <p class="text-sm text-muted-foreground">{{ t("offline.settings.types_description") }}</p>
              <div v-if="typesFor(entry.id).length" class="flex flex-wrap gap-3">
                <label
                  v-for="type in typesFor(entry.id)"
                  :key="type.type"
                  class="flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm"
                >
                  <Checkbox
                    :model-value="type.selected"
                    :data-testid="`offline-type-${entry.id}-${type.type}`"
                    :disabled="false"
                    @update:model-value="value => toggleType(entry.id, type.type, Boolean(value))"
                  />
                  <span>{{ typeLabel(type.type) }}</span>
                  <span class="text-muted-foreground">
                    {{
                      t("offline.settings.type_count", {
                        count: type.count,
                        size: formatBytes(type.sizeBytes),
                      })
                    }}
                  </span>
                </label>
              </div>
              <p v-else class="text-sm text-muted-foreground">{{ t("offline.settings.no_types") }}</p>
            </section>

            <section class="space-y-2">
              <h3 class="font-medium">{{ t("offline.settings.files_title") }}</h3>
              <p class="text-sm text-muted-foreground">{{ t("offline.settings.files_description") }}</p>
              <ul v-if="filesFor(entry.id).length" class="divide-y rounded-md border">
                <li
                  v-for="row in filesFor(entry.id)"
                  :key="row.attachment.id"
                  class="flex flex-wrap items-center gap-3 p-3 text-sm"
                  :data-testid="`offline-file-row-${row.attachment.id}`"
                >
                  <div class="flex min-w-0 flex-1 items-center gap-2">
                    <MdiLinkVariant v-if="row.attachment.externalLink" class="size-5 shrink-0 text-foreground/50" />
                    <MdiImageOffOutline
                      v-else-if="row.attachment.type === 'photo' && !row.thumbnail"
                      class="size-5 shrink-0 text-foreground/50"
                    />
                    <MdiCloudDownloadOutline v-else class="size-5 shrink-0 text-foreground/50" />
                    <div class="min-w-0">
                      <p class="truncate font-medium">{{ row.attachment.title || row.attachment.type }}</p>
                      <p class="truncate text-xs text-muted-foreground">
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
                  <Badge :variant="fileStatusTone(row)" data-testid="offline-file-status">
                    {{ fileStatusText(row) }}
                  </Badge>
                  <template v-if="!row.attachment.externalLink">
                    <label class="flex cursor-pointer items-center gap-2 text-xs">
                      <Checkbox
                        :model-value="row.selectedIndividually"
                        :data-testid="`offline-file-individual-${row.attachment.id}`"
                        @update:model-value="value => toggleIndividual(entry.id, row.attachment.id, Boolean(value))"
                      />
                      <span>{{ t("offline.settings.individual_toggle") }}</span>
                    </label>
                    <div v-if="row.saved" class="flex gap-1">
                      <Button
                        size="icon"
                        variant="outline"
                        :aria-label="t('offline.settings.open')"
                        :title="t('offline.settings.open')"
                        :data-testid="`offline-file-open-${row.attachment.id}`"
                        @click="openFile(entry.id, row.attachment.id, row.attachment.title, 'open')"
                      >
                        <MdiOpenInNew />
                      </Button>
                      <Button
                        size="icon"
                        variant="outline"
                        :aria-label="t('offline.settings.download')"
                        :title="t('offline.settings.download')"
                        :data-testid="`offline-file-download-${row.attachment.id}`"
                        @click="openFile(entry.id, row.attachment.id, row.attachment.title, 'download')"
                      >
                        <MdiDownload />
                      </Button>
                    </div>
                  </template>
                  <a
                    v-else
                    class="text-primary underline"
                    :href="row.attachment.url ?? '#'"
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {{ t("offline.settings.open_link") }}
                  </a>
                </li>
              </ul>
              <p v-else class="text-sm text-muted-foreground">{{ t("offline.settings.no_files") }}</p>
            </section>
          </template>
        </div>
      </BaseCard>
    </div>
  </BaseContainer>
</template>
