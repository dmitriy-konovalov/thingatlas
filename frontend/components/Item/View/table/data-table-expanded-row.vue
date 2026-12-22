<script setup lang="ts">
  import { computed } from "vue";
  import type { EntitySummary } from "~/lib/api/types/data-contracts";
  import TagChip from "@/components/Tag/Chip.vue";
  import Badge from "~/components/ui/badge/Badge.vue";
  import ItemCoverPlaceholder from "~/components/Item/CoverPlaceholder.vue";
  import { useOfflineStoredFileUrl } from "~/composables/use-offline-collection-files";

  const props = defineProps<{
    item: EntitySummary;
  }>();

  const location = computed(() => props.item.location ?? null);

  const itemTags = computed(() => {
    return useTagStore().withAncestors(props.item.tags);
  });

  const api = useUserApi();
  const offline = useOfflineMode();
  const offlineCollectionId = computed(() => offline.activeCollectionId.value ?? undefined);
  const offlineLocalRead = computed(() => {
    const state = offline.state.value;
    return Boolean(
      state &&
      state.principalActive &&
      state.saved &&
      state.readAvailable &&
      state.collectionId === offlineCollectionId.value &&
      offline.status.value !== "online"
    );
  });
  const localImageId = computed(() => props.item.thumbnailId ?? props.item.imageId ?? null);
  const localImageUrl = useOfflineStoredFileUrl({
    offlineLocal: offlineLocalRead,
    collectionId: offlineCollectionId,
    fileId: localImageId,
  });

  const imageUrl = computed(() => {
    if (!props.item.imageId) {
      return null;
    }
    if (offlineLocalRead.value) {
      return localImageUrl.value;
    }
    if (props.item.thumbnailId) {
      return api.authURL(`/entities/${props.item.id}/attachments/${props.item.thumbnailId}`);
    } else {
      return api.authURL(`/entities/${props.item.id}/attachments/${props.item.imageId}`);
    }
  });
</script>

<template>
  <div class="flex items-start gap-3">
    <div class="shrink-0">
      <img v-if="imageUrl" :src="imageUrl" class="size-32 rounded-lg bg-muted object-cover" />
      <ItemCoverPlaceholder v-else class="size-32 rounded-lg" />
    </div>
    <div class="flex min-w-0 flex-1 flex-col gap-2">
      <h2 class="truncate text-xl font-bold">{{ item.name }}</h2>
      <Badge class="w-min text-nowrap bg-secondary text-secondary-foreground hover:bg-secondary/70 hover:underline">
        <NuxtLink v-if="location" :to="`/location/${location.id}`">
          {{ location.name }}
        </NuxtLink>
      </Badge>
      <div class="flex flex-wrap gap-2">
        <TagChip v-for="tag in itemTags" :key="tag.id" :tag="tag" size="sm" :ancestors="tag.ancestors" />
      </div>
      <p class="whitespace-pre-line break-words text-sm text-muted-foreground">
        {{ item.description || $t("components.item.no_description") }}
      </p>
    </div>
  </div>
</template>
