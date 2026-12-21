<script setup lang="ts">
  import { onUnmounted, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import MdiImageOffOutline from "~icons/mdi/image-off-outline";
  import { useOfflineCollectionFiles } from "~/composables/use-offline-collection-files";

  const props = defineProps<{
    offlineLocal?: boolean;
    collectionId?: string | null;
    thumbnailId?: string | null;
    fallbackSrc?: string;
    alt?: string;
    imgClass?: string;
  }>();

  const { t } = useI18n();
  const offlineFiles = useOfflineCollectionFiles(() =>
    props.offlineLocal && props.collectionId ? props.collectionId : null
  );
  const localUrl = ref<string | null>(null);

  function revokeLocalUrl() {
    if (localUrl.value) {
      URL.revokeObjectURL(localUrl.value);
      localUrl.value = null;
    }
  }

  async function loadLocalThumbnail() {
    if (!props.offlineLocal) {
      revokeLocalUrl();
      return;
    }
    const id = props.thumbnailId;
    const collectionId = props.collectionId;
    const client = offlineFiles.client.value;
    if (!id || !collectionId || !client) {
      revokeLocalUrl();
      return;
    }
    const committed = offlineFiles.committedFiles.value.some(file => file.fileId === id);
    if (!committed) {
      revokeLocalUrl();
      return;
    }
    const stored = await client.getFile(collectionId, id).catch(() => null);
    if (!stored || props.thumbnailId !== id || props.collectionId !== collectionId) {
      return;
    }
    revokeLocalUrl();
    localUrl.value = URL.createObjectURL(stored.blob);
  }

  watch(
    () => [
      props.offlineLocal,
      props.collectionId,
      props.thumbnailId,
      offlineFiles.committedFiles.value.map(file => file.fileId).join(","),
    ],
    () => {
      void loadLocalThumbnail();
    },
    { immediate: true }
  );

  onUnmounted(revokeLocalUrl);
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
