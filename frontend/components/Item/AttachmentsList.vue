<template>
  <ul role="list" class="divide-y rounded-md border">
    <li
      v-for="attachment in attachments"
      :key="attachment.id"
      class="flex items-center justify-between py-3 pl-3 pr-4 text-sm"
      :data-testid="`attachment-row-${attachment.id}`"
    >
      <template v-if="isExternalURLAttachment(attachment)">
        <div class="flex w-0 flex-1 items-center">
          <MdiLinkVariant class="size-5 shrink-0 text-foreground/50" aria-hidden="true" />
          <a
            class="ml-2 w-0 flex-1 truncate text-primary underline"
            :href="attachment.path"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ attachment.title }}
          </a>
        </div>
        <div class="ml-4 flex shrink-0 gap-2">
          <TooltipProvider :delay-duration="0">
            <Tooltip>
              <TooltipTrigger as-child>
                <a
                  :class="buttonVariants({ size: 'icon' })"
                  :href="attachment.path"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <MdiOpenInNew />
                </a>
              </TooltipTrigger>
              <TooltipContent> {{ $t("components.item.attachments_list.open_new_tab") }} </TooltipContent>
            </Tooltip>
          </TooltipProvider>
        </div>
      </template>
      <template v-else>
        <div class="flex w-0 flex-1 items-center">
          <MdiPaperclip class="size-5 shrink-0 text-foreground/50" aria-hidden="true" />
          <span class="ml-2 w-0 flex-1 truncate"> {{ attachment.title }}</span>
          <span
            v-if="offlineLocal"
            class="ml-2 shrink-0 text-xs"
            :class="localStatus(attachment.id) === 'failed' ? 'text-destructive' : 'text-muted-foreground'"
            data-testid="offline-attachment-status"
            :data-status="localStatus(attachment.id)"
          >
            {{ localStatusLabel(attachment.id) }}
          </span>
        </div>
        <div class="ml-4 flex shrink-0 gap-2">
          <template v-if="offlineLocal">
            <TooltipProvider :delay-duration="0">
              <Tooltip>
                <TooltipTrigger as-child>
                  <Button
                    :class="buttonVariants({ size: 'icon' })"
                    :disabled="localStatus(attachment.id) !== 'ready'"
                    :aria-label="t('offline.attachments.download')"
                    :data-testid="`attachment-download-${attachment.id}`"
                    @click="openLocalAttachment(attachment, 'download')"
                  >
                    <MdiDownload />
                  </Button>
                </TooltipTrigger>
                <TooltipContent> {{ localStatusLabel(attachment.id) }} </TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger as-child>
                  <Button
                    :class="buttonVariants({ size: 'icon' })"
                    :disabled="localStatus(attachment.id) !== 'ready'"
                    :aria-label="t('offline.attachments.open')"
                    :data-testid="`attachment-open-${attachment.id}`"
                    @click="openLocalAttachment(attachment, 'open')"
                  >
                    <MdiOpenInNew />
                  </Button>
                </TooltipTrigger>
                <TooltipContent> {{ localStatusLabel(attachment.id) }} </TooltipContent>
              </Tooltip>
            </TooltipProvider>
          </template>
          <template v-else>
            <TooltipProvider :delay-duration="0">
              <Tooltip>
                <TooltipTrigger as-child>
                  <a
                    :class="buttonVariants({ size: 'icon' })"
                    :href="attachmentURL(attachment.id)"
                    :download="attachment.title"
                  >
                    <MdiDownload />
                  </a>
                </TooltipTrigger>
                <TooltipContent> {{ $t("components.item.attachments_list.download") }} </TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger as-child>
                  <a :class="buttonVariants({ size: 'icon' })" :href="attachmentURL(attachment.id)" target="_blank">
                    <MdiOpenInNew />
                  </a>
                </TooltipTrigger>
                <TooltipContent> {{ $t("components.item.attachments_list.open_new_tab") }} </TooltipContent>
              </Tooltip>
            </TooltipProvider>
          </template>
        </div>
      </template>
    </li>
  </ul>
</template>

<script setup lang="ts">
  import type { ItemAttachment } from "~~/lib/api/types/data-contracts";
  import { useI18n } from "vue-i18n";
  import MdiPaperclip from "~icons/mdi/paperclip";
  import MdiLinkVariant from "~icons/mdi/link-variant";
  import MdiDownload from "~icons/mdi/download";
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import { Button, buttonVariants } from "@/components/ui/button";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { useOfflineCollectionFiles } from "~/composables/use-offline-collection-files";

  const { t } = useI18n();

  const props = defineProps({
    attachments: {
      type: Object as () => ItemAttachment[],
      required: true,
    },
    itemId: {
      type: String,
      required: true,
    },
    offlineLocal: {
      type: Boolean,
      default: false,
    },
    collectionId: {
      type: String,
      default: undefined,
    },
  });

  const api = useUserApi();
  const offlineFiles = useOfflineCollectionFiles(() =>
    props.offlineLocal && props.collectionId ? props.collectionId : null
  );

  function attachmentURL(attachmentId: string) {
    return api.authURL(`/entities/${props.itemId}/attachments/${attachmentId}`);
  }

  function isExternalURLAttachment(attachment: ItemAttachment) {
    if (attachment.mimeType === "link/url") {
      return true;
    }
    return attachment.path.startsWith("http://") || attachment.path.startsWith("https://");
  }

  function localStatus(attachmentId: string): "ready" | "downloading" | "failed" | "missing" {
    const committed =
      offlineFiles.committedFiles.value.some(file => file.fileId === attachmentId) ||
      offlineFiles.availableFileIds.value.includes(attachmentId);
    if (committed) return "ready";
    const state = offlineFiles.state.value;
    if (state?.failedFileIds.includes(attachmentId)) return "failed";
    if (state?.downloadingFileId === attachmentId) return "downloading";
    const attachment = props.attachments.find(entry => entry.id === attachmentId);
    const selection = offlineFiles.selection.value;
    if (
      state?.filesSyncing &&
      attachment &&
      (selection?.originalIds.includes(attachmentId) || selection?.originalTypes.includes(attachment.type))
    ) {
      return "downloading";
    }
    return "missing";
  }

  function localStatusLabel(attachmentId: string): string {
    switch (localStatus(attachmentId)) {
      case "ready":
        return t("offline.settings.status_saved");
      case "downloading":
        return t("offline.attachments.downloading");
      case "failed":
        return t("offline.attachments.failed");
      default:
        return t("offline.attachments.unprepared");
    }
  }

  async function openLocalAttachment(attachment: ItemAttachment, mode: "open" | "download") {
    if (localStatus(attachment.id) !== "ready") {
      return;
    }
    if (mode === "download") {
      await offlineFiles.downloadFile(attachment.id, attachment.title);
    } else {
      offlineFiles.openFile(attachment.id, attachment.title);
    }
  }
</script>

<style scoped></style>
