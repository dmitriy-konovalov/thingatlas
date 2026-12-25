<template>
  <Dialog :dialog-id="DialogID.EditMaintenance">
    <DialogContent>
      <DialogHeader>
        <DialogTitle>
          {{ entry.id ? $t("maintenance.modal.edit_title") : $t("maintenance.modal.new_title") }}
        </DialogTitle>
      </DialogHeader>

      <form class="flex flex-col gap-2" @submit.prevent="dispatchFormSubmit">
        <FormTextField v-model="entry.name" autofocus :label="$t('maintenance.modal.entry_name')" />
        <DatePicker v-model="entry.completedDate" :label="$t('maintenance.modal.completed_date')" />
        <DatePicker v-model="entry.scheduledDate" :label="$t('maintenance.modal.scheduled_date')" />
        <FormTextArea v-model="entry.description" :label="$t('maintenance.modal.notes')" />
        <FormTextField v-model="entry.cost" autofocus :label="$t('maintenance.modal.cost')" />

        <DialogFooter>
          <Button type="submit">
            <MdiPost />
            {{ entry.id ? $t("maintenance.modal.edit_action") : $t("maintenance.modal.new_action") }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { toast } from "@/components/ui/sonner";
  import MdiPost from "~icons/mdi/post";
  import DatePicker from "~~/components/Form/DatePicker.vue";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { useDialog } from "@/components/ui/dialog-provider";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import Button from "@/components/ui/button/Button.vue";
  import { hasMaintenanceDate } from "~/lib/maintenance";
  import { useMaintenanceWrites, maintenanceWriteErrorTranslationKey } from "~/composables/use-maintenance-writes";
  import type { MaintenanceEntryWithDetails } from "~~/lib/api/types/data-contracts";

  const { closeDialog, registerOpenDialogCallback } = useDialog();

  const { t } = useI18n();
  const writes = useMaintenanceWrites();
  let currentMaintenanceEntry: MaintenanceEntryWithDetails | null = null;

  const entry = reactive({
    id: null as string | null,
    name: "",
    completedDate: "",
    scheduledDate: "",
    description: "",
    cost: "",
    itemIds: null as string[] | null,
  });

  async function dispatchFormSubmit() {
    if (!hasMaintenanceDate(entry)) {
      toast.error(t("maintenance.toast.dates_required"));
      return;
    }

    if (entry.id) {
      await editEntry();
      return;
    }

    await createEntry();
  }

  function formValues() {
    return {
      name: entry.name,
      completedDate: entry.completedDate,
      scheduledDate: entry.scheduledDate,
      description: entry.description,
      cost: entry.cost,
    };
  }

  async function createEntry() {
    if (!entry.itemIds || entry.itemIds.length === 0) {
      return;
    }

    const outcomes = await writes.createEntries(entry.itemIds, formValues());
    let succeeded = 0;
    let reportedFailure = false;
    for (const outcome of outcomes) {
      if (outcome.kind === "queued") {
        succeeded += 1;
        continue;
      }
      if (outcome.kind === "failed") {
        if (!reportedFailure) {
          toast.error(t(maintenanceWriteErrorTranslationKey(outcome)));
          reportedFailure = true;
        }
        continue;
      }
      if (outcome.result.error) {
        if (!reportedFailure) {
          toast.error(t("maintenance.toast.failed_to_create"));
          reportedFailure = true;
        }
        continue;
      }
      succeeded += 1;
    }

    if (succeeded > 0) {
      if (outcomes.some(outcome => outcome.kind === "queued")) {
        toast.success(t("offline.maintenance.saved_locally"));
      }
      closeDialog(DialogID.EditMaintenance, true);
    }
  }

  async function editEntry() {
    if (!entry.id || !currentMaintenanceEntry) {
      return;
    }

    const outcome = await writes.updateEntry(currentMaintenanceEntry, formValues());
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
    closeDialog(DialogID.EditMaintenance, true);
  }

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.EditMaintenance, params => {
      switch (params.type) {
        case "create":
          currentMaintenanceEntry = null;
          entry.id = null;
          entry.name = "";
          entry.completedDate = "";
          entry.scheduledDate = "";
          entry.description = "";
          entry.cost = "";
          entry.itemIds = typeof params.itemId === "string" ? [params.itemId] : (params.itemId ?? []);
          break;
        case "update":
          currentMaintenanceEntry = params.maintenanceEntry as MaintenanceEntryWithDetails;
          entry.id = params.maintenanceEntry.id;
          entry.name = params.maintenanceEntry.name;
          // Backend already returns YYYY-MM-DD via types.Date — keep as string
          // so JSON.stringify never converts to a UTC instant.
          entry.completedDate = (params.maintenanceEntry.completedDate as string) ?? "";
          entry.scheduledDate = (params.maintenanceEntry.scheduledDate as string) ?? "";
          entry.description = params.maintenanceEntry.description;
          entry.cost = params.maintenanceEntry.cost;
          entry.itemIds = null;
          break;
        case "duplicate":
          currentMaintenanceEntry = null;
          entry.id = null;
          entry.name = params.maintenanceEntry.name;
          entry.completedDate = "";
          entry.scheduledDate = "";
          entry.description = params.maintenanceEntry.description;
          entry.cost = params.maintenanceEntry.cost;
          entry.itemIds = [
            typeof params.itemId === "string"
              ? params.itemId
              : ((params.maintenanceEntry as MaintenanceEntryWithDetails).itemID ?? ""),
          ].filter(Boolean);
          break;
      }
    });

    onUnmounted(cleanup);
  });
</script>
