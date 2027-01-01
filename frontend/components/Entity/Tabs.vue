<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import { Button } from "@/components/ui/button";
  import { cn } from "@/lib/utils";
  import { isEntityTabActive, type EntityTab } from "~/lib/entity-tabs";

  const props = defineProps<{
    tabs: EntityTab[];
  }>();

  const { t } = useI18n();
  const route = useRoute();

  const activeTabId = computed(() => props.tabs.find(tab => isEntityTabActive(route.path, tab.to))?.id);

  function tabClass(index: number): string {
    const isLastOddTab = props.tabs.length % 2 === 1 && index === props.tabs.length - 1;
    return cn(
      "h-auto min-h-10 w-full min-w-0 whitespace-normal break-words rounded-md px-3 py-2 text-center text-sm leading-snug",
      "sm:h-8 sm:min-h-8 sm:w-auto sm:whitespace-nowrap sm:px-3 sm:py-0 sm:text-xs sm:leading-4",
      isLastOddTab && "col-span-2"
    );
  }
</script>

<template>
  <nav :aria-label="t('entity.tabs.label')" data-testid="entity-tabs" class="min-w-0 max-w-full">
    <div
      class="grid grid-cols-2 gap-2 sm:inline-flex sm:flex-nowrap sm:items-center sm:gap-0 sm:rounded-lg sm:[&>[data-button=true]:first-child]:rounded-l-lg sm:[&>[data-button=true]:last-child]:rounded-r-lg sm:[&>[data-button=true]]:rounded-none"
    >
      <Button
        v-for="(tab, index) in tabs"
        :key="tab.id"
        as-child
        :variant="activeTabId === tab.id ? 'default' : 'outline'"
        size="sm"
        :class="tabClass(index)"
      >
        <NuxtLink :to="tab.to" :aria-current="activeTabId === tab.id ? 'page' : undefined" :data-tab-id="tab.id">
          {{ t(tab.labelKey) }}
        </NuxtLink>
      </Button>
    </div>
  </nav>
</template>
