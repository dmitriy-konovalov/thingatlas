<script setup lang="ts">
  import EntityHistory from "~/components/Entity/History.vue";
  import EntityTabs from "~/components/Entity/Tabs.vue";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineRefresh } from "~/composables/use-offline-view-version";
  import { locationTabs } from "~/lib/entity-tabs";
  import MdiArrowLeft from "~icons/mdi/arrow-left";

  const route = useRoute();
  const reader = useCollectionReader();

  const locationId = computed<string>(() => route.params.id as string);
  const tabs = computed(() => locationTabs(locationId.value));

  const { data: location, refresh } = useAsyncData(locationId.value, async () => {
    const result = await reader.items.get(locationId.value);
    return result.error ? null : result.data;
  });

  onMounted(() => {
    void refresh();
  });

  useOfflineRefresh(
    () => refresh(),
    () => reader.getMode() !== "online"
  );
</script>

<template>
  <div class="min-w-0 space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <EntityTabs :tabs="tabs" class="w-full sm:w-auto" />
      <NuxtLink
        v-if="location"
        :to="`/location/${locationId}`"
        class="inline-flex min-w-0 items-center gap-1 text-sm text-muted-foreground hover:underline"
      >
        <MdiArrowLeft class="size-4 shrink-0" aria-hidden="true" />
        <span class="truncate">{{ location.name }}</span>
      </NuxtLink>
    </div>
    <EntityHistory :entity-id="locationId" />
  </div>
</template>
