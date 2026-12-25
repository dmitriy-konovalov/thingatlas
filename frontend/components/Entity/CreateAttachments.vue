<!-- #254 attachment hook: replace the prepared-copy placeholder with local outgoing-file handling. -->
<template>
  <template v-if="!prepared">
    <PhotoUploader
      :label="label"
      :button-label="buttonLabel"
      :existing-count="modelValue.length"
      @selected="appendPhotos"
    />
  </template>
  <p
    v-else
    class="rounded-lg border border-dashed border-border px-3 py-2 text-xs text-muted-foreground"
    data-testid="entity-create-attachments-slot"
  >
    {{ $t("offline.entity_form.attachments_later") }}
  </p>

  <PhotoUploaderPreview
    v-if="!prepared"
    :photos="modelValue"
    @delete="deletePhotoAt"
    @rotate="rotatePhotoAt"
    @set-primary="setPrimaryPhotoAt"
  />
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import PhotoUploader from "~/components/Form/PhotoUploader.vue";
  import PhotoUploaderPreview from "~/components/Form/PhotoUploaderPreview.vue";
  import {
    deletePhoto,
    rotatePhotoPreview,
    setPrimaryPhoto,
    type PhotoPreview,
  } from "~/components/Form/photo-uploader";

  const props = withDefaults(
    defineProps<{
      modelValue: PhotoPreview[];
      prepared?: boolean;
      label: string;
      buttonLabel: string;
    }>(),
    {
      prepared: false,
    }
  );

  const emit = defineEmits<{
    "update:modelValue": [photos: PhotoPreview[]];
  }>();

  const { t } = useI18n();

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
</script>
