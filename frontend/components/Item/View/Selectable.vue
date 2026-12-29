<script setup lang="ts">
  import type { ViewType } from "~~/composables/use-preferences";
  import type { EntitySummary } from "~~/lib/api/types/data-contracts";
  import { useMediaQuery } from "@vueuse/core";
  import MdiCardTextOutline from "~icons/mdi/card-text-outline";
  import MdiTable from "~icons/mdi/table";
  import MdiSelectSearch from "~icons/mdi/select-search";
  import { Badge } from "@/components/ui/badge";
  import { Button, ButtonGroup } from "@/components/ui/button";
  import BaseSectionHeader from "@/components/Base/SectionHeader.vue";
  import DataTable from "./table/data-table.vue";
  import { makeColumns } from "./table/columns";
  import { useI18n } from "vue-i18n";
  import type { Pagination } from "./pagination";
  import MaintenanceEditModal from "@/components/Maintenance/EditModal.vue";
  import ItemChangeDetails from "./ItemChangeDetails.vue";
  import EntityBatchResultPanel from "~/components/Entity/BatchResultPanel.vue";

  const props = defineProps<{
    view?: ViewType;
    items: EntitySummary[];
    locationFlatTree?: FlatTreeItem[];
    pagination?: Pagination;
    disableSort?: boolean;
    title?: string;
    quantityOnCover?: boolean;
  }>();

  const emit = defineEmits<{
    (e: "refresh"): void;
  }>();

  const preferences = useViewPreferences();
  const offline = useOfflineMode();
  const isReadOnly = computed(() => offline.isReadOnly.value);
  const isMobile = useMediaQuery("(max-width: 767px)");
  const { t } = useI18n();
  const columns = computed(() =>
    makeColumns({
      t,
      refresh: () => emit("refresh"),
      disableSort: props.disableSort,
    }).filter(column => !isReadOnly.value || column.id !== "select")
  );

  const viewSet = computed(() => {
    return !!props.view;
  });

  const itemView = computed(() => {
    return props.view ?? preferences.value.itemDisplayView;
  });

  function setViewPreference(view: ViewType) {
    preferences.value.itemDisplayView = view;
  }

  const externalPagination = computed(() => !!props.pagination);
  const showMobileEmpty = computed(() => isMobile.value && props.items.length === 0);
</script>

<template>
  <section>
    <MaintenanceEditModal />
    <ItemChangeDetails />
    <EntityBatchResultPanel />

    <BaseSectionHeader
      class="flex min-w-0 flex-nowrap items-center justify-between gap-2 md:flex-wrap"
      :class="{ 'mb-2 mt-4': !externalPagination }"
    >
      <div class="flex gap-2 text-nowrap">
        {{ title ? title : $t("components.item.view.selectable.items") }}
        <Badge v-if="!externalPagination">
          {{ items.length }}
        </Badge>
        <Badge v-else class="md:hidden">
          {{ pagination?.totalSize ?? 0 }}
        </Badge>
      </div>
      <template #subtitle>
        <div
          id="selectable-subtitle"
          class="hidden grow items-center px-2"
          :class="{ 'md:flex': preferences.quickActions.enabled }"
        />
      </template>
      <template #description>
        <div class="flex items-center gap-2">
          <div
            v-if="!viewSet"
            class="min-w-0 max-w-full"
            :class="{ 'max-md:hidden': items.length === 0 }"
            data-testid="item-view-toggle"
          >
            <ButtonGroup class="hidden max-w-full flex-wrap md:inline-flex">
              <Button
                size="sm"
                :variant="itemView === 'card' ? 'default' : 'outline'"
                @click="setViewPreference('card')"
              >
                <MdiCardTextOutline class="size-5" />
                {{ $t("components.item.view.selectable.card") }}
              </Button>
              <Button
                size="sm"
                :variant="itemView === 'table' ? 'default' : 'outline'"
                @click="setViewPreference('table')"
              >
                <MdiTable class="size-5" />
                {{ $t("components.item.view.selectable.table") }}
              </Button>
            </ButtonGroup>
            <ButtonGroup class="inline-flex md:hidden">
              <Button
                size="icon"
                class="size-10 p-0"
                :variant="itemView === 'card' ? 'default' : 'outline'"
                :aria-label="$t('components.item.view.selectable.card')"
                :aria-pressed="itemView === 'card'"
                @click="setViewPreference('card')"
              >
                <MdiCardTextOutline class="size-5" />
              </Button>
              <Button
                size="icon"
                class="size-10 p-0"
                :variant="itemView === 'table' ? 'default' : 'outline'"
                :aria-label="$t('components.item.view.selectable.table')"
                :aria-pressed="itemView === 'table'"
                @click="setViewPreference('table')"
              >
                <MdiTable class="size-5" />
              </Button>
            </ButtonGroup>
          </div>
          <div v-show="items.length > 0" id="selectable-mobile-menu" class="md:hidden" />
        </div>
      </template>
    </BaseSectionHeader>

    <p
      v-if="externalPagination && pagination!.totalSize > 0"
      class="mb-4 hidden items-center text-base font-medium md:flex"
    >
      {{ $t("items.results", { total: pagination!.totalSize }) }}
      <span class="ml-auto text-base">
        {{
          $t("items.pages", {
            page: pagination!.page,
            totalPages: Math.ceil(pagination!.totalSize / pagination!.pageSize),
          })
        }}
      </span>
    </p>

    <div v-if="showMobileEmpty">
      <slot name="empty">
        <div class="flex flex-col items-center gap-2 rounded-lg border border-dashed bg-card/40 px-4 py-8 text-center">
          <MdiSelectSearch class="size-10" />
          <p class="text-sm">{{ $t("items.no_results") }}</p>
        </div>
      </slot>
    </div>

    <DataTable
      v-else
      :view="itemView"
      :columns="preferences.quickActions.enabled ? columns : columns.filter(c => c.enableHiding !== false)"
      :data="items"
      :location-flat-tree="locationFlatTree"
      :external-pagination="pagination"
      :quantity-on-cover="quantityOnCover"
      @refresh="$emit('refresh')"
    />
  </section>
</template>

<style scoped></style>
