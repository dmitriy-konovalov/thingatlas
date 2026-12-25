<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import type { MaintenanceEntry, MaintenanceEntryWithDetails } from "~~/lib/api/types/data-contracts";
  import { MaintenanceFilterStatus } from "~~/lib/api/types/data-contracts";
  import type { StatsFormat } from "~~/components/global/StatCard/types";
  import MdiCheck from "~icons/mdi/check";
  import MdiDelete from "~icons/mdi/delete";
  import MdiEdit from "~icons/mdi/edit";
  import MdiCalendar from "~icons/mdi/calendar";
  import MdiPlus from "~icons/mdi/plus";
  import MdiWrenchClock from "~icons/mdi/wrench-clock";
  import MdiContentDuplicate from "~icons/mdi/content-duplicate";
  import MaintenanceEditModal from "~~/components/Maintenance/EditModal.vue";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { Badge } from "@/components/ui/badge";
  import { Button, ButtonGroup } from "@/components/ui/button";
  import StatCard from "~/components/global/StatCard/StatCard.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import DateTime from "~/components/global/DateTime.vue";
  import Currency from "~/components/global/Currency.vue";
  import Markdown from "~/components/global/Markdown.vue";
  import { toast } from "@/components/ui/sonner";
  import { useDialog } from "@/components/ui/dialog-provider";
  import type { StoredOfflineOperation } from "~~/lib/offline";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useViewPreferences } from "~/composables/use-preferences";
  import { maintenanceWriteErrorTranslationKey, useMaintenanceWrites } from "~/composables/use-maintenance-writes";
  import { DialogID } from "../ui/dialog-provider/utils";

  type MaintenanceListEntry = MaintenanceEntryWithDetails & {
    itemAvailable?: boolean;
  };

  const maintenanceFilterStatus = ref(MaintenanceFilterStatus.MaintenanceFilterStatusScheduled);

  const { t } = useI18n();
  const confirm = useConfirm();
  const { openDialog } = useDialog();
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const reader = useCollectionReader();
  const writes = useMaintenanceWrites();
  const isReadOnly = computed(() => offline.isReadOnly.value);
  const localOperations = ref<StoredOfflineOperation[]>([]);

  const props = defineProps({
    currentItemId: {
      type: String,
      default: undefined,
    },
  });

  const { data: maintenanceDataList, refresh: refreshList } = useAsyncData(
    async () => {
      const result =
        props.currentItemId !== undefined
          ? await reader.maintenance.getLog(props.currentItemId, maintenanceFilterStatus.value)
          : await reader.maintenance.getAll(maintenanceFilterStatus.value);
      return (result.error ? [] : result.data) as MaintenanceListEntry[];
    },
    {
      watch: [maintenanceFilterStatus, () => props.currentItemId],
    }
  );

  function activeCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function refreshLocalOperations(): Promise<void> {
    const client = offline.getClient();
    const collectionId = activeCollectionId();
    if (!client || !collectionId) {
      localOperations.value = [];
      return;
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    localOperations.value = view?.operations ?? [];
  }

  async function reloadList(): Promise<void> {
    await Promise.allSettled([refreshList(), refreshLocalOperations()]);
  }

  let stopSyncSubscription: (() => void) | null = null;

  function attachSyncSubscription(): void {
    stopSyncSubscription?.();
    stopSyncSubscription =
      offline.getClient()?.subscribe(() => {
        void reloadList();
      }) ?? null;
  }

  onMounted(() => {
    attachSyncSubscription();
    void refreshLocalOperations();
  });

  watch(
    () => offline.ready.value,
    () => {
      attachSyncSubscription();
      void reloadList();
    }
  );

  watch(
    () => offline.activeCollectionId.value,
    () => {
      attachSyncSubscription();
      void reloadList();
    }
  );

  onUnmounted(() => {
    stopSyncSubscription?.();
  });

  function itemUnavailable(entry: MaintenanceListEntry): boolean {
    return entry.itemAvailable === false;
  }

  function operationTargetsEntry(operation: StoredOfflineOperation, entryId: string): boolean {
    const effect = operation.localEffect;
    const intent = operation.intent as Record<string, unknown>;
    return (
      effect.maintenanceEntry?.id === entryId || effect.maintenanceId === entryId || intent.maintenanceId === entryId
    );
  }

  function entryLocalStatus(entry: MaintenanceListEntry): string | null {
    const pending = localOperations.value.filter(
      operation => operation.status !== "accepted" && operationTargetsEntry(operation, entry.id)
    );
    if (pending.length === 0) {
      return null;
    }
    if (pending.some(operation => operation.status === "requires_review")) {
      return "requires_review";
    }
    if (pending.some(operation => operation.status === "conflict")) {
      return "conflict";
    }
    if (pending.some(operation => operation.status === "paused")) {
      return "paused";
    }
    return "pending";
  }

  function entryLocalStatusLabel(entry: MaintenanceListEntry): string {
    const status = entryLocalStatus(entry);
    return status ? t(`offline.queue.states.${status}`) : "";
  }

  const stats = computed(() => {
    if (!maintenanceDataList.value) return [];

    const count = maintenanceDataList.value ? maintenanceDataList.value.length || 0 : 0;
    let total = 0;
    maintenanceDataList.value.forEach(item => {
      total += parseFloat(item.cost);
    });

    const average = count > 0 ? total / count : 0;

    return [
      {
        id: "count",
        title: t("maintenance.total_entries"),
        value: count,
        type: "number" as StatsFormat,
      },
      {
        id: "total",
        title: t("maintenance.total_cost"),
        value: total,
        type: "currency" as StatsFormat,
      },
      {
        id: "average",
        title: t("maintenance.monthly_average"),
        value: average,
        type: "currency" as StatsFormat,
      },
    ];
  });

  async function deleteEntry(maintenanceEntry: MaintenanceEntry) {
    const result = await confirm.open(t("maintenance.modal.delete_confirmation"));
    if (result.isCanceled) {
      return;
    }

    const outcome = await writes.deleteEntry(maintenanceEntry);
    if (outcome.kind === "failed") {
      toast.error(t(maintenanceWriteErrorTranslationKey(outcome)));
      return;
    }
    if (outcome.kind === "online" && outcome.result.error) {
      toast.error(t("maintenance.toast.failed_to_delete"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.maintenance.saved_locally"));
    }
    await reloadList();
  }

  async function completeEntry(maintenanceEntry: MaintenanceEntry) {
    const outcome = await writes.completeEntry(maintenanceEntry);
    if (outcome.kind === "failed") {
      toast.error(t(maintenanceWriteErrorTranslationKey(outcome)));
      return;
    }
    if (outcome.kind === "online" && outcome.result.error) {
      toast.error(t("maintenance.toast.failed_to_update"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.maintenance.saved_locally"));
    }
    await reloadList();
  }
</script>

<template>
  <section class="space-y-6">
    <div class="grid grid-cols-1 gap-6 md:grid-cols-3">
      <StatCard v-for="stat in stats" :key="stat.id" :title="stat.title" :value="stat.value" :type="stat.type" />
    </div>
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
      <div class="min-w-0 overflow-x-auto pb-0.5">
        <ButtonGroup class="whitespace-nowrap">
          <Button
            size="sm"
            class="h-9"
            :variant="
              maintenanceFilterStatus == MaintenanceFilterStatus.MaintenanceFilterStatusScheduled
                ? 'default'
                : 'outline'
            "
            @click="maintenanceFilterStatus = MaintenanceFilterStatus.MaintenanceFilterStatusScheduled"
          >
            {{ $t("maintenance.filter.scheduled") }}
          </Button>
          <Button
            size="sm"
            class="h-9"
            :variant="
              maintenanceFilterStatus == MaintenanceFilterStatus.MaintenanceFilterStatusCompleted
                ? 'default'
                : 'outline'
            "
            @click="maintenanceFilterStatus = MaintenanceFilterStatus.MaintenanceFilterStatusCompleted"
          >
            {{ $t("maintenance.filter.completed") }}
          </Button>
          <Button
            size="sm"
            class="h-9"
            :variant="
              maintenanceFilterStatus == MaintenanceFilterStatus.MaintenanceFilterStatusBoth ? 'default' : 'outline'
            "
            @click="maintenanceFilterStatus = MaintenanceFilterStatus.MaintenanceFilterStatusBoth"
          >
            {{ $t("maintenance.filter.both") }}
          </Button>
        </ButtonGroup>
      </div>
      <Button
        v-if="props.currentItemId"
        class="h-10 w-full shrink-0 sm:ml-auto sm:h-9 sm:w-auto"
        size="sm"
        :disabled="isReadOnly"
        @click="
          openDialog(DialogID.EditMaintenance, {
            params: { type: 'create', itemId: props.currentItemId },
            onClose: result => {
              if (result) {
                reloadList();
              }
            },
          })
        "
      >
        <MdiPlus />
        {{ $t("maintenance.list.new") }}
      </Button>
    </div>
  </section>
  <section>
    <!-- begin -->
    <MaintenanceEditModal ref="maintenanceEditModal" @changed="reloadList" />
    <div class="container space-y-6">
      <BaseCard v-for="e in maintenanceDataList" :key="e.id">
        <BaseSectionHeader class="border-b p-6">
          <span class="mb-2">
            <span v-if="!props.currentItemId">
              <template v-if="itemUnavailable(e as MaintenanceListEntry)">
                <span class="text-muted-foreground">{{ $t("offline.maintenance.item_unavailable") }}</span>
              </template>
              <NuxtLink
                v-else
                class="hover:underline"
                :to="`/item/${(e as MaintenanceEntryWithDetails).itemID}/maintenance`"
              >
                {{ (e as MaintenanceEntryWithDetails).itemName }}
              </NuxtLink>
              -
            </span>
            {{ e.name }}
          </span>
          <template #description>
            <div class="flex flex-wrap items-center gap-2">
              <Badge v-if="validDate(e.completedDate)" variant="outline">
                <MdiCheck class="mr-2" />
                <DateTime :date="e.completedDate" format="human" datetime-type="date" />
              </Badge>
              <Badge v-else-if="validDate(e.scheduledDate)" variant="outline">
                <MdiCalendar class="mr-2" />
                <DateTime :date="e.scheduledDate" format="human" datetime-type="date" />
              </Badge>
              <TooltipProvider :delay-duration="0">
                <Tooltip>
                  <TooltipTrigger>
                    <Badge>
                      <Currency :amount="e.cost" />
                    </Badge>
                  </TooltipTrigger>
                  <TooltipContent>
                    {{ $t("maintenance.modal.cost") }}
                  </TooltipContent>
                </Tooltip>
              </TooltipProvider>
              <Badge
                v-if="entryLocalStatus(e as MaintenanceListEntry)"
                variant="outline"
                data-testid="maintenance-local-status"
                :data-status="entryLocalStatus(e as MaintenanceListEntry)"
              >
                {{ entryLocalStatusLabel(e as MaintenanceListEntry) }}
              </Badge>
              <Badge
                v-if="itemUnavailable(e as MaintenanceListEntry)"
                variant="destructive"
                data-testid="maintenance-item-unavailable"
              >
                {{ $t("offline.maintenance.item_unavailable") }}
              </Badge>
            </div>
          </template>
        </BaseSectionHeader>
        <div :class="{ 'p-6': e.description }">
          <Markdown :source="e.description" />
        </div>
        <ButtonGroup class="flex flex-wrap justify-end p-4">
          <Button
            size="sm"
            :disabled="isReadOnly || itemUnavailable(e as MaintenanceListEntry)"
            @click="
              openDialog(DialogID.EditMaintenance, {
                params: { type: 'update', maintenanceEntry: e },
                onClose: result => {
                  if (result) {
                    reloadList();
                  }
                },
              })
            "
          >
            <MdiEdit />
            {{ $t("maintenance.list.edit") }}
          </Button>
          <Button
            v-if="!validDate(e.completedDate)"
            size="sm"
            variant="outline"
            :disabled="isReadOnly || itemUnavailable(e as MaintenanceListEntry)"
            @click="completeEntry(e)"
          >
            <MdiCheck />
            {{ $t("maintenance.list.complete") }}
          </Button>
          <Button
            size="sm"
            variant="outline"
            :disabled="isReadOnly || itemUnavailable(e as MaintenanceListEntry)"
            @click="
              openDialog(DialogID.EditMaintenance, {
                params: {
                  type: 'duplicate',
                  maintenanceEntry: e,
                  itemId: e.itemID,
                },
                onClose: result => {
                  if (result) {
                    reloadList();
                  }
                },
              })
            "
          >
            <MdiContentDuplicate />
            {{ $t("maintenance.list.duplicate") }}
          </Button>
          <Button
            size="sm"
            variant="destructive"
            :disabled="isReadOnly || itemUnavailable(e as MaintenanceListEntry)"
            @click="deleteEntry(e)"
          >
            <MdiDelete />
            {{ $t("maintenance.list.delete") }}
          </Button>
        </ButtonGroup>
      </BaseCard>
      <div v-if="props.currentItemId" class="hidden first:block">
        <button
          type="button"
          class="relative block w-full rounded-lg border-2 border-dashed p-12 text-center disabled:pointer-events-none disabled:opacity-50"
          :disabled="isReadOnly"
          @click="
            openDialog(DialogID.EditMaintenance, {
              params: { type: 'create', itemId: props.currentItemId },
              onClose: result => {
                if (result) {
                  reloadList();
                }
              },
            })
          "
        >
          <MdiWrenchClock class="inline size-16" />
          <span class="mt-2 block text-sm font-medium text-foreground">
            {{ $t("maintenance.list.create_first") }}
          </span>
        </button>
      </div>
    </div>
  </section>
</template>
