<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { Dialog, DialogContent } from "@/components/ui/dialog";
  import { Button, buttonVariants } from "@/components/ui/button";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import { useConfirm } from "@/composables/use-confirm";
  import { toast } from "@/components/ui/sonner";
  import MdiClose from "~icons/mdi/close";
  import MdiDownload from "~icons/mdi/download";
  import MdiDelete from "~icons/mdi/delete";
  import MdiImageOffOutline from "~icons/mdi/image-off-outline";

  const { t } = useI18n();
  const confirm = useConfirm();

  const { closeDialog, registerOpenDialogCallback } = useDialog();

  const api = useUserApi();
  const offline = useOfflineMode();
  const isReadOnly = computed(() => offline.isReadOnly.value);

  const image = reactive<{
    attachmentId: string;
    itemId: string;
    originalSrc: string;
    originalType?: string;
    thumbnailSrc?: string;
    collectionId?: string;
    thumbnailId?: string;
    title?: string;
  }>({
    attachmentId: "",
    itemId: "",
    originalSrc: "",
  });

  const localThumbnailUrl = ref<string | null>(null);
  const localOriginalUrl = ref<string | null>(null);
  const localOriginalMissing = ref(false);
  const localLoading = ref(false);
  let localLoadToken = 0;

  function revokeLocalUrls() {
    if (localThumbnailUrl.value) {
      URL.revokeObjectURL(localThumbnailUrl.value);
      localThumbnailUrl.value = null;
    }
    if (localOriginalUrl.value) {
      URL.revokeObjectURL(localOriginalUrl.value);
      localOriginalUrl.value = null;
    }
  }

  async function loadLocalFiles() {
    const token = ++localLoadToken;
    revokeLocalUrls();
    localOriginalMissing.value = false;
    const collectionId = image.collectionId;
    const attachmentId = image.attachmentId;
    const thumbnailId = image.thumbnailId;
    const client = offline.getClient();
    if (!collectionId || !client || !attachmentId) {
      localLoading.value = false;
      return;
    }
    const isCurrent = () =>
      token === localLoadToken &&
      image.collectionId === collectionId &&
      image.attachmentId === attachmentId &&
      image.thumbnailId === thumbnailId;
    localLoading.value = true;
    try {
      let thumbnailUrl: string | null = null;
      if (thumbnailId) {
        const thumbnail = await client.getFile(collectionId, thumbnailId).catch(() => null);
        if (!isCurrent()) {
          return;
        }
        if (thumbnail) {
          thumbnailUrl = URL.createObjectURL(thumbnail.blob);
          localThumbnailUrl.value = thumbnailUrl;
        }
      }
      const original = await client.getFile(collectionId, attachmentId).catch(() => null);
      if (!isCurrent()) {
        if (thumbnailUrl) {
          URL.revokeObjectURL(thumbnailUrl);
        }
        return;
      }
      if (original) {
        localOriginalUrl.value = URL.createObjectURL(original.blob);
      } else {
        localOriginalMissing.value = true;
      }
    } finally {
      if (token === localLoadToken) {
        localLoading.value = false;
      }
    }
  }

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.ItemImage, params => {
      image.attachmentId = params.attachmentId;
      image.itemId = params.itemId;
      image.collectionId = undefined;
      image.thumbnailId = undefined;
      image.title = undefined;
      localLoadToken += 1;
      revokeLocalUrls();
      localOriginalMissing.value = false;
      if (params.type === "preloaded") {
        image.originalSrc = params.originalSrc;
        image.originalType = params.originalType;
        image.thumbnailSrc = params.thumbnailSrc;
        image.collectionId = params.collectionId;
        image.thumbnailId = params.thumbnailId;
        image.title = params.title;
        if (params.collectionId) {
          void loadLocalFiles();
        }
      } else if (params.type === "attachment") {
        image.originalSrc = api.authURL(`/entities/${params.itemId}/attachments/${params.attachmentId}`);
        image.originalType = params.mimeType;
        image.thumbnailSrc = params.thumbnailId
          ? api.authURL(`/entities/${params.itemId}/attachments/${params.thumbnailId}`)
          : image.originalSrc;
      }
    });

    onUnmounted(() => {
      localLoadToken += 1;
      cleanup();
      revokeLocalUrls();
    });
  });

  watch(
    () => offline.state.value,
    next => {
      if (image.collectionId && next && next.collectionId === image.collectionId) {
        void loadLocalFiles();
      }
    }
  );

  function closeImage() {
    localLoadToken += 1;
    closeDialog(DialogID.ItemImage);
    revokeLocalUrls();
    image.originalSrc = "";
    image.collectionId = undefined;
    image.attachmentId = "";
    image.itemId = "";
  }

  async function deleteAttachment() {
    const confirmed = await confirm.open(t("items.delete_attachment_confirm"));

    if (confirmed.isCanceled) {
      return;
    }

    const { error } = await api.items.attachments.delete(image.itemId, image.attachmentId);

    if (error) {
      toast.error(t("items.toast.failed_delete_attachment"));
      return;
    }

    closeDialog(DialogID.ItemImage, {
      action: "delete",
      id: image.attachmentId,
    });
    toast.success(t("items.toast.attachment_deleted"));
  }
