<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import MdiPencil from "~icons/mdi/pencil";
  import MdiDelete from "~icons/mdi/delete";
  import MdiContentCopy from "~icons/mdi/content-copy";
  import { Card, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
  import { Button } from "@/components/ui/button";
  import type { EntityTemplateSummary } from "~/lib/api/types/data-contracts";

  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { templateWriteErrorTranslationKey, useTemplateWrites } from "~/composables/use-template-writes";
  import type { TemplateWriteInput } from "~/lib/offline/template-writes";

  const props = defineProps<{
    template: EntityTemplateSummary;
  }>();

  const emit = defineEmits<{
    deleted: [];
    duplicated: [id: string];
  }>();

  const reader = useCollectionReader();
  const writes = useTemplateWrites();
  const confirm = useConfirm();
  const { t } = useI18n();
  const offline = useOfflineMode();
  const isReadOnly = computed(() => offline.isReadOnly.value);

  async function handleDelete() {
    const { isCanceled } = await confirm.open(t("components.template.confirm_delete"));
    if (isCanceled) return;

    const outcome = await writes.deleteTemplate(props.template.id);
    if (outcome.kind === "failed") {
      toast.error(t(templateWriteErrorTranslationKey(outcome)));
      return;
    }
    if (outcome.kind === "online" && outcome.result.error) {
      toast.error(t("components.template.toast.delete_failed"));
      return;
    }

    toast.success(
      outcome.kind === "queued" ? t("offline.templates.deleted_locally") : t("components.template.toast.deleted")
    );
    emit("deleted");
  }

  async function handleDuplicate() {
    // First, get the full template details
    const { data: fullTemplate, error: getError } = await reader.templates.get(props.template.id);
    if (getError || !fullTemplate) {
      toast.error(t("components.template.toast.load_failed"));
      return;
    }

    // Create a duplicate with "(Copy)" suffix and fresh field IDs.
    const duplicateName = `${fullTemplate.name} (Copy)`;
    const duplicateInput: TemplateWriteInput = {
      name: duplicateName,
      description: fullTemplate.description,
      notes: fullTemplate.notes,
      defaultName: fullTemplate.defaultName,
      defaultDescription: fullTemplate.defaultDescription,
      defaultQuantity: fullTemplate.defaultQuantity,
      defaultInsured: fullTemplate.defaultInsured,
      defaultManufacturer: fullTemplate.defaultManufacturer,
      defaultModelNumber: fullTemplate.defaultModelNumber,
      defaultLifetimeWarranty: fullTemplate.defaultLifetimeWarranty,
      defaultWarrantyDetails: fullTemplate.defaultWarrantyDetails,
      defaultLocationId: fullTemplate.defaultLocation?.id ?? null,
      defaultTagIds: fullTemplate.defaultTags?.map(l => l.id) ?? [],
      includeWarrantyFields: fullTemplate.includeWarrantyFields,
      includePurchaseFields: fullTemplate.includePurchaseFields,
      includeSoldFields: fullTemplate.includeSoldFields,
      fields: fullTemplate.fields.map(field => ({
        id: null,
        type: field.type,
        name: field.name,
        textValue: field.textValue,
        numberValue: field.numberValue,
        booleanValue: field.booleanValue,
        timeValue: field.timeValue,
      })),
    };

    const outcome = await writes.createTemplate(duplicateInput);
    if (outcome.kind === "failed") {
      toast.error(t(templateWriteErrorTranslationKey(outcome)));
      return;
    }
    if (outcome.kind === "online" && outcome.result.error) {
      toast.error(t("components.template.toast.duplicate_failed"));
      return;
    }

    const duplicateId = outcome.kind === "queued" ? outcome.recordId : (outcome.result.data?.id ?? "");
    toast.success(
      outcome.kind === "queued"
        ? t("offline.templates.saved_locally")
        : t("components.template.toast.duplicated", { name: duplicateName })
    );
    if (duplicateId) {
      emit("duplicated", duplicateId);
    }
  }
</script>

<template>
  <Card>
    <CardHeader>
      <CardTitle class="truncate">{{ template.name }}</CardTitle>
      <CardDescription v-if="template.description" class="line-clamp-2">
        {{ template.description }}
      </CardDescription>
    </CardHeader>
    <CardFooter class="flex justify-end gap-1">
      <Button size="icon" variant="outline" class="size-8" as-child :title="$t('components.template.card.edit')">
        <NuxtLink :to="`/template/${template.id}`">
          <MdiPencil class="size-4" />
        </NuxtLink>
      </Button>
      <Button
        size="icon"
        variant="outline"
        class="size-8"
        :title="$t('components.template.card.duplicate')"
        :disabled="isReadOnly"
        @click="handleDuplicate"
      >
        <MdiContentCopy class="size-4" />
      </Button>
      <Button
        size="icon"
        variant="destructive"
        class="size-8"
        :title="$t('components.template.card.delete')"
        :disabled="isReadOnly"
        @click="handleDelete"
      >
        <MdiDelete class="size-4" />
      </Button>
    </CardFooter>
  </Card>
</template>
