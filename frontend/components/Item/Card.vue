<template>
  <Card class="item-card relative overflow-hidden" :class="{ 'item-card-selected': isSelected }">
    <div v-if="tableRow && !isReadOnly" class="absolute left-1 top-1 z-10">
      <Checkbox
        class="size-5 bg-accent hover:bg-background-accent"
        :model-value="tableRow.getIsSelected()"
        :aria-label="$t('components.item.view.selectable.select_card')"
        @update:model-value="tableRow.toggleSelected()"
      />
    </div>
    <NuxtLink :to="`/${item.entityType?.isLocation ? 'location' : 'item'}/${item.id}`">
      <div data-testid="item-card-cover" class="relative h-[200px]">
        <template v-if="imageUrl">
          <img
            v-if="objectContain"
            class="absolute h-[200px] w-full object-cover blur-md"
            loading="lazy"
            :src="imageUrl"
            alt=""
          />
          <img
            class="absolute h-[200px] w-full shadow-md"
            :class="objectContain ? 'object-contain' : 'object-cover'"
            loading="lazy"
            :src="imageUrl"
            :alt="item.name"
            data-testid="item-card-image"
          />
        </template>
        <ItemCoverPlaceholder v-else class="absolute inset-0 h-[200px] w-full" />
        <div v-if="item.parent" class="absolute inset-x-1 bottom-1">
          <Badge
            class="item-location-badge max-w-full text-wrap bg-secondary text-secondary-foreground hover:bg-secondary/70 hover:underline"
          >
            <NuxtLink v-if="item.parent" :to="`/location/${item.parent.id}`">
              {{ locationString }}
            </NuxtLink>
          </Badge>
        </div>
        <div v-if="quantityOnCover" class="absolute right-1 top-1 z-10">
          <TooltipProvider :delay-duration="0">
            <QuantityBadge :quantity="item.quantity" />
          </TooltipProvider>
        </div>
      </div>
      <div class="col-span-4 flex grow flex-col gap-y-1 p-4 pt-2">
        <h2 class="line-clamp-2 text-ellipsis text-wrap text-lg font-bold">{{ item.name }}</h2>
        <Separator class="mb-1" />
        <TooltipProvider v-if="item.insured || item.archived || !quantityOnCover" :delay-duration="0">
          <div data-testid="item-card-status" class="flex items-center gap-2">
            <Tooltip v-if="item.insured">
              <TooltipTrigger>
                <MdiShieldCheck class="size-5 text-primary" />
              </TooltipTrigger>
              <TooltipContent>
                {{ $t("global.insured") }}
              </TooltipContent>
            </Tooltip>
            <Tooltip v-if="item.archived">
              <TooltipTrigger>
                <MdiArchive class="size-5 text-destructive" />
              </TooltipTrigger>
              <TooltipContent>
                {{ $t("global.archived") }}
              </TooltipContent>
            </Tooltip>
            <template v-if="!quantityOnCover">
              <div class="grow" />
              <QuantityBadge :quantity="item.quantity" />
            </template>
          </div>
        </TooltipProvider>
        <Markdown class="mb-2 line-clamp-3 text-ellipsis" :source="item.description" />
        <div class="-mr-1 mt-auto flex flex-wrap justify-end gap-2">
          <TagChip v-for="tag in itemTags" :key="tag.id" :tag="tag" size="sm" :ancestors="tag.ancestors" />
        </div>
      </div>
    </NuxtLink>
  </Card>
</template>

<script setup lang="ts">
  import type { EntityOut, EntitySummary } from "~~/lib/api/types/data-contracts";
  import MdiShieldCheck from "~icons/mdi/shield-check";
  import MdiArchive from "~icons/mdi/archive";
  import { Badge } from "@/components/ui/badge";
  import { Card } from "@/components/ui/card";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { Separator } from "@/components/ui/separator";
  import Markdown from "@/components/global/Markdown.vue";
  import QuantityBadge from "~/components/Item/QuantityBadge.vue";
  import TagChip from "@/components/Tag/Chip.vue";
  import ItemCoverPlaceholder from "~/components/Item/CoverPlaceholder.vue";
  import { useOfflineStoredFileUrl } from "~/composables/use-offline-collection-files";
  import type { Row } from "@tanstack/vue-table";
  import { Checkbox } from "@/components/ui/checkbox";

  const api = useUserApi();
  const preferences = useViewPreferences();
  const offline = useOfflineMode();
  const isReadOnly = computed(() => offline.isReadOnly.value);

  const itemTags = computed(() => {
    return useTagStore().withAncestors(props.item.tags);
  });

  const props = defineProps({
    item: {
      type: Object as () => EntityOut | EntitySummary,
      required: true,
    },
    locationFlatTree: {
      type: Array as () => FlatTreeItem[],
      required: false,
      default: () => [],
    },
    tableRow: {
      type: Object as () => Row<EntitySummary>,
      required: false,
      default: () => null,
    },
    quantityOnCover: {
      type: Boolean,
      required: false,
      default: false,
    },
  });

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

  const isSelected = computed(() => props.tableRow?.getIsSelected() ?? false);

  const objectContain = computed(() => Boolean(imageUrl.value) && !preferences.value.legacyImageFit);

  const locationString = computed(
    () => props.locationFlatTree.find(l => l.id === props.item.parent?.id)?.treeString || props.item.parent?.name
  );
</script>

<style lang="css"></style>
