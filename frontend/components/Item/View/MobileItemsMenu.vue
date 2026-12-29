<script setup lang="ts">
  import type { Table as TableType } from "@tanstack/vue-table";
  import type { EntitySummary } from "~/lib/api/types/data-contracts";
  import { MoreHorizontal } from "lucide-vue-next";
  import { useI18n } from "vue-i18n";
  import { Button } from "@/components/ui/button";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
  } from "@/components/ui/dropdown-menu";
  import { DialogID, useDialog } from "@/components/ui/dialog-provider/utils";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useViewPreferences } from "~/composables/use-preferences";

  const props = defineProps<{
    table: TableType<EntitySummary>;
  }>();

  const { t } = useI18n();
  const { openDialog } = useDialog();
  const offline = useOfflineMode();
  const preferences = useViewPreferences();

  const canBulkEdit = computed(() => !offline.isReadOnly.value && preferences.value.quickActions.enabled);
  const allSelected = computed(() => props.table.getIsAllPageRowsSelected());

  function toggleSelectAll() {
    if (allSelected.value) {
      props.table.resetRowSelection();
      return;
    }
    props.table.toggleAllPageRowsSelected(true);
  }
</script>

<template>
  <DropdownMenu :modal="false">
    <DropdownMenuTrigger as-child>
      <Button
        variant="outline"
        size="icon"
        class="size-10 p-0"
        data-testid="mobile-items-menu"
        :aria-label="t('components.item.view.table.dropdown.open_menu')"
      >
        <MoreHorizontal class="size-5" />
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end" class="w-56">
      <DropdownMenuItem data-testid="mobile-items-settings" @click="openDialog(DialogID.ItemTableSettings)">
        {{ t("components.item.view.table.display_settings") }}
      </DropdownMenuItem>
      <template v-if="canBulkEdit">
        <DropdownMenuSeparator />
        <DropdownMenuItem data-testid="mobile-items-toggle-all" @click="toggleSelectAll">
          {{
            allSelected
              ? t("components.item.view.table.clear_selection")
              : t("components.item.view.selectable.select_all")
          }}
        </DropdownMenuItem>
      </template>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
