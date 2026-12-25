<template>
  <div>
    <AppImportDialog v-if="inventoryAvailable" />
    <BaseContainer class="m-0 flex flex-col gap-4 px-0">
      <BaseCard v-if="inventoryAvailable">
        <template #title>
          <BaseSectionHeader>
            <MdiFileChart class="mr-2" />
            <span> {{ $t("tools.reports") }} </span>
            <template #description> {{ $t("tools.reports_sub") }} </template>
          </BaseSectionHeader>
        </template>
        <div class="divide-y border-t px-6 pb-3">
          <DetailAction to="/reports/label-generator">
            <template #title>{{ $t("tools.reports_set.asset_labels") }}</template>
            {{ $t("tools.reports_set.asset_labels_sub") }}
            <template #button>
              {{ $t("tools.reports_set.asset_labels_button") }}
              <MdiArrowRight class="ml-2" />
            </template>
          </DetailAction>
          <DetailAction @action="getBillOfMaterials()">
            <template #title>{{ $t("tools.reports_set.bill_of_materials") }}</template>
            {{ $t("tools.reports_set.bill_of_materials_sub") }}
            <template #button> {{ $t("tools.reports_set.bill_of_materials_button") }} </template>
          </DetailAction>
        </div>
      </BaseCard>
      <BaseCard v-if="inventoryAvailable">
        <template #title>
          <BaseSectionHeader>
            <MdiDatabase class="mr-2" />
            <span> {{ $t(isCloud ? "tools.hosted_exports.csv_title" : "tools.import_export") }} </span>
            <template #description>
              {{ $t("tools.import_export_sub") }}
            </template>
          </BaseSectionHeader>
        </template>
        <div class="divide-y border-t px-6 pb-3">
          <DetailAction @action="openDialog(DialogID.Import)">
            <template #title> {{ $t("tools.import_export_set.import") }} </template>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-html="DOMPurify.sanitize($t('tools.import_export_set.import_sub'))" />
            <template #button> {{ $t("tools.import_export_set.import_button") }} </template>
          </DetailAction>
          <DetailAction @action="getExportCSV()">
            <template #title>{{ $t("tools.import_export_set.export") }}</template>
            {{ $t("tools.import_export_set.export_sub") }}
            <template #button> {{ $t("tools.import_export_set.export_button") }} </template>
          </DetailAction>
        </div>
      </BaseCard>
      <BaseCard v-if="inventoryAvailable">
        <template #title>
          <BaseSectionHeader>
            <MdiDownload class="mr-2" />
            <span>{{ $t("tools.backup_kit.title") }}</span>
            <template #description>{{ $t("tools.backup_kit.description") }}</template>
          </BaseSectionHeader>
        </template>
        <div class="divide-y border-t px-6 pb-3">
          <div class="flex flex-col gap-4 py-6 md:flex-row">
            <div class="flex-1">
              <h4 class="mb-1 text-lg font-semibold">
                {{ $t("tools.backup_kit.csv_title") }}
              </h4>
              <p class="text-sm">{{ $t("tools.backup_kit.csv_sub") }}</p>
            </div>
            <div class="flex items-center">
              <Button
                class="min-w-52 grow"
                size="lg"
                data-testid="backup-kit-csv"
                :disabled="!backupKitOnlineAvailable || backupKitBusy !== null"
                @click="downloadBackupKit('csv')"
              >
                {{ backupKitBusy === "csv" ? $t("tools.backup_kit.preparing") : $t("tools.backup_kit.csv_button") }}
              </Button>
            </div>
          </div>
          <div class="py-6">
            <div class="flex flex-col gap-4 md:flex-row">
              <div class="flex-1">
                <h4 class="mb-1 text-lg font-semibold">
                  {{ $t("tools.backup_kit.zip_title") }}
                </h4>
                <p class="text-sm">{{ $t("tools.backup_kit.zip_sub") }}</p>
              </div>
              <div class="flex items-center">
                <Button
                  variant="outline"
                  class="min-w-52 grow"
                  size="lg"
                  data-testid="backup-kit-choose-originals"
                  :disabled="!backupKitOnlineAvailable || backupKitBusy !== null"
                  @click="chooseBackupKitOriginals"
                >
                  {{
                    backupKitBusy === "originals"
                      ? $t("tools.backup_kit.loading_originals")
                      : $t("tools.backup_kit.choose_originals")
                  }}
                </Button>
              </div>
            </div>
            <p
              v-if="!isOnline"
              class="offline-shell offline-callout-info mt-3 rounded-xl p-3 text-sm"
              data-testid="backup-kit-online-only"
            >
              {{ $t("tools.backup_kit.online_only") }}
            </p>
            <p v-if="backupKitError" class="mt-3 text-sm text-destructive" role="alert" data-testid="backup-kit-error">
              {{ backupKitError }}
            </p>
            <p
              v-if="backupKitResult"
              class="mt-3 text-sm text-muted-foreground"
              role="status"
              data-testid="backup-kit-status"
            >
              {{
                $t("tools.backup_kit.saved_status", {
                  kind:
                    backupKitResult.kind === "zip" ? $t("tools.backup_kit.zip_kind") : $t("tools.backup_kit.csv_kind"),
                  date: backupKitSavedAt,
                  filename: backupKitResult.filename,
                })
              }}
            </p>
            <div v-if="backupKitOriginalsLoaded" class="mt-4 space-y-4" data-testid="backup-kit-originals">
              <p v-if="backupKitOriginals.length === 0" class="text-sm text-muted-foreground">
                {{ $t("tools.backup_kit.no_originals") }}
              </p>
              <template v-else>
                <ul class="space-y-2">
                  <li v-for="file in backupKitOriginals" :key="file.attachmentId" class="flex items-start gap-3">
                    <Checkbox
                      :id="`backup-kit-original-${file.attachmentId}`"
                      :model-value="selectedOriginalIds.includes(file.attachmentId)"
                      :disabled="backupKitBusy !== null"
                      @update:model-value="value => toggleBackupKitOriginal(file.attachmentId, value === true)"
                    />
                    <label :for="`backup-kit-original-${file.attachmentId}`" class="cursor-pointer text-sm">
                      <span class="font-medium">{{ file.title || file.attachmentId }}</span>
                      <span class="block text-muted-foreground">
                        {{ file.entityName }} · {{ file.type }} ·
                        {{ formatBytes(file.sizeBytes) }}
                      </span>
                    </label>
                  </li>
                </ul>
                <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
                  <p class="text-xs text-muted-foreground">
                    {{ $t("tools.backup_kit.selection_note") }}
                  </p>
                  <Button
                    class="min-w-52"
                    data-testid="backup-kit-zip"
                    :disabled="!backupKitOnlineAvailable || backupKitBusy !== null || selectedOriginalIds.length === 0"
                    @click="downloadBackupKit('zip')"
                  >
                    {{ backupKitBusy === "zip" ? $t("tools.backup_kit.preparing") : $t("tools.backup_kit.zip_button") }}
                    ({{ selectedOriginalIds.length }})
                  </Button>
                </div>
              </template>
            </div>
          </div>
        </div>
      </BaseCard>
      <BaseCard v-if="exportAvailable">
        <template #title>
          <BaseSectionHeader>
            <MdiPackageVariant class="mr-2" />
            <span> {{ $t(isCloud ? "tools.hosted_exports.archive_title" : "tools.backups") }} </span>
            <template #description>
              {{ $t(isCloud ? "tools.hosted_exports.archive_description" : "tools.backups_sub") }}
            </template>
          </BaseSectionHeader>
        </template>
        <div class="divide-y border-t px-6 pb-3">
          <DetailAction @action="startBackup">
            <template #title>
              {{ $t(isCloud ? "tools.hosted_exports.create_archive" : "tools.backups_set.create") }}
            </template>
            <template v-if="!isCloud" #default>{{ $t("tools.backups_set.create_sub") }}</template>
            <template #button>
              {{ $t(isCloud ? "tools.hosted_exports.create_archive" : "tools.backups_set.create_button") }}
            </template>
          </DetailAction>
          <div class="py-3">
            <table v-if="backups.length > 0" class="w-full text-sm">
              <thead>
                <tr class="text-left text-muted-foreground">
                  <th class="py-1">
                    {{ $t("tools.backups_set.table.created") }}
                  </th>
                  <th class="py-1">
                    {{ $t("tools.backups_set.table.status") }}
                  </th>
                  <th class="py-1">{{ $t("tools.backups_set.table.size") }}</th>
                  <th class="py-1 text-right">
                    {{ $t("tools.backups_set.table.actions") }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="b in backups" :key="b.id" class="border-t">
                  <td class="py-2">{{ formatCreated(b.createdAt) }}</td>
                  <td class="py-2">
                    <span>{{ $t(`tools.export_status.${b.status}`) }}</span>
                    <span v-if="b.status === 'running'"> ({{ b.progress }}%)</span>
                    <span
                      v-if="b.status === 'failed' && b.error"
                      class="block text-xs text-destructive"
                      :title="isCloud ? undefined : b.error"
                    >
                      {{ $t(isCloud ? "tools.hosted_exports.archive_failed" : "tools.backups_set.failed") }}
                    </span>
                  </td>
                  <td class="py-2">
                    {{ b.status === "completed" ? formatBytes(b.sizeBytes) : "—" }}
                  </td>
                  <td class="space-x-2 py-2 text-right">
                    <a
                      v-if="b.status === 'completed'"
                      :href="downloadUrl(b.id)"
                      class="text-primary underline"
                      :download="`homebox-export-${b.id}.zip`"
                    >
                      {{ $t("tools.backups_set.download") }}
                    </a>
                    <button class="text-destructive underline" @click="deleteBackup(b.id)">
                      {{ $t("global.delete") }}
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
            <p v-else class="text-sm text-muted-foreground">
              {{ $t("tools.backups_set.list_empty") }}
            </p>
          </div>
          <div v-if="canRestoreZip" class="py-6" data-testid="restore-section">
            <div class="flex flex-col gap-4 md:flex-row">
              <div class="flex-1">
                <h4 class="mb-1 text-lg font-semibold">
                  {{ $t("tools.backups_set.restore") }}
                </h4>
                <p class="text-sm">{{ $t("tools.backups_set.restore_sub") }}</p>
              </div>
              <div class="flex flex-col justify-center gap-2 md:w-64">
                <input
                  ref="restoreInput"
                  type="file"
                  accept=".zip,application/zip"
                  class="hidden"
                  data-testid="restore-file-input"
                  @change="onRestoreFile"
                />
                <Button
                  size="lg"
                  :variant="restoreChooseVariant"
                  class="min-w-52"
                  data-testid="restore-upload"
                  :disabled="restoreBusy"
                  @click="restoreInput?.click()"
                >
                  {{
                    restoreBusy
                      ? restoreStatusLabel
                      : restoreFile
                        ? $t("tools.backups_set.restore_change_file")
                        : $t("tools.backups_set.restore_choose_file")
                  }}
                </Button>
              </div>
            </div>

            <div
              v-if="restoreFile && !restoreBusy"
              class="mt-4 rounded-lg border bg-muted/30 p-4"
              data-testid="restore-confirm-panel"
            >
              <h5 class="text-sm font-semibold">{{ $t("tools.backups_set.restore_review_title") }}</h5>
              <p class="mt-1 text-xs leading-relaxed text-muted-foreground">
                {{ $t("tools.backups_set.restore_review_warning") }}
              </p>

              <div
                class="mt-3 flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2 text-sm"
                data-testid="restore-selected-file"
              >
                <span class="min-w-0 truncate font-medium" :title="restoreFile.name">{{ restoreFile.name }}</span>
                <span class="shrink-0 tabular-nums text-muted-foreground">{{ formatBytes(restoreFile.size) }}</span>
              </div>

              <div class="mt-3 rounded-md border bg-background p-3">
                <div class="flex items-start gap-3">
                  <Checkbox
                    id="restore-preserve-ids"
                    data-testid="restore-preserve-ids"
                    :model-value="restorePreserveIds"
                    :disabled="restoreBusy"
                    @update:model-value="value => (restorePreserveIds = value === true)"
                  />
                  <div class="space-y-1">
                    <label
                      for="restore-preserve-ids"
                      class="block text-sm font-medium"
                      :class="restoreBusy ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'"
                    >
                      {{ $t("tools.backups_set.preserve_ids") }}
                    </label>
                    <p class="text-xs leading-relaxed text-muted-foreground">
                      {{ $t("tools.backups_set.preserve_ids_hint") }}
                    </p>
                  </div>
                </div>
              </div>

              <div class="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                <Button
                  variant="outline"
                  data-testid="restore-clear-selection"
                  :disabled="restoreBusy"
                  @click="clearRestoreSelection"
                >
                  {{ $t("tools.backups_set.restore_clear_selection") }}
                </Button>
                <Button data-testid="restore-confirm" :disabled="restoreBusy" @click="confirmRestore">
                  {{ $t("tools.backups_set.restore_confirm") }}
                </Button>
              </div>
            </div>

            <div
              v-if="restoreBusy"
              class="mt-4 rounded-md border bg-card p-3"
              role="status"
              data-testid="restore-progress"
            >
              <div class="mb-2 flex items-center justify-between gap-3 text-sm">
                <span>{{ restoreStatusLabel }}</span>
                <span v-if="restorePhase === 'uploading'" class="tabular-nums text-muted-foreground">
                  {{ restorePercent }}%
                </span>
              </div>
              <Progress :model-value="restorePercent" indicator-class="bg-primary" track-class="bg-primary/15" />
            </div>

            <div v-if="restoreJob" class="mt-4 rounded-md border bg-card p-4" role="status" data-testid="restore-job">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-sm font-medium">{{ $t("tools.backups_set.restore_job_title") }}</span>
                <span
                  v-if="!restoreJobFailed"
                  class="text-sm tabular-nums text-muted-foreground"
                  data-testid="restore-job-percent"
                >
                  {{ restoreJobProgress }}%
                </span>
              </div>
              <Progress
                v-if="!restoreJobFailed"
                class="mt-2"
                :model-value="restoreJobProgress"
                indicator-class="bg-primary"
                track-class="bg-primary/15"
                data-testid="restore-job-progress"
              />
              <p
                class="mt-2 text-sm"
                :class="restoreJobFailed ? 'text-destructive' : 'text-foreground'"
                data-testid="restore-job-status"
              >
                {{ restoreJobStatus }}
              </p>
              <p v-if="restoreJobCompleted" class="mt-1 text-xs text-muted-foreground" data-testid="restore-job-hint">
                {{ $t("tools.backups_set.restore_job_completed_hint") }}
              </p>
              <p v-else-if="restoreJobFailed" class="mt-1 text-xs text-muted-foreground" data-testid="restore-job-hint">
                {{ $t("tools.backups_set.restore_job_failed_hint") }}
              </p>
              <div v-if="restoreJobCompleted" class="mt-3">
                <Button size="sm" variant="outline" data-testid="restore-job-refresh" @click="refreshPage">
                  {{ $t("tools.backups_set.restore_job_refresh") }}
                </Button>
              </div>
            </div>

            <p
              v-if="restoreError"
              class="mt-3 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-sm text-destructive"
              role="alert"
              data-testid="restore-error"
            >
              {{ restoreError }}
            </p>
          </div>
        </div>
      </BaseCard>
      <BaseCard v-if="inventoryAvailable">
        <template #title>
          <BaseSectionHeader>
            <MdiAlert class="mr-2" />
            <span> {{ $t("tools.actions") }} </span>
            <template #description>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <div v-html="DOMPurify.sanitize($t('tools.actions_sub'))" />
            </template>
          </BaseSectionHeader>
        </template>
        <div class="divide-y border-t px-6 pb-3">
          <DetailAction @action="ensureAssetIDs">
            <template #title>{{ $t("tools.actions_set.ensure_ids") }}</template>
            {{ $t("tools.actions_set.ensure_ids_sub") }}
            <template #button> {{ $t("tools.actions_set.ensure_ids_button") }} </template>
          </DetailAction>
          <DetailAction @action="ensureImportRefs">
            <template #title>{{ $t("tools.actions_set.ensure_import_refs") }}</template>
            {{ $t("tools.actions_set.ensure_import_refs_sub") }}
            <template #button> {{ $t("tools.actions_set.ensure_import_refs_button") }} </template>
          </DetailAction>
          <DetailAction @action="resetItemDateTimes">
            <template #title> {{ $t("tools.actions_set.zero_datetimes") }} </template>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-html="DOMPurify.sanitize($t('tools.actions_set.zero_datetimes_sub'))" />
            <template #button> {{ $t("tools.actions_set.zero_datetimes_button") }} </template>
          </DetailAction>
          <DetailAction @action="setPrimaryPhotos">
            <template #title> {{ $t("tools.actions_set.set_primary_photo") }} </template>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-html="DOMPurify.sanitize($t('tools.actions_set.set_primary_photo_sub'))" />
            <template #button> {{ $t("tools.actions_set.set_primary_photo_button") }} </template>
          </DetailAction>
          <DetailAction @action="createMissingThumbnails">
            <template #title> {{ $t("tools.actions_set.create_missing_thumbnails") }} </template>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-html="DOMPurify.sanitize($t('tools.actions_set.create_missing_thumbnails_sub'))" />
            <template #button> {{ $t("tools.actions_set.create_missing_thumbnails_button") }} </template>
          </DetailAction>
          <DetailAction @action="wipeInventory">
            <template #title> {{ $t("tools.actions_set.wipe_inventory") }} </template>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-html="DOMPurify.sanitize($t('tools.actions_set.wipe_inventory_sub'))" />
            <template #button> {{ $t("tools.actions_set.wipe_inventory_button") }} </template>
          </DetailAction>
        </div>
      </BaseCard>
    </BaseContainer>
  </div>
</template>

<script setup lang="ts">
  import DOMPurify from "dompurify";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiFileChart from "~icons/mdi/file-chart";
  import MdiArrowRight from "~icons/mdi/arrow-right";
  import MdiDatabase from "~icons/mdi/database";
  import MdiAlert from "~icons/mdi/alert";
  import MdiPackageVariant from "~icons/mdi/package-variant";
  import MdiDownload from "~icons/mdi/download";
  import { useOnline } from "@vueuse/core";
  import { Button } from "@/components/ui/button";
  import { Checkbox } from "@/components/ui/checkbox";
  import { Progress } from "@/components/ui/progress";
  import { UploadNetworkError } from "@/lib/requests";
  import {
    downloadBackupKitCsv,
    downloadBackupKitZip,
    loadBackupKitOriginals,
    type BackupKitFailure,
    type BackupKitOriginal,
  } from "@/lib/offline/backup-kit";
  import { ServerEvent, onServerEvent } from "@/composables/use-server-events";
  import type { CollectionExport } from "@/lib/api/classes/backups";
  import { isCollectionBlocked, isCollectionExportAvailable } from "~/lib/collection-status";
  import { isPreparedOfflineOnlineOnlyBlocked } from "~/lib/offline/guard";
  import { useDialog } from "~/components/ui/dialog-provider";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import { useAppStatus } from "~/composables/use-app-status";
  import AppImportDialog from "@/components/App/ImportDialog.vue";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import DetailAction from "@/components/DetailAction.vue";

  const { t } = useI18n();
  const prefs = useViewPreferences();

  definePageMeta({
    middleware: ["auth"],
  });
  useHead({
    title: () => t("collection.tabs.tools"),
  });

  const { openDialog } = useDialog();

  const api = useUserApi();
  const confirm = useConfirm();
  const offline = useOfflineMode();
  const onlineOnlyBlocked = computed(() => isPreparedOfflineOnlineOnlyBlocked(offline.state.value));
  const refuseOnlineOnlyOffline = (): boolean => {
    if (!onlineOnlyBlocked.value) {
      return false;
    }
    toast.error(t("offline.online_only_action"));
    return true;
  };
  const { status, isCloud } = useAppStatus();
  const { selectedCollection } = useCollections();
  const inventoryAvailable = computed(() => !isCloud.value || !isCollectionBlocked(selectedCollection.value));
  const exportAvailable = computed(() => !isCloud.value || isCollectionExportAvailable(selectedCollection.value));
  const isOwner = computed(() => selectedCollection.value?.role === "owner");
  // ZIP restore is owner-only on the server; hide the action where the API
  // would refuse it instead of letting the user pick a file just to fail.
  const canRestoreZip = computed(() => isOwner.value && inventoryAvailable.value);

  const getBillOfMaterials = () => {
    const url = api.reports.billOfMaterialsURL(prefs.value.collectionId ?? undefined);
    window.open(url, "_blank");
  };

  const getExportCSV = () => {
    const url = api.items.exportURL(prefs.value.collectionId ?? undefined);
    window.open(url, "_blank");
  };

  // Independent backup kit: explicit online downloads only, separate from
  // the offline collection copy and from the existing collection export.
  const isOnline = useOnline();
  const backupKitBusy = ref<"csv" | "zip" | "originals" | null>(null);
  const backupKitOriginals = ref<BackupKitOriginal[]>([]);
  const backupKitOriginalsLoaded = ref(false);
  const selectedOriginalIds = ref<string[]>([]);
  const backupKitError = ref<string | null>(null);
  const backupKitResult = ref<{
    kind: "csv" | "zip";
    at: Date;
    filename: string;
  } | null>(null);
  const backupKitCollectionId = computed(() => selectedCollection.value?.id ?? prefs.value.collectionId ?? null);
  const backupKitOnlineAvailable = computed(
    () => isOnline.value && inventoryAvailable.value && backupKitCollectionId.value !== null
  );
  const backupKitSavedAt = computed(() =>
    backupKitResult.value ? fmtDate(backupKitResult.value.at, "short", "datetime") : ""
  );

  watch(backupKitCollectionId, () => {
    backupKitOriginals.value = [];
    backupKitOriginalsLoaded.value = false;
    selectedOriginalIds.value = [];
    backupKitError.value = null;
    backupKitResult.value = null;
  });

  function backupKitFailureMessage(failure: BackupKitFailure): string {
    switch (failure.kind) {
      case "session_unverified":
        return t("tools.backup_kit.errors.session_unverified");
      case "temporary_refusal":
        if (failure.code === "personal_data_consent_required") {
          return t("tools.backup_kit.errors.consent_required");
        }
        if (failure.code === "personal_data_consent_unavailable") {
          return t("tools.backup_kit.errors.consent_unavailable");
        }
        return t("tools.backup_kit.errors.suspended");
      case "final_refusal":
        return t("tools.backup_kit.errors.access_lost");
      case "invalid_request":
        return t("tools.backup_kit.errors.invalid_request");
      case "file_unavailable":
        return t("tools.backup_kit.errors.file_unavailable");
      case "unknown":
        return t("tools.backup_kit.errors.unknown");
    }
  }

  function toggleBackupKitOriginal(attachmentId: string, checked: boolean) {
    const next = new Set(selectedOriginalIds.value);
    if (checked) {
      next.add(attachmentId);
    } else {
      next.delete(attachmentId);
    }
    selectedOriginalIds.value = [...next];
  }

  async function chooseBackupKitOriginals() {
    if (!backupKitOnlineAvailable.value || backupKitBusy.value !== null || !backupKitCollectionId.value) {
      return;
    }
    backupKitError.value = null;
    backupKitResult.value = null;
    backupKitBusy.value = "originals";
    try {
      const outcome = await loadBackupKitOriginals(backupKitCollectionId.value);
      if (outcome.kind === "ready") {
        backupKitOriginals.value = outcome.originals;
        backupKitOriginalsLoaded.value = true;
        selectedOriginalIds.value = [];
      } else {
        backupKitError.value = backupKitFailureMessage(outcome);
      }
    } finally {
      backupKitBusy.value = null;
    }
  }

  async function downloadBackupKit(kind: "csv" | "zip") {
    if (!backupKitOnlineAvailable.value || backupKitBusy.value !== null || !backupKitCollectionId.value) {
      return;
    }
    if (kind === "zip" && selectedOriginalIds.value.length === 0) {
      return;
    }
    backupKitError.value = null;
    backupKitResult.value = null;
    backupKitBusy.value = kind;
    try {
      const collectionId = backupKitCollectionId.value;
      const outcome =
        kind === "csv"
          ? await downloadBackupKitCsv(collectionId)
          : await downloadBackupKitZip(collectionId, selectedOriginalIds.value);
      if (outcome.kind === "completed") {
        backupKitResult.value = { kind, at: new Date(), filename: outcome.filename };
        toast.success(t("tools.backup_kit.toast.completed"));
      } else {
        backupKitError.value = backupKitFailureMessage(outcome);
      }
    } finally {
      backupKitBusy.value = null;
    }
  }

  const ensureAssetIDs = async () => {
    if (refuseOnlineOnlyOffline()) return;
    const { isCanceled } = await confirm.open(t("tools.actions_set.ensure_ids_confirm"));

    if (isCanceled) {
      return;
    }

    const result = await api.actions.ensureAssetIDs();

    if (result.error) {
      toast.error(t("tools.toast.failed_ensure_ids"));
      return;
    }

    toast.success(t("tools.toast.asset_success", { results: result.data.completed }));
  };

  const createMissingThumbnails = async () => {
    if (refuseOnlineOnlyOffline()) return;
    const { isCanceled } = await confirm.open(t("tools.actions_set.create_missing_thumbnails_confirm"));

    if (isCanceled) {
      return;
    }

    const result = await api.actions.createMissingThumbnails();

    if (result.error) {
      toast.error(t("tools.toast.failed_create_missing_thumbnails"));
      return;
    }

    toast.success(t("tools.toast.asset_success", { results: result.data.completed }));
  };

  const ensureImportRefs = async () => {
    if (refuseOnlineOnlyOffline()) return;
    const { isCanceled } = await confirm.open(t("tools.import_export_set.import_ref_confirm"));

    if (isCanceled) {
      return;
    }

    const result = await api.actions.ensureImportRefs();

    if (result.error) {
      toast.error(t("tools.toast.failed_ensure_import_refs"));
      return;
    }

    toast.success(t("tools.toast.asset_success", { results: result.data.completed }));
  };

  const resetItemDateTimes = async () => {
    if (refuseOnlineOnlyOffline()) return;
    const { isCanceled } = await confirm.open(t("tools.actions_set.zero_datetimes_confirm"));

    if (isCanceled) {
      return;
    }

    const result = await api.actions.resetItemDateTimes();

    if (result.error) {
      toast.error(t("tools.toast.failed_zero_datetimes"));
      return;
    }

    toast.success(t("tools.toast.asset_success", { results: result.data.completed }));
  };

  const setPrimaryPhotos = async () => {
    if (refuseOnlineOnlyOffline()) return;
    const { isCanceled } = await confirm.open(t("tools.actions_set.set_primary_photo_confirm"));

    if (isCanceled) {
      return;
    }

    const result = await api.actions.setPrimaryPhotos();

    if (result.error) {
      toast.error(t("tools.toast.failed_set_primary_photos"));
      return;
    }

    toast.success(t("tools.toast.asset_success", { results: result.data.completed }));
  };

  // ---------------------------------------------------------------------------
  // Backup & Restore
  // ---------------------------------------------------------------------------

  const jobs = ref<CollectionExport[]>([]);
  const backups = computed(() => jobs.value.filter(job => job.kind !== "import"));
  const restoreInput = ref<HTMLInputElement | null>(null);
  const restoreFile = ref<File | null>(null);
  const restorePreserveIds = ref(false);
  const restorePhase = ref<"uploading" | "processing" | null>(null);
  const restorePercent = ref(0);
  const restoreError = ref<string | null>(null);
  const trackedImport = ref<CollectionExport | null>(null);
  let restoreGeneration = 0;
  let backupRefreshGeneration = 0;
  let importPollTimer: ReturnType<typeof setInterval> | null = null;
  const restoreBusy = computed(() => restorePhase.value !== null);
  const restoreChooseVariant = computed(() => (restoreFile.value && !restoreBusy.value ? "outline" : "default"));
  const restoreStatusLabel = computed(() => {
    if (restorePhase.value === "processing") {
      return t("tools.backups_set.restore_processing");
    }
    return restorePhase.value === "uploading" ? t("tools.backups_set.restore_uploading") : "";
  });
  function isActiveImportJob(job: CollectionExport | null | undefined) {
    return job?.status === "pending" || job?.status === "running";
  }
  const restoreJob = computed<CollectionExport | null>(() => {
    const active = jobs.value.find(job => job.kind === "import" && isActiveImportJob(job));
    if (active) {
      return active;
    }
    if (!trackedImport.value) {
      return null;
    }
    return jobs.value.find(job => job.id === trackedImport.value?.id) ?? trackedImport.value;
  });
  const restoreJobProgress = computed(() => {
    const job = restoreJob.value;
    if (!job) {
      return 0;
    }
    if (job.status === "completed") {
      return 100;
    }
    return Math.min(100, Math.max(0, job.progress));
  });
  const restoreJobStatus = computed(() => {
    switch (restoreJob.value?.status) {
      case "pending":
        return t("tools.backups_set.restore_job_queued");
      case "running":
        return t("tools.backups_set.restore_job_running");
      case "completed":
        return t("tools.backups_set.restore_job_completed");
      case "failed":
        return t("tools.backups_set.restore_job_failed");
      default:
        return "";
    }
  });
  const restoreJobActive = computed(() => isActiveImportJob(restoreJob.value));
  const restoreJobCompleted = computed(() => restoreJob.value?.status === "completed");
  const restoreJobFailed = computed(() => restoreJob.value?.status === "failed");

  function stopImportPolling() {
    if (importPollTimer !== null) {
      clearInterval(importPollTimer);
      importPollTimer = null;
    }
  }

  function startImportPolling() {
    if (importPollTimer !== null) {
      return;
    }
    importPollTimer = setInterval(() => {
      void refreshBackups();
    }, 1000);
  }

  watch(
    restoreJobActive,
    active => {
      if (active) {
        startImportPolling();
      } else {
        stopImportPolling();
      }
    },
    { immediate: true }
  );

  onUnmounted(stopImportPolling);

  async function refreshBackups() {
    const generation = ++backupRefreshGeneration;
    const { data, error } = await api.backups.list();
    if (error || !data || generation !== backupRefreshGeneration) {
      return;
    }
    jobs.value = data.items ?? [];
  }

  // Initial fetch + live refresh on export/import lifecycle events. Polling
  // while a restore is active is a fallback for dropped WebSocket events.
  refreshBackups();
  onServerEvent(ServerEvent.ExportMutation, refreshBackups);
  onServerEvent(ServerEvent.ImportMutation, refreshBackups);

  function refreshPage() {
    window.location.reload();
  }

  function clearRestoreSelection() {
    restoreFile.value = null;
    restoreError.value = null;
  }

  function downloadUrl(id: string): string {
    return api.backups.downloadURL(id);
  }

  function formatBytes(n: number): string {
    if (!n) return "0 B";
    const units = ["B", "KB", "MB", "GB"];
    let i = 0;
    let v = n;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
    return `${fmtNumber(v, getLocaleCode(), v >= 10 || i === 0 ? 0 : 1)} ${units[i]}`;
  }

  function formatCreated(iso: string | Date): string {
    return fmtDate(iso, "short", "datetime");
  }

  async function startBackup() {
    const { error, status } = await api.backups.startExport();
    if (error) {
      if (status === 409) {
        toast.error(t("tools.toast.backup_already_running"));
      } else if (status === 429) {
        toast.error(t("tools.toast.backup_queue_full"));
      } else {
        toast.error(t("tools.toast.backup_start_failed"));
      }
      return;
    }
    toast.success(t("tools.toast.backup_started"));
    await refreshBackups();
  }

  async function deleteBackup(id: string) {
    const { isCanceled } = await confirm.open(t("tools.backups_set.delete_confirm"));
    if (isCanceled) {
      return;
    }
    const { error } = await api.backups.delete(id);
    if (error) {
      toast.error(t("tools.toast.backup_delete_failed"));
      return;
    }
    await refreshBackups();
  }

  function restoreErrorMessage(status: number): string {
    switch (status) {
      case 413:
        return t("tools.toast.restore_too_large");
      case 409:
        return t("tools.toast.restore_requires_empty");
      case 403:
        return t("tools.toast.restore_forbidden");
      default:
        return t("tools.toast.restore_failed");
    }
  }

  watch(
    () => selectedCollection.value?.id,
    () => {
      restoreGeneration += 1;
      restorePhase.value = null;
      restorePercent.value = 0;
      restorePreserveIds.value = false;
      restoreError.value = null;
      restoreFile.value = null;
      trackedImport.value = null;
      jobs.value = [];
      stopImportPolling();
      void refreshBackups();
    }
  );

  function onRestoreFile(e: Event) {
    const input = e.target as HTMLInputElement;
    const file = input.files?.[0] ?? null;
    // Reset so the user can re-pick the same file later if needed.
    input.value = "";
    if (!file || !canRestoreZip.value || restoreBusy.value) {
      return;
    }
    restoreError.value = null;
    restoreFile.value = file;
  }

  async function confirmRestore() {
    const file = restoreFile.value;
    if (!file || !canRestoreZip.value || restoreBusy.value) {
      return;
    }

    restoreError.value = null;
    restorePercent.value = 0;
    restorePhase.value = "uploading";
    trackedImport.value = null;
    const generation = ++restoreGeneration;

    try {
      const result = await api.backups.importZip(file, {
        preserveIds: restorePreserveIds.value,
        onUploadProgress: progress => {
          if (generation === restoreGeneration && restorePhase.value === "uploading") {
            restorePercent.value =
              progress.total > 0 ? Math.min(100, Math.round((progress.loaded / progress.total) * 100)) : 0;
          }
        },
        onUploadComplete: () => {
          if (generation === restoreGeneration && restorePhase.value === "uploading") {
            restorePercent.value = 100;
            restorePhase.value = "processing";
          }
        },
      });

      if (generation !== restoreGeneration) {
        return;
      }
      if (result.error) {
        restoreError.value = restoreErrorMessage(result.status);
        return;
      }

      restoreFile.value = null;
      if (result.data?.id) {
        trackedImport.value = result.data;
      }
      toast.success(t("tools.toast.restore_started"));
      await refreshBackups();
    } catch (error) {
      if (generation !== restoreGeneration) {
        return;
      }
      if (error instanceof UploadNetworkError) {
        restoreError.value = t("tools.toast.restore_network");
      } else {
        restoreError.value = t("tools.toast.restore_failed");
      }
    } finally {
      if (generation === restoreGeneration) {
        restorePhase.value = null;
      }
    }
  }

  const wipeInventory = async () => {
    if (refuseOnlineOnlyOffline()) return;
    if (status.value?.demo) {
      await confirm.open(t("tools.demo_mode_error.wipe_inventory"));
      return;
    }

    openDialog(DialogID.WipeInventory, {
      onClose: async result => {
        if (!result) {
          return;
        }

        const apiResult = await api.actions.wipeInventory({
          wipeTags: result.wipeTags,
          wipeLocations: result.wipeLocations,
          wipeMaintenance: result.wipeMaintenance,
        });

        if (apiResult.error) {
          toast.error(t("tools.toast.failed_wipe_inventory"));
          return;
        }

        toast.success(t("tools.toast.wipe_inventory_success", { results: apiResult.data.completed }));
      },
    });
  };
</script>
