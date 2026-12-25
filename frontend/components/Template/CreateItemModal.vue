<template>
  <BaseModal :dialog-id="DialogID.CreateFromTemplate" :title="$t('offline.templates.create_item_title')">
    <form
      v-if="template"
      class="flex min-w-0 flex-col gap-2"
      data-testid="template-create-item-form"
      @submit.prevent="submit"
    >
      <div class="rounded-lg border-l-4 border-l-primary bg-primary/5 p-3">
        <div class="flex items-start gap-2">
          <MdiFileDocumentOutline class="mt-0.5 size-4 shrink-0 text-primary" />
          <div class="min-w-0">
            <h4 class="truncate text-sm font-medium">{{ template.name }}</h4>
            <p v-if="template.description" class="mt-1 line-clamp-2 text-xs text-muted-foreground">
              {{ template.description }}
            </p>
          </div>
        </div>
        <dl v-if="template.fields.length > 0" class="mt-3 flex flex-col gap-1 border-t border-primary/20 pt-2 text-xs">
          <div v-for="field in template.fields" :key="field.id" class="flex justify-between gap-2">
            <dt class="text-muted-foreground">{{ field.name }}</dt>
            <dd class="truncate">{{ templateFieldDisplay(field) }}</dd>
          </div>
        </dl>
      </div>

      <LocationSelector v-model="form.location" :label="$t('components.template.form.location')" />
      <FormTextField
        v-model="form.name"
        data-testid="template-item-name"
        :autofocus="true"
        :label="$t('components.entity.create_modal.entity_name', { type: selectedTypeName })"
        :max-length="255"
        :min-length="1"
      />
      <FormTextField v-model.number="form.quantity" :label="$t('global.quantity')" type="number" step="any" :min="0" />
      <FormTextArea
        v-model="form.description"
        :label="$t('components.entity.create_modal.entity_description', { type: selectedTypeName })"
        :max-length="1000"
      />
      <div class="flex flex-col gap-1">
        <Label class="px-1">{{ $t("global.entity_type") }}</Label>
        <EntitySelector
          :selected-entity-type="form.entityTypeId"
          :entity-types="itemTypes"
          @entity-type-changed="onEntityTypeChanged"
        />
      </div>
      <TagSelector v-model="form.tagIds" :tags="tags ?? []" />

      <div class="mt-4 flex justify-end">
        <Button type="submit" data-testid="template-create-item-submit" :loading="loading">
          <MdiPackageVariantPlus class="mr-1 size-4" />
          {{ $t("offline.templates.create_item") }}
        </Button>
      </div>
    </form>
  </BaseModal>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiFileDocumentOutline from "~icons/mdi/file-document-outline";
  import MdiPackageVariantPlus from "~icons/mdi/package-variant-plus";
  import BaseModal from "@/components/App/CreateModal.vue";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { useDialog } from "~/components/ui/dialog-provider";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import { Button } from "@/components/ui/button";
  import { Label } from "@/components/ui/label";
  import LocationSelector from "~/components/Location/Selector.vue";
  import TagSelector from "~/components/Tag/Selector.vue";
  import EntitySelector from "~/components/Entity/Selector.vue";
  import { useTagStore } from "~/stores/tags";
  import { useEntityTypeStore } from "~/stores/entityTypes";
  import { useLocationStore } from "~/stores/locations";
  import type { EntityOut, EntitySummary, EntityTemplateOut, TemplateField } from "~~/lib/api/types/data-contracts";
  import { entityTypeName } from "~/lib/entity-type-name";
  import { templateWriteErrorTranslationKey, useTemplateWrites } from "~/composables/use-template-writes";

  const props = defineProps<{
    template: EntityTemplateOut | null;
  }>();

  const { t } = useI18n();
  const { closeDialog, registerOpenDialogCallback } = useDialog();
  const writes = useTemplateWrites();
  const tagStore = useTagStore();
  const entityTypeStore = useEntityTypeStore();
  const locationStore = useLocationStore();
  const tags = computed(() => tagStore.tags);
  const itemTypes = computed(() => entityTypeStore.itemTypes);

  const loading = ref(false);
  const form = reactive({
    name: "",
    description: "",
    quantity: 1,
    location: null as EntitySummary | null,
    entityTypeId: "",
    tagIds: [] as string[],
  });

  const selectedTypeName = computed(() => {
    const selected = itemTypes.value.find(type => type.id === form.entityTypeId);
    return selected ? entityTypeName(selected, entityTypeStore.defaultTypeIds, t) : t("global.item");
  });

  function templateFieldDisplay(field: TemplateField): string {
    switch (field.type) {
      case "number":
        return String(field.numberValue);
      case "boolean":
        return field.booleanValue ? t("global.yes") : t("global.no");
      case "time":
        return field.timeValue && !field.timeValue.startsWith("0001-01-01") ? field.timeValue : "—";
      default:
        return field.textValue || "—";
    }
  }

  function onEntityTypeChanged(id: string) {
    form.entityTypeId = id;
  }

  function refreshReferenceStores() {
    void tagStore.refresh();
    void entityTypeStore.refresh();
    void locationStore.refreshChildren();
    void locationStore.refreshTree();
  }

  function resetForm() {
    const template = props.template;
    loading.value = false;
    refreshReferenceStores();
    if (!template) {
      return;
    }
    const locations = locationStore.allLocations;
    const defaultLocation = template.defaultLocation
      ? ((locations.find(location => location.id === template.defaultLocation.id) ??
          ({ id: template.defaultLocation.id, name: template.defaultLocation.name } as EntitySummary)) as EntitySummary)
      : null;
    const defaultType =
      itemTypes.value.find(type => !entityTypeStore.defaultTypeIds.has(type.id)) ??
      itemTypes.value.find(type => entityTypeStore.defaultTypeIds.has(type.id)) ??
      itemTypes.value[0] ??
      null;
    form.name = template.defaultName;
    form.description = template.defaultDescription;
    form.quantity = template.defaultQuantity;
    form.location = defaultLocation;
    form.entityTypeId = defaultType?.id ?? "";
    form.tagIds = (template.defaultTags ?? []).map(tag => tag.id);
  }

  onMounted(() => {
    void tagStore.ensureAllTagsFetched();
    void entityTypeStore.ensureFetched();
    void locationStore.ensureLocationsFetched();
    const cleanup = registerOpenDialogCallback(DialogID.CreateFromTemplate, () => {
      resetForm();
    });
    onUnmounted(cleanup);
  });

  watch(
    () => props.template?.id,
    () => resetForm()
  );

  watch(
    () => [tags.value.length, itemTypes.value.length, locationStore.allLocations.length],
    () => {
      if (form.tagIds.length === 0 && props.template?.defaultTags?.length) {
        form.tagIds = props.template.defaultTags.map(tag => tag.id);
      }
      if (!form.entityTypeId && itemTypes.value.length > 0) {
        form.entityTypeId = itemTypes.value[0]!.id;
      }
      if (!form.location && props.template?.defaultLocation) {
        form.location =
          locationStore.allLocations.find(location => location.id === props.template?.defaultLocation?.id) ??
          ({ id: props.template.defaultLocation.id, name: props.template.defaultLocation.name } as EntitySummary);
      }
    }
  );

  async function submit() {
    if (loading.value || !props.template) {
      return;
    }
    const template = props.template;
    if (!form.name || form.name.trim().length === 0) {
      toast.error(t("offline.templates.errors.name_required"));
      return;
    }
    if (!form.entityTypeId) {
      toast.error(t("offline.templates.errors.entity_type_missing"));
      return;
    }
    if (!form.location?.id) {
      toast.error(t("offline.templates.errors.location_missing"));
      return;
    }
    loading.value = true;
    const outcome = await writes.createItemFromTemplate(template.id, {
      name: form.name,
      description: form.description,
      quantity: form.quantity,
      parentId: form.location.id,
      locationId: null,
      entityTypeId: form.entityTypeId,
      tagIds: [...form.tagIds],
    });
    if (outcome.kind === "failed") {
      loading.value = false;
      toast.error(t(templateWriteErrorTranslationKey(outcome)));
      return;
    }
    if (outcome.kind === "online") {
      if (outcome.result.error) {
        loading.value = false;
        toast.error(t("offline.templates.item_create_failed"));
        return;
      }
      const created: EntityOut | undefined = outcome.result.data;
      toast.success(t("offline.templates.item_created"));
      loading.value = false;
      closeDialog(DialogID.CreateFromTemplate);
      if (created?.id) {
        await navigateTo(`/item/${created.id}`);
      }
      return;
    }
    toast.success(t("offline.templates.item_saved_locally"));
    loading.value = false;
    closeDialog(DialogID.CreateFromTemplate);
    await navigateTo(`/item/${outcome.recordId}`);
  }
</script>
