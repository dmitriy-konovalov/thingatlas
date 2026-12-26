<template>
  <div data-testid="entity-create-attachments-slot">
    <PhotoUploader
      :label="label"
      :button-label="buttonLabel"
      :existing-count="modelValue.length"
      @selected="appendPhotos"
    />

    <PhotoUploaderPreview
      :photos="modelValue"
      @delete="deletePhotoAt"
      @rotate="rotatePhotoAt"
      @set-primary="setPrimaryPhotoAt"
    />

    <div v-if="prepared" class="mt-4 space-y-3 border-t pt-4" data-testid="entity-create-local-attachments">
      <div class="flex flex-wrap items-center gap-2">
        <Select v-model:model-value="fileType">
          <SelectTrigger
            class="h-9 w-40"
            :aria-label="$t('items.edit.edit_attachment_dialog.attachment_type')"
            data-testid="entity-create-file-type"
          >
            <SelectValue :placeholder="$t('items.edit.edit_attachment_dialog.select_type')">
              {{ selectedFileTypeLabel }}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="opt in fileTypeOptions" :key="opt.value" :value="opt.value">
              {{ opt.label }}
            </SelectItem>
          </SelectContent>
        </Select>
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-testid="entity-create-add-files"
          @click="openLocalPicker"
        >
          <MdiPaperclip class="mr-1 size-4" />
          {{ $t("offline.attachments.add_files") }}
        </Button>
        <input
          ref="localFileInput"
          hidden
          type="file"
          multiple
          data-testid="entity-create-local-file-input"
          @change="onLocalFilesSelected"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-testid="entity-create-add-link"
          @click="linkOpen = !linkOpen"
        >
          {{ $t("offline.attachments.add_link") }}
        </Button>
      </div>

      <form
        v-if="linkOpen"
        class="grid gap-2 rounded-lg border p-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]"
        data-testid="entity-create-link-form"
        @submit.prevent="submitLocalLink"
      >
        <Input
          v-model="linkUrl"
          type="url"
          required
          :placeholder="$t('offline.attachments.link_url')"
          :aria-label="$t('offline.attachments.link_url')"
          data-testid="entity-create-link-url"
        />
        <Input
          v-model="linkTitle"
          type="text"
          :placeholder="$t('offline.attachments.link_title')"
          :aria-label="$t('offline.attachments.link_title')"
          data-testid="entity-create-link-title"
        />
        <div class="flex gap-2">
          <Button type="submit" size="sm" data-testid="entity-create-link-submit">
            {{ $t("offline.attachments.link_save") }}
          </Button>
          <Button type="button" size="sm" variant="outline" @click="closeLinkForm">
            {{ $t("offline.attachments.link_cancel") }}
          </Button>
        </div>
      </form>

      <ul
        v-if="localFiles.length > 0 || localLinks.length > 0"
        role="list"
        class="divide-y rounded-md border"
        data-testid="entity-create-pending-attachments"
      >
        <li
          v-for="entry in localFiles"
          :key="entry.id"
          class="flex items-center gap-2 px-3 py-2 text-sm"
          :data-testid="`entity-create-pending-file-${entry.id}`"
        >
          <MdiPaperclip class="size-4 shrink-0 text-muted-foreground" />
          <span class="min-w-0 flex-1 truncate">{{ entry.title }}</span>
          <span class="shrink-0 text-xs text-muted-foreground">{{ $t(`items.${entry.attachmentType}`) }}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            class="size-8 shrink-0"
            :aria-label="$t('global.delete')"
            :data-testid="`entity-create-remove-file-${entry.id}`"
            @click="removeLocalFile(entry.id)"
          >
            <MdiDelete class="size-4" />
          </Button>
        </li>
        <li
          v-for="entry in localLinks"
          :key="entry.id"
          class="flex items-center gap-2 px-3 py-2 text-sm"
          :data-testid="`entity-create-pending-link-${entry.id}`"
        >
          <MdiLinkVariant class="size-4 shrink-0 text-muted-foreground" />
          <span class="min-w-0 flex-1 truncate" :title="entry.url">{{ entry.title }}</span>
          <span class="shrink-0 text-xs text-muted-foreground">{{ $t(`items.${entry.attachmentType}`) }}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            class="size-8 shrink-0"
            :aria-label="$t('global.delete')"
            :data-testid="`entity-create-remove-link-${entry.id}`"
            @click="removeLocalLink(entry.id)"
          >
            <MdiDelete class="size-4" />
          </Button>
        </li>
      </ul>
    </div>
  </div>
</template>

