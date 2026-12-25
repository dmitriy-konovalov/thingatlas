<template>
  <BaseModal :dialog-id="DialogID.CreateTemplate" :title="$t('components.template.create_modal.title')">
    <form class="flex min-w-0 flex-col gap-2" data-testid="template-create-form" @submit.prevent="create()">
      <FormTextField
        v-model="form.name"
        data-testid="template-create-name"
        :autofocus="true"
        :label="$t('components.template.form.template_name')"
        :max-length="255"
        :min-length="1"
      />
      <FormTextArea
        v-model="form.description"
        :label="$t('components.template.form.template_description')"
        :max-length="1000"
      />

      <Separator class="my-2" />
      <h3 class="text-sm font-medium">{{ $t("components.template.form.default_item_values") }}</h3>
      <div class="flex min-w-0 flex-col gap-2">
        <FormTextField
          v-model="form.defaultName"
          data-testid="template-create-default-name"
          :label="$t('components.template.form.item_name')"
          :max-length="255"
        />
        <FormTextArea
          v-model="form.defaultDescription"
          :label="$t('components.template.form.item_description')"
          :max-length="1000"
        />
        <div class="grid grid-cols-2 gap-2">
          <FormTextField
            v-model.number="form.defaultQuantity"
            :label="$t('global.quantity')"
            type="number"
            :min="1"
            step="any"
          />
          <FormTextField
            v-model="form.defaultModelNumber"
            :label="$t('components.template.form.model_number')"
            :max-length="255"
          />
        </div>
        <FormTextField
          v-model="form.defaultManufacturer"
          :label="$t('components.template.form.manufacturer')"
          :max-length="255"
        />
        <div data-testid="template-create-location">
          <LocationSelector
            v-model="form.defaultLocationObject"
            :label="$t('components.template.form.default_location')"
          />
        </div>
        <div data-testid="template-create-tags">
          <TagSelector v-model="form.defaultTagIds" :tags="tags ?? []" />
        </div>
        <div class="flex items-center gap-4">
          <div class="flex items-center gap-2">
            <Switch id="defaultInsured" v-model:checked="form.defaultInsured" />
            <Label for="defaultInsured" class="text-sm">{{ $t("global.insured") }}</Label>
          </div>
          <div class="flex items-center gap-2">
            <Switch id="defaultLifetimeWarranty" v-model:checked="form.defaultLifetimeWarranty" />
            <Label for="defaultLifetimeWarranty" class="text-sm">{{
              $t("components.template.form.lifetime_warranty")
            }}</Label>
          </div>
        </div>
      </div>

      <Separator class="my-2" />
      <div class="flex items-center justify-between">
        <h3 class="text-sm font-medium">{{ $t("components.template.form.custom_fields") }}</h3>
        <Button type="button" size="sm" variant="outline" data-testid="template-create-add-field" @click="addField">
          <MdiPlus class="mr-1 size-4" />
          {{ $t("global.add") }}
        </Button>
      </div>
      <div v-if="form.fields.length > 0" class="flex flex-col gap-2">
        <div v-for="(field, idx) in form.fields" :key="idx" class="flex items-end gap-2">
          <FormTextField
            v-model="field.name"
            data-testid="template-create-field-name"
            :label="$t('components.template.form.field_name')"
            :max-length="255"
            class="flex-1"
          />
          <FormTextField
            v-model="field.textValue"
            data-testid="template-create-field-value"
            :label="$t('components.template.form.default_value')"
            class="flex-1"
          />
          <Button type="button" size="icon" variant="ghost" @click="form.fields.splice(idx, 1)">
            <MdiDelete class="size-4" />
          </Button>
        </div>
      </div>
      <p v-else class="text-sm text-muted-foreground">{{ $t("components.template.form.no_custom_fields") }}</p>

      <div class="mt-4 flex justify-end">
        <Button type="submit" data-testid="template-create-submit" :loading="loading">{{ $t("global.create") }}</Button>
      </div>
    </form>
  </BaseModal>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiPlus from "~icons/mdi/plus";
  import MdiDelete from "~icons/mdi/delete";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import BaseModal from "@/components/App/CreateModal.vue";
  import { useDialog } from "~/components/ui/dialog-provider";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import { Button } from "~/components/ui/button";
  import { Separator } from "@/components/ui/separator";
  import { Switch } from "@/components/ui/switch";
  import { Label } from "@/components/ui/label";
  import LocationSelector from "~/components/Location/Selector.vue";
  import TagSelector from "~/components/Tag/Selector.vue";
  import { useTagStore } from "~/stores/tags";
  import { useLocationStore } from "~~/stores/locations";
  import type { EntitySummary, TemplateField } from "~~/lib/api/types/data-contracts";
  import { newTemplateField } from "~/lib/template-fields";
  import { templateWriteErrorTranslationKey, useTemplateWrites } from "~/composables/use-template-writes";
  import type { TemplateWriteInput } from "~/lib/offline/template-writes";

  const emit = defineEmits<{ created: [] }>();
  const { activeDialog, closeDialog } = useDialog();

  const tagStore = useTagStore();
  const locationStore = useLocationStore();
  const tags = computed(() => tagStore.tags);

  watch(activeDialog, dialogId => {
    if (dialogId !== DialogID.CreateTemplate) return;
    void tagStore.refresh();
    void locationStore.refreshChildren();
  });

  const loading = ref(false);
  const form = reactive({
    name: "",
    description: "",
    notes: "",
    defaultName: "",
    defaultDescription: "",
    defaultQuantity: 1,
    defaultInsured: false,
    defaultManufacturer: "",
    defaultModelNumber: "",
    defaultLifetimeWarranty: false,
    defaultWarrantyDetails: "",
    defaultLocationId: null as string | null,
    defaultLocationObject: null as EntitySummary | null,
    defaultTagIds: [] as string[],
    includeWarrantyFields: false,
    includePurchaseFields: false,
    includeSoldFields: false,
    fields: [] as TemplateField[],
  });

  function addField() {
    form.fields.push(newTemplateField());
  }

  function reset() {
    Object.assign(form, {
      name: "",
      description: "",
      notes: "",
      defaultName: "",
      defaultDescription: "",
      defaultQuantity: 1,
      defaultInsured: false,
      defaultManufacturer: "",
      defaultModelNumber: "",
      defaultLifetimeWarranty: false,
      defaultWarrantyDetails: "",
      defaultLocationId: null,
      defaultLocationObject: null,
      defaultTagIds: [],
      includeWarrantyFields: false,
      includePurchaseFields: false,
      includeSoldFields: false,
      fields: [],
    });
    loading.value = false;
  }

  const writes = useTemplateWrites();

  const { t } = useI18n();

  async function create() {
    if (loading.value) return;
    loading.value = true;

    const input: TemplateWriteInput = {
      name: form.name,
      description: form.description,
      notes: form.notes,
      defaultName: form.defaultName,
      defaultDescription: form.defaultDescription,
      defaultQuantity: form.defaultQuantity,
      defaultInsured: form.defaultInsured,
      defaultManufacturer: form.defaultManufacturer,
      defaultModelNumber: form.defaultModelNumber,
      defaultLifetimeWarranty: form.defaultLifetimeWarranty,
      defaultWarrantyDetails: form.defaultWarrantyDetails,
      defaultLocationId: form.defaultLocationObject?.id ?? null,
      defaultTagIds: [...form.defaultTagIds],
      includeWarrantyFields: form.includeWarrantyFields,
      includePurchaseFields: form.includePurchaseFields,
      includeSoldFields: form.includeSoldFields,
      fields: form.fields.map(field => ({
        id: field.id,
        type: field.type,
        name: field.name,
        textValue: field.textValue,
        numberValue: field.numberValue,
        booleanValue: field.booleanValue,
        timeValue: field.timeValue,
      })),
    };

    const outcome = await writes.createTemplate(input);
    if (outcome.kind === "failed") {
      toast.error(t(templateWriteErrorTranslationKey(outcome)));
      loading.value = false;
      return;
    }
    if (outcome.kind === "online" && outcome.result.error) {
      toast.error(t("components.template.toast.create_failed"));
      loading.value = false;
      return;
    }

    toast.success(
      outcome.kind === "queued" ? t("offline.templates.saved_locally") : t("components.template.toast.created")
    );
    reset();
    closeDialog(DialogID.CreateTemplate);
    emit("created");
  }
</script>
