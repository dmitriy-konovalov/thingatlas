<script setup lang="ts">
  import type { Table as TableType } from "@tanstack/vue-table";
  import type { EntitySummary } from "~/lib/api/types/data-contracts";
  import { ChevronLeft, ChevronRight, X } from "lucide-vue-next";
  import { useI18n } from "vue-i18n";
  import { Button } from "@/components/ui/button";
  import { Checkbox } from "@/components/ui/checkbox";
  import type { Pagination as PaginationType } from "./pagination";
  import DataTableDropdown from "./table/data-table-dropdown.vue";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useViewPreferences } from "~/composables/use-preferences";

  const props = defineProps<{
    table: TableType<EntitySummary>;
    dataLength: number;
    view: "table" | "card";
    externalPagination?: PaginationType;
  }>();

  const emit = defineEmits<{
    (e: "refresh"): void;
  }>();

  const { t } = useI18n();
  const offline = useOfflineMode();
  const preferences = useViewPreferences();

  const canBulkEdit = computed(() => !offline.isReadOnly.value && preferences.value.quickActions.enabled);
  const selectedCount = computed(() => props.table.getFilteredSelectedRowModel().rows.length);

  const totalPages = computed(() => {
    if (props.externalPagination) {
      return Math.max(1, Math.ceil(props.externalPagination.totalSize / props.externalPagination.pageSize));
    }
    return Math.max(1, props.table.getPageCount());
  });

  const currentPage = computed(() => {
    if (props.externalPagination) {
      return props.externalPagination.page;
    }
    return props.table.getState().pagination.pageIndex + 1;
  });

  const showSelection = computed(() => canBulkEdit.value && selectedCount.value > 0);
  const showPager = computed(() => !showSelection.value && totalPages.value > 1);
  const visible = computed(() => props.dataLength > 0 && (showSelection.value || showPager.value));

  function setPage(page: number) {
    if (props.externalPagination) {
      if (page !== props.externalPagination.page) {
        props.table.resetRowSelection();
        props.table.resetExpanded();
      }
      props.externalPagination.setPage(page);
      return;
    }
    props.table.setPageIndex(page - 1);
  }

  function clearSelection() {
    props.table.resetRowSelection();
  }
</script>

<template>
  <div v-if="visible" aria-hidden="true" class="h-[calc(4.5rem+env(safe-area-inset-bottom))] md:hidden" />
  <div
    v-if="visible"
    class="fixed inset-x-4 bottom-[calc(env(safe-area-inset-bottom)+0.5rem)] z-30 rounded-xl border bg-card p-2 shadow-lg md:hidden"
    data-testid="mobile-items-dock"
  >
    <div v-if="showSelection" class="flex min-w-0 items-center gap-1.5">
      <Checkbox :model-value="true" class="pointer-events-none size-5" aria-hidden="true" />
      <span class="min-w-0 truncate text-sm font-medium" aria-live="polite" data-testid="mobile-items-selected-count">
        {{ t("components.item.view.table.selected_count", { count: selectedCount }) }}
      </span>
      <Button
        variant="ghost"
        size="icon"
        class="size-10 shrink-0"
        :aria-label="t('components.item.view.table.clear_selection')"
        data-testid="mobile-items-clear-selection"
        @click="clearSelection"
      >
        <X class="size-4" />
      </Button>
      <div class="grow" />
      <DataTableDropdown
        :multi="{ items: table.getSelectedRowModel().rows, columns: table.getAllColumns() }"
        :view="view"
        :table="table"
        :label="t('components.item.view.table.dropdown.actions')"
        trigger-variant="default"
        trigger-test-id="mobile-items-actions"
        @refresh="emit('refresh')"
      />
    </div>
    <div
      v-else
      class="flex items-center justify-center gap-3"
      role="group"
      :aria-label="t('items.pages', { page: currentPage, totalPages })"
    >
      <Button
        variant="outline"
        size="icon"
        class="size-10 p-0"
        :disabled="currentPage <= 1"
        :aria-label="t('items.prev_page')"
        data-testid="mobile-items-prev"
        @click="setPage(currentPage - 1)"
      >
        <ChevronLeft class="size-5" />
      </Button>
      <span
        class="min-w-12 text-center text-sm font-medium tabular-nums"
        aria-live="polite"
        data-testid="mobile-items-page"
      >
        {{ currentPage }} / {{ totalPages }}
      </span>
      <Button
        variant="outline"
        size="icon"
        class="size-10 p-0"
        :disabled="currentPage >= totalPages"
        :aria-label="t('items.next_page')"
        data-testid="mobile-items-next"
        @click="setPage(currentPage + 1)"
      >
        <ChevronRight class="size-5" />
      </Button>
    </div>
  </div>
</template>