<script setup lang="ts">
  import { computed, ref } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import { Button } from "@/components/ui/button";
  import { Input } from "@/components/ui/input";
  import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
  import MdiDelete from "~icons/mdi/delete";
  import MdiLinkVariant from "~icons/mdi/link-variant";
  import MdiPaperclip from "~icons/mdi/paperclip";
  import PhotoUploader from "~/components/Form/PhotoUploader.vue";
  import PhotoUploaderPreview from "~/components/Form/PhotoUploaderPreview.vue";
  import {
    deletePhoto,
    rotatePhotoPreview,
    setPrimaryPhoto,
    type PhotoPreview,
  } from "~/components/Form/photo-uploader";
  import { AttachmentTypes } from "~~/lib/api/types/non-generated";
  import {
    createUuid,
    normalizeOfflineAttachmentType,
    safeOfflineExternalLinkUrl,
    sanitizeOfflineAttachmentName,
    sanitizeOfflineExternalAttachmentTitle,
    type OfflineAttachmentType,
    type PendingOfflineAttachmentFile,
    type PendingOfflineAttachmentLink,
  } from "~~/lib/offline";

  const props = withDefaults(
    defineProps<{
      modelValue: PhotoPreview[];
      prepared?: boolean;
      label: string;
      buttonLabel: string;
      localFiles?: PendingOfflineAttachmentFile[];
      localLinks?: PendingOfflineAttachmentLink[];
    }>(),
    {
      prepared: false,
      localFiles: () => [],
      localLinks: () => [],
    }
  );

  const emit = defineEmits<{
    "update:modelValue": [photos: PhotoPreview[]];
    "update:localFiles": [files: PendingOfflineAttachmentFile[]];
    "update:localLinks": [links: PendingOfflineAttachmentLink[]];
  }>();

  const { t } = useI18n();
  const localFileInput = ref<HTMLInputElement | null>(null);
  const fileType = ref<OfflineAttachmentType>("attachment");
  const linkOpen = ref(false);
  const linkUrl = ref("");
  const linkTitle = ref("");

  const fileTypeOptions = computed(() =>
    [AttachmentTypes.Attachment, AttachmentTypes.Manual, AttachmentTypes.Warranty, AttachmentTypes.Receipt].map(
      value => ({
        value,
        label: t(`items.${value}`),
      })
    )
  );

  const selectedFileTypeLabel = computed(
    () => fileTypeOptions.value.find(option => option.value === fileType.value)?.label ?? t("items.attachment")
  );

  function appendPhotos(photos: PhotoPreview[]) {
    emit("update:modelValue", [...props.modelValue, ...photos]);
  }

  function deletePhotoAt(index: number) {
    emit("update:modelValue", deletePhoto(props.modelValue, index));
  }

  function setPrimaryPhotoAt(index: number) {
    emit("update:modelValue", setPrimaryPhoto(props.modelValue, index));
  }

  async function rotatePhotoAt(index: number) {
    const photo = props.modelValue[index];
    if (!photo) return;
    try {
      const rotated = await rotatePhotoPreview(photo);
      const next = [...props.modelValue];
      next[index] = rotated;
      emit("update:modelValue", next);
    } catch (error) {
      toast.error(t("components.entity.create_modal.toast.rotate_process_failed"));
      console.error(error);
    }
  }

  function openLocalPicker() {
    localFileInput.value?.click();
  }

  function onLocalFilesSelected(event: Event) {
    const input = event.target as HTMLInputElement;
    if (!input.files || input.files.length === 0) return;
    const attachmentType = normalizeOfflineAttachmentType(fileType.value) ?? "attachment";
    const next = [...props.localFiles];
    for (const file of Array.from(input.files)) {
      next.push({
        id: createUuid(),
        file,
        title: sanitizeOfflineAttachmentName(file.name) || t("offline.attachments.default_file_title"),
        attachmentType,
      });
    }
    emit("update:localFiles", next);
    input.value = "";
  }

  function removeLocalFile(id: string) {
    emit(
      "update:localFiles",
      props.localFiles.filter(entry => entry.id !== id)
    );
  }

  function removeLocalLink(id: string) {
    emit(
      "update:localLinks",
      props.localLinks.filter(entry => entry.id !== id)
    );
  }

  function closeLinkForm() {
    linkOpen.value = false;
    linkUrl.value = "";
    linkTitle.value = "";
  }

  function submitLocalLink() {
    const safeUrl = safeOfflineExternalLinkUrl(linkUrl.value);
    if (!safeUrl) {
      toast.error(t("offline.attachments.link_invalid"));
      return;
    }
    const attachmentType = normalizeOfflineAttachmentType(fileType.value) ?? "attachment";
    const title = linkTitle.value.trim() || sanitizeOfflineExternalAttachmentTitle(safeUrl);
    emit("update:localLinks", [
      ...props.localLinks,
      {
        id: createUuid(),
        url: safeUrl,
        title,
        attachmentType,
      },
    ]);
    closeLinkForm();
  }
</script>
