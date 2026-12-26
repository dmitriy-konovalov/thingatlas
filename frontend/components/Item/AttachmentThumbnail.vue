<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import MdiImageOffOutline from "~icons/mdi/image-off-outline";
  import { useOfflineStoredFileUrl } from "~/composables/use-offline-collection-files";

  const props = defineProps<{
    offlineLocal?: boolean;
    collectionId?: string | null;
    thumbnailId?: string | null;
    originalId?: string | null;
    fallbackSrc?: string;
    alt?: string;
    imgClass?: string;
  }>();

  const { t } = useI18n();
  const localUrl = useOfflineStoredFileUrl({
    offlineLocal: () => Boolean(props.offlineLocal),
    collectionId: () => props.collectionId,
    fileId: () => props.thumbnailId || props.originalId,
  });
</script>

<template>
  <template v-if="offlineLocal">
    <img
      v-if="localUrl"
      :src="localUrl"
      :alt="alt || t('items.photo')"
      :class="imgClass || 'max-h-[200px] rounded'"
      data-testid="offline-photo-thumbnail"
    />
    <div
      v-else
      :class="
        imgClass
          ? `${imgClass} flex items-center justify-center bg-muted text-muted-foreground`
          : 'flex h-[160px] w-[160px] max-w-full items-center justify-center rounded border border-dashed bg-muted text-muted-foreground'
      "
      role="img"
      :aria-label="t('offline.attachments.placeholder')"
      :title="t('offline.attachments.placeholder')"
      data-testid="offline-photo-placeholder"
    >
      <MdiImageOffOutline class="size-8" />
    </div>
  </template>
  <img
    v-else
    :src="fallbackSrc"
    :alt="alt || t('items.photo')"
    :class="imgClass || 'max-h-[200px] rounded'"
    loading="lazy"
  />
</template>
