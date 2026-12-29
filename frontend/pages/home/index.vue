<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { statCardData } from "./statistics";
  import { itemsTable } from "./table";
  import { useHomeData, type HomeSnapshot } from "~/composables/use-home-data";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useViewPreferences } from "~/composables/use-preferences";
  import { useOfflineViewVersion } from "~/composables/use-offline-view-version";
  import { ServerEvent, onServerEvent } from "~/composables/use-server-events";
  import BaseContainer from "@/components/Base/Container.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import { Button } from "@/components/ui/button";
  import Subtitle from "~/components/global/Subtitle.vue";
  import StatCard from "~/components/global/StatCard/StatCard.vue";
  import ItemCard from "~/components/Item/Card.vue";
  import LocationCard from "~/components/Location/Card.vue";
  import TagChip from "~/components/Tag/Chip.vue";
  import Table from "~/components/Item/View/Table.vue";

  const { t } = useI18n();

  definePageMeta({
    middleware: ["auth"],
  });
  useHead({
    title: () => t("menu.home"),
  });

  const breakpoints = useBreakpoints();
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const collectionKey = computed(() => offline.activeCollectionId.value ?? preferences.value.collectionId ?? "default");
  const initialCollectionKey = collectionKey.value;

  const { load } = useHomeData();
  const forceRefresh = ref(false);
  const stableSnapshot = ref<HomeSnapshot | null>(null);
  const { data: snapshot, refresh } = await useAsyncData(
    `home:${initialCollectionKey}`,
    async () => {
      try {
        const next = await load({ refresh: forceRefresh.value });
        stableSnapshot.value = next;
        return next;
      } catch (error) {
        if (stableSnapshot.value) {
          return stableSnapshot.value;
        }
        throw error;
      }
    },
    {
      deep: true,
    }
  );

  async function reload() {
    forceRefresh.value = true;
    try {
      await refresh();
    } finally {
      forceRefresh.value = false;
    }
  }

  const view = computed(() => {
    const data = snapshot.value;
    if (!data) {
      return null;
    }

    return {
      stats: statCardData(data.stats, {
        totalValue: t("home.total_value"),
        totalItems: t("home.total_items"),
        totalLocations: t("home.total_locations"),
        totalTags: t("home.total_tags"),
      }),
      items: itemsTable(data).items,
      locations: data.locations,
      tags: data.tags,
    };
  });

  const offlineVersion = useOfflineViewVersion();
  watch(offlineVersion, () => {
    if (collectionKey.value !== initialCollectionKey) {
      return;
    }
    void reload();
  });

  onServerEvent(ServerEvent.EntityMutation, () => {
    void reload();
  });
  onServerEvent(ServerEvent.TagMutation, () => {
    void reload();
  });
</script>

<template>
  <div>
    <BaseContainer class="flex flex-col gap-4">
      <template v-if="view">
        <section>
          <Subtitle> {{ $t("home.quick_statistics") }} </Subtitle>
          <div class="grid grid-cols-2 gap-2 md:grid-cols-4 md:gap-6">
            <StatCard
              v-for="(stat, i) in view.stats"
              :key="i"
              :title="stat.label"
              :value="stat.value"
              :type="stat.type"
            />
          </div>
        </section>

        <section>
          <Subtitle> {{ $t("home.recently_added") }} </Subtitle>

          <p v-if="view.items.length === 0" class="ml-2 text-sm">{{ $t("items.no_results") }}</p>
          <BaseCard v-else-if="breakpoints.lg">
            <Table :items="view.items" />
          </BaseCard>
          <div v-else class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <ItemCard v-for="item in view.items" :key="item.id" :item="item" />
          </div>
        </section>

        <section>
          <Subtitle> {{ $t("home.storage_locations") }} </Subtitle>
          <p v-if="view.locations.length === 0" class="ml-2 text-sm">{{ $t("locations.no_results") }}</p>
          <div v-else class="grid grid-cols-1 gap-4 sm:grid-cols-2 md:grid-cols-3">
            <LocationCard v-for="location in view.locations" :key="location.id" :location="location" />
          </div>
        </section>

        <section>
          <Subtitle> {{ $t("home.tags") }} </Subtitle>
          <p v-if="view.tags.length === 0" class="ml-2 text-sm">{{ $t("tags.no_results") }}</p>
          <div v-else class="flex flex-wrap gap-4">
            <TagChip v-for="tag in view.tags" :key="tag.id" size="lg" :tag="tag" class="shadow-md" />
          </div>
        </section>
      </template>

      <div
        v-else
        role="alert"
        data-testid="home-load-error"
        class="flex flex-col items-center gap-3 rounded-md border border-border bg-card p-8 text-center"
      >
        <p class="text-lg font-semibold">{{ $t("home.load_failed") }}</p>
        <Button data-testid="home-retry" @click="reload">{{ $t("home.retry") }}</Button>
      </div>
    </BaseContainer>
  </div>
</template>