</script>

<template>
  <Dialog :dialog-id="DialogID.ItemImage">
    <DialogContent
      class="max-h-[90svh] w-auto max-w-[min(calc(100vw_-_1rem),32rem)] border-transparent bg-transparent p-0 md:max-w-lg"
      disable-close
    >
      <template v-if="image.collectionId">
        <div
          v-if="localThumbnailUrl || localOriginalUrl"
          class="relative flex flex-col items-center gap-2 rounded bg-card p-2"
          data-testid="offline-image-dialog"
        >
          <img
            :src="localThumbnailUrl || localOriginalUrl || ''"
            :alt="image.title || 'attachment image'"
            class="min-w-64 max-w-[min(calc(100vw_-_1rem),32rem)] md:w-auto md:max-w-lg"
          />
          <p
            v-if="localOriginalMissing"
            class="px-4 pb-1 text-center text-sm text-muted-foreground"
            data-testid="offline-original-missing"
          >
            {{ $t("offline.attachments.original_not_saved") }}
          </p>
        </div>
        <div
          v-else
          class="flex min-h-64 w-[min(calc(100vw_-_1rem),32rem)] flex-col items-center justify-center gap-2 rounded bg-card p-8 text-center text-sm text-muted-foreground"
          data-testid="offline-image-placeholder"
        >
          <MdiImageOffOutline class="size-10" />
          <span>
            {{ localLoading ? $t("offline.attachments.downloading") : $t("offline.attachments.unprepared") }}
          </span>
        </div>
        <a
          v-if="localOriginalUrl"
          :class="buttonVariants({ size: 'icon' })"
          :href="localOriginalUrl"
          :download="image.title || 'attachment'"
          class="absolute right-11 top-1"
          data-testid="offline-image-download"
        >
          <MdiDownload />
        </a>
        <Button size="icon" class="absolute right-1 top-1" data-testid="offline-image-close" @click="closeImage">
          <MdiClose />
        </Button>
      </template>
      <template v-else>
        <picture>
          <source :srcset="image.originalSrc" :type="image.originalType" />
          <img
            :src="image.thumbnailSrc"
            alt="attachment image"
            class="min-w-64 max-w-[min(calc(100vw_-_1rem),32rem)] md:w-auto md:max-w-lg"
          />
        </picture>
        <Button
          v-if="!isReadOnly"
          variant="destructive"
          size="icon"
          class="absolute right-[84px] top-1"
          @click="deleteAttachment"
        >
          <MdiDelete />
        </Button>
        <a :class="buttonVariants({ size: 'icon' })" :href="image.originalSrc" download class="absolute right-11 top-1">
          <MdiDownload />
        </a>
        <Button size="icon" class="absolute right-1 top-1" @click="closeImage">
          <MdiClose />
        </Button>
      </template>
    </DialogContent>
  </Dialog>
</template>
