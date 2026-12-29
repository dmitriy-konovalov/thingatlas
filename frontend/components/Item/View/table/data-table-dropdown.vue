<script setup lang="ts">
  import { ChevronDown, MoreHorizontal } from "lucide-vue-next";
  import { Button } from "@/components/ui/button";
  import { cn } from "@/lib/utils";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuTrigger,
    DropdownMenuSeparator,
  } from "@/components/ui/dropdown-menu";
  import type { EntitySummary } from "~/lib/api/types/data-contracts";
  import type { Column, Row, Table } from "@tanstack/vue-table";
  import { useI18n } from "vue-i18n";
  import { toast } from "~/components/ui/sonner";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import { formatValueAsCsvField } from "~/lib/utils";
  import { HOMEBOX_TIPS_MULTI_TAB } from "~/lib/docs-links";
  import { useDocsLinks } from "~/composables/use-docs-links";
  import { commercialErrorMessageKey } from "~/lib/api/growth-errors";
  import { useEntityActions } from "~/composables/use-entity-actions";

  const { t } = useI18n();
  const api = useUserApi();
  const offline = useOfflineMode();
  const entityActions = useEntityActions();
  const isReadOnly = computed(() => offline.isReadOnly.value);
  const confirm = useConfirm();
  const preferences = useViewPreferences();
  const { openDialog } = useDialog();
  const { docsLink } = useDocsLinks();

  const props = defineProps<{
    item?: EntitySummary;
    multi?: {
      items: Row<EntitySummary>[];
      columns: Column<EntitySummary>[];
    };
    view: "table" | "card";
    table: Table<EntitySummary>;
    label?: string;
    triggerVariant?: "default" | "outline" | "ghost" | "secondary";
    triggerTestId?: string;
  }>();

  const emit = defineEmits<{
    (e: "expand"): void;
    (e: "refresh"): void;
  }>();

  const resetSelection = () => {
    props.table.resetRowSelection();
    props.table.resetExpanded();
    emit("refresh");
  };

  const openMultiTab = async (items: EntitySummary[]) => {
    if (!preferences.value.shownMultiTabWarning) {
      // TODO: add warning with link to docs and just improve this
      const { isCanceled } = await confirm.open({
        message: t("components.item.view.table.dropdown.open_multi_tab_warning"),
        href: docsLink(HOMEBOX_TIPS_MULTI_TAB),
      });
      if (isCanceled) {
        return;
      }
      preferences.value.shownMultiTabWarning = true;
    }

    items.forEach(item => window.open(`/${item.entityType?.isLocation ? "location" : "item"}/${item.id}`, "_blank"));
  };

  const downloadCsv = (items: Row<EntitySummary>[], columns: Column<EntitySummary>[]) => {
    // get enabled columns
    const enabledColumns = columns.filter(c => c.id !== undefined && c.getIsVisible() && c.getCanHide()).map(c => c.id);

    // create CSV header (escaped)
    const header = enabledColumns.map(formatValueAsCsvField).join(",");

    // map each item to a row matching enabled columns order, escaping each field
    const rows = items.map(item =>
      enabledColumns.map(col => formatValueAsCsvField(item.original[col as keyof EntitySummary])).join(",")
    );

    const csv = [header, ...rows].join("\n");
    const blob = new Blob([csv], { type: "text/csv" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "items.csv";
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  };

  const downloadJson = (items: Row<EntitySummary>[], columns: Column<EntitySummary>[]) => {
    // get enabled columns
    const enabledColumns = columns.filter(c => c.id !== undefined && c.getIsVisible() && c.getCanHide()).map(c => c.id);

    // map each item to an object with only enabled columns
    const data = items.map(item => {
      const obj: Record<string, unknown> = {};
      enabledColumns.forEach(col => {
        obj[col] = item.original[col as keyof EntitySummary] ?? null;
      });
      return obj;
    });

    const exportObj = {
      headers: enabledColumns,
      data,
    };

    const json = JSON.stringify(exportObj, null, 2);
    const blob = new Blob([json], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "items.json";
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  };

  const deleteItemsOnline = async (ids: string[]) => {
    // Process deletions sequentially to avoid database locking issues with concurrent write transactions
    for (const id of ids) {
      try {
        const { error } = await api.items.delete(id);
        if (error) {
          toast.error(t("components.item.view.table.dropdown.error_deleting"));
        }
      } catch (err) {
        toast.error(t("components.item.view.table.dropdown.error_deleting"));
        console.error(err);
      }
    }
  };

  const deleteItems = async (ids: string[]) => {
    if (isReadOnly.value) {
      return;
    }
    const frozenIds = [...ids];
    const { isCanceled } = await confirm.open(t("components.item.view.table.dropdown.delete_confirmation"));

    if (isCanceled) {
      return;
    }

    if (!props.multi && frozenIds.length === 1) {
      const outcome = await entityActions.deleteEntity(frozenIds[0]!, {
        onlineFallback: () => api.items.delete(frozenIds[0]!),
      });
      if (outcome.kind === "failed") {
        toast.error(t("components.item.view.table.dropdown.error_deleting"));
        return;
      }
      if (outcome.kind === "online") {
        const response = outcome.result as Awaited<ReturnType<typeof api.items.delete>>;
        if (response.error) {
          toast.error(t("components.item.view.table.dropdown.error_deleting"));
          return;
        }
      } else if (outcome.kind === "queued") {
        toast.success(t("offline.batch.saved"));
      }
      resetSelection();
      return;
    }

    const outcome = await entityActions.runBatch(
      frozenIds,
      { kind: "delete" },
      { onlineFallback: () => deleteItemsOnline(frozenIds) }
    );
    if (outcome.kind === "failed") {
      toast.error(t("offline.batch.failed"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.batch.saved_count", { count: outcome.saved }));
    }
    resetSelection();
  };

  const duplicateItemsOnline = async (ids: string[]) => {
    // Process items sequentially to avoid database locking issues
    // SQLite (and other single-writer databases) can experience lock contention
    // when multiple transactions try to write simultaneously
    for (const id of ids) {
      try {
        const { error, status, data } = await api.items.duplicate(id, {
          copyMaintenance: preferences.value.duplicateSettings.copyMaintenance,
          copyAttachments: preferences.value.duplicateSettings.copyAttachments,
          copyCustomFields: preferences.value.duplicateSettings.copyCustomFields,
          copyPrefix: preferences.value.duplicateSettings.copyPrefixOverride ?? t("items.duplicate.prefix"),
        });
        if (error) {
          const messageKey = commercialErrorMessageKey(status, data);
          if (messageKey) {
            // The rest of the selection would hit the same limit.
            toast.error(t(messageKey));
            break;
          }
        }
      } catch (err) {
        toast.error(t("components.item.view.table.dropdown.error_duplicating"));
        console.error(err);
      }
    }
  };

  const duplicateItems = async (ids: string[]) => {
    if (isReadOnly.value) {
      return;
    }
    const frozenIds = [...ids];
    const duplicateOptions = {
      copyMaintenance: preferences.value.duplicateSettings.copyMaintenance,
      copyAttachments: preferences.value.duplicateSettings.copyAttachments,
      copyCustomFields: preferences.value.duplicateSettings.copyCustomFields,
      copyPrefix: preferences.value.duplicateSettings.copyPrefixOverride ?? t("items.duplicate.prefix"),
    };
    if (!props.multi && frozenIds.length === 1) {
      const outcome = await entityActions.duplicateEntity(frozenIds[0]!, duplicateOptions, {
        onlineFallback: () => api.items.duplicate(frozenIds[0]!, duplicateOptions),
      });
      if (outcome.kind === "failed") {
        toast.error(t("components.item.view.table.dropdown.error_duplicating"));
        return;
      }
      if (outcome.kind === "queued") {
        toast.success(t("offline.batch.saved"));
      } else if (outcome.kind === "online") {
        const response = outcome.result as Awaited<ReturnType<typeof api.items.duplicate>>;
        if (response.error) {
          const messageKey = commercialErrorMessageKey(response.status, response.data);
          toast.error(t(messageKey ?? "components.item.view.table.dropdown.error_duplicating"));
          return;
        }
      }
      resetSelection();
      return;
    }

    const outcome = await entityActions.runBatch(
      frozenIds,
      { kind: "duplicate", values: {} },
      {
        copyPrefix: duplicateOptions.copyPrefix,
        copyAttachments: duplicateOptions.copyAttachments,
        copyMaintenance: duplicateOptions.copyMaintenance,
        copyCustomFields: duplicateOptions.copyCustomFields,
        onlineFallback: () => duplicateItemsOnline(frozenIds),
      }
    );
    if (outcome.kind === "failed") {
      toast.error(t("offline.batch.failed"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.batch.saved_count", { count: outcome.saved }));
    }
    resetSelection();
  };
</script>

<template>
  <DropdownMenu :modal="false">
    <DropdownMenuTrigger as-child>
      <Button
        :variant="triggerVariant ?? (view === 'table' ? 'ghost' : 'outline')"
        :data-testid="triggerTestId"
        :class="cn(label ? 'h-10 px-2.5 text-xs' : 'size-8 p-0 hover:bg-primary hover:text-primary-foreground')"
      >
        <template v-if="label">
          {{ label }}
          <ChevronDown class="size-4" />
        </template>
        <template v-else>
          <span class="sr-only">{{ t("components.item.view.table.dropdown.open_menu") }}</span>
          <MoreHorizontal class="size-4" />
        </template>
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end" class="max-w-[calc(100vw-1rem)]">
      <DropdownMenuLabel>{{ t("components.item.view.table.dropdown.actions") }}</DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuItem v-if="item" as-child>
        <NuxtLink :to="`/${item.entityType?.isLocation ? 'location' : 'item'}/${item.id}`" class="hover:underline">
          {{ t("components.item.view.table.dropdown.view_item") }}
        </NuxtLink>
      </DropdownMenuItem>
      <DropdownMenuItem v-if="multi" @click="openMultiTab(multi.items.map(row => row.original))">
        {{ t("components.item.view.table.dropdown.view_items") }}
      </DropdownMenuItem>
      <DropdownMenuItem v-if="view === 'table'" @click="$emit('expand')">
        {{ t("components.item.view.table.dropdown.toggle_expand") }}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <!-- change location -->
      <DropdownMenuItem
        :disabled="isReadOnly"
        @click="
          openDialog(DialogID.ItemChangeDetails, {
            params: { items: multi ? multi.items.map(row => row.original) : [item!], changeLocation: true },
            onClose: result => {
              if (result) {
                toast.success(t('components.item.view.table.dropdown.change_location_success'));
                resetSelection();
              }
            },
          })
        "
      >
        {{ t("components.item.view.table.dropdown.change_location") }}
      </DropdownMenuItem>
      <!-- change tags -->
      <DropdownMenuItem
        :disabled="isReadOnly"
        @click="
          openDialog(DialogID.ItemChangeDetails, {
            params: {
              items: multi ? multi.items.map(row => row.original) : [item!],
              addTags: true,
              removeTags: true,
            },
            onClose: result => {
              if (result) {
                toast.success(t('components.item.view.table.dropdown.change_tags_success'));
                resetSelection();
              }
            },
          })
        "
      >
        {{ t("components.item.view.table.dropdown.change_tags") }}
      </DropdownMenuItem>
      <!-- maintenance -->
      <DropdownMenuItem
        :disabled="isReadOnly"
        @click="
          openDialog(DialogID.EditMaintenance, {
            params: { type: 'create', itemId: multi ? multi.items.map(row => row.original.id) : item!.id },
            onClose: result => {
              if (result) {
                toast.success(t('components.item.view.table.dropdown.create_maintenance_success'));
              }
            },
          })
        "
      >
        {{
          multi
            ? t("components.item.view.table.dropdown.create_maintenance_selected")
            : t("components.item.view.table.dropdown.create_maintenance_item")
        }}
      </DropdownMenuItem>
      <!-- duplicate -->
      <DropdownMenuItem
        :disabled="isReadOnly"
        @click="duplicateItems(multi ? multi.items.map(row => row.original.id) : [item!.id])"
      >
        {{
          multi
            ? t("components.item.view.table.dropdown.duplicate_selected")
            : t("components.item.view.table.dropdown.duplicate_item")
        }}
      </DropdownMenuItem>
      <!-- delete -->
      <DropdownMenuItem
        :disabled="isReadOnly"
        @click="deleteItems(multi ? multi.items.map(row => row.original.id) : [item!.id])"
      >
        {{
          multi
            ? t("components.item.view.table.dropdown.delete_selected")
            : t("components.item.view.table.dropdown.delete_item")
        }}
      </DropdownMenuItem>
      <!-- download -->
      <DropdownMenuSeparator v-if="multi && view === 'table'" />
      <DropdownMenuItem v-if="multi && view === 'table'" @click="downloadCsv(multi.items, multi.columns)">
        {{ t("components.item.view.table.dropdown.download_csv") }}
      </DropdownMenuItem>
      <DropdownMenuItem v-if="multi && view === 'table'" @click="downloadJson(multi.items, multi.columns)">
        {{ t("components.item.view.table.dropdown.download_json") }}
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
