<!-- eslint-disable @typescript-eslint/no-explicit-any -->
<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import type { EntityFieldData, EntityOut, EntityUpdate } from "~~/lib/api/types/data-contracts";
  import { useTagStore } from "~/stores/tags";
  import MdiLoading from "~icons/mdi/loading";
  import MdiDelete from "~icons/mdi/delete";
  import MdiContentSaveOutline from "~icons/mdi/content-save-outline";
  import { Button } from "@/components/ui/button";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { Switch } from "@/components/ui/switch";
  import { Label } from "@/components/ui/label";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import MarkdownEditor from "~/components/Form/MarkdownEditor.vue";
  import FormCheckbox from "~/components/Form/Checkbox.vue";
  import LocationSelector from "~/components/Location/Selector.vue";
  import TagSelector from "~/components/Tag/Selector.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import EntitySelector from "~/components/Entity/Selector.vue";
  import EntityWriteStatus from "~/components/Entity/WriteStatus.vue";
  import EntityEditAttachments from "~/components/Entity/EditAttachments.vue";
  import { useEntityTypeStore } from "~/stores/entityTypes";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useEntityWrite } from "~/composables/use-entity-write";
  import {
    buildEntityUpdateDraft,
    collectEntityDependencyCommandIds,
    normalizeOfflineEntityFields,
    type OfflineEntityFieldInput,
    type OfflineEntityScalarKey,
  } from "~~/lib/offline/entity-forms";
  import type { OfflineWriteEntity } from "~~/lib/offline";

  const { t } = useI18n();
  const showCommercialError = useCommercialErrorToast();

  definePageMeta({
    middleware: ["auth"],
  });

  const route = useRoute();
  const api = useUserApi();
  const reader = useCollectionReader();
  const preferences = useViewPreferences();
  const entityWrite = useEntityWrite();
  const { localWriteMode, status: writeStatus } = entityWrite;

  const entityTypeStore = useEntityTypeStore();

  const locationId = computed<string>(() => route.params.id as string);

  const tagStore = useTagStore();
  const tags = computed(() => tagStore.tags);

  const writeBaseline = ref<OfflineWriteEntity | null>(null);

  async function captureWriteBaseline(): Promise<void> {
    if (!localWriteMode.value) {
      writeBaseline.value = null;
      return;
    }
    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!client || !collectionId) {
      writeBaseline.value = null;
      return;
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    const entity = view?.snapshot?.entities.find(entry => entry.id === locationId.value);
    writeBaseline.value = entity ? (structuredClone(entity) as unknown as OfflineWriteEntity) : null;
  }

  const {
    data: nullableItem,
    refresh,
    pending: requestPending,
  } = useAsyncData(async () => {
    const { data, error } = await reader.items.get(locationId.value);
    if (error) {
      toast.error(t("locations.toast.failed_load_location"));
      navigateTo("/home");
      return;
    }

    if (data.parent) {
      parent.value = data.parent;
    }

    await captureWriteBaseline();

    return data;
  });

  const item = ref<EntityOut & { tagIds: string[] }>(null as never);

  watchEffect(() => {
    if (nullableItem.value) {
      item.value = {
        ...nullableItem.value,
        tagIds: nullableItem.value.tags?.map(l => l.id) ?? [],
      };
    }
  });

  onMounted(() => {
    refresh();
  });

  const saving = ref(false);
  const parent = ref<any>({});

  function newFieldId(): string {
    const cryptoApi = globalThis.crypto;
    if (cryptoApi && typeof cryptoApi.randomUUID === "function") {
      return cryptoApi.randomUUID();
    }
    return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
  }

  function placementChangedFromBaseline(): boolean {
    const baseline = writeBaseline.value;
    if (!baseline) {
      return false;
    }
    return (
      (baseline.parentId ?? null) !== (parent.value?.id || null) ||
      (baseline.entityTypeId ?? null) !== (item.value.entityType?.id ?? null)
    );
  }

  async function saveLocationLocally(redirect: boolean): Promise<boolean> {
    if (!item.value.entityType) {
      toast.error(t("locations.toast.failed_update_location"));
      return false;
    }
    if (!writeBaseline.value) {
      await captureWriteBaseline();
    }
    if (!writeBaseline.value) {
      toast.error(t("locations.toast.failed_update_location"));
      return false;
    }
    if (!item.value.entityType.isLocation || placementChangedFromBaseline()) {
      toast.warning(t("offline.entity_form.placement_unavailable"));
      return false;
    }

    const normalizedFields = normalizeOfflineEntityFields(
      item.value.fields as unknown as OfflineEntityFieldInput[],
      newFieldId
    );
    item.value.fields = normalizedFields as unknown as EntityFieldData[];

    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    const view = client && collectionId ? await client.getLocalView(collectionId).catch(() => null) : null;
    const baselineTagIds = new Set(writeBaseline.value.tagIds);
    const dependsOn = collectEntityDependencyCommandIds(view?.operations, {
      entityId: locationId.value,
      tagIds: item.value.tagIds.filter(tagId => !baselineTagIds.has(tagId)),
      entityTypeId: item.value.entityType.id,
    });
    const draft = buildEntityUpdateDraft(
      locationId.value,
      writeBaseline.value,
      {
        scalars: item.value as unknown as Partial<Record<OfflineEntityScalarKey, unknown>>,
        tagIds: item.value.tagIds,
        fields: normalizedFields,
      },
      { dependsOn, createId: newFieldId }
    );
    if (!draft) {
      entityWrite.markNoChanges();
      return false;
    }

    saving.value = true;
    const result = await entityWrite.saveDraft(draft, { collectionId });
    saving.value = false;

    if (result.kind !== "queued") {
      toast.error(t("locations.toast.failed_update_location"));
      return false;
    }

    toast.success(t("offline.entity_form.status_local"));
    await captureWriteBaseline();
    if (redirect) {
      await navigateTo("/location/" + locationId.value);
    }
    return true;
  }

  async function saveLocation(redirect: boolean) {
    if (!item.value.entityType) {
      toast.error(t("locations.toast.failed_update_location"));
      return;
    }
    if (entityWrite.offline.isReadOnly.value) {
      toast.error(t("offline.read_only_action"));
      return;
    }

    const isConvertingToItem = !item.value.entityType.isLocation;
    if (localWriteMode.value) {
      await saveLocationLocally(redirect);
      return;
    }

    saving.value = true;

    const payload: EntityUpdate = {
      ...item.value,
      parentId: parent.value?.id || null,
      tagIds: item.value.tagIds,
      assetId: item.value.assetId,
      purchasePrice: item.value.purchasePrice || 0,
      soldPrice: item.value.soldPrice || 0,
      // Date-only fields stay as YYYY-MM-DD strings via the spread above.
      syncChildEntityLocations: item.value.syncChildEntityLocations,
      entityTypeId: item.value.entityType.id,
    };

    const { error, data, status } = await api.items.update(locationId.value, payload);

    saving.value = false;

    if (error) {
      showCommercialError(status, data, "locations.toast.failed_update_location");
      return;
    }

    toast.success(t("locations.toast.location_updated"));
    if (isConvertingToItem) {
      navigateTo("/item/" + locationId.value);
    } else if (redirect) {
      navigateTo("/location/" + locationId.value);
    }
  }

  type NonNullableStringKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends string ? K : never]: any }>;
  type NonNullableNumberKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends number ? K : never]: any }>;
  type BooleanKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends boolean ? K : never]: any }>;

  type TextFormField = {
    type: "text" | "textarea" | "markdown";
    label: string;
    ref: NonNullableStringKeys<EntityOut>;
    maxLength?: number;
    minLength?: number;
  };

  type NumberFormField = {
    type: "number";
    label: string;
    ref: NonNullableNumberKeys<EntityOut> | NonNullableStringKeys<EntityOut>;
  };

  interface BoolFormField {
    type: "checkbox";
    label: string;
    ref: BooleanKeys<EntityOut>;
  }

  type FormField = TextFormField | BoolFormField | NumberFormField;

  const mainFields: FormField[] = [
    {
      type: "text",
      label: "items.name",
      ref: "name",
      maxLength: 255,
      minLength: 1,
    },
    {
      type: "markdown",
      label: "items.description",
      ref: "description",
      maxLength: 1000,
    },
    {
      type: "markdown",
      label: "items.notes",
      ref: "notes",
      maxLength: 1000,
    },
    {
      type: "text",
      label: "items.asset_id",
      ref: "assetId",
    },
  ];

  function addField() {
    item.value.fields.push({
      id: localWriteMode.value ? newFieldId() : null,
      name: "Field Name",
      type: "text",
      textValue: "",
      numberValue: 0,
      booleanValue: false,
      timeValue: null,
    } as unknown as EntityFieldData);
  }

  async function keyboardSave(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key === "s") {
      e.preventDefault();
      await saveLocation(!e.shiftKey);
    }
  }

  onMounted(() => {
    window.addEventListener("keydown", keyboardSave);
  });

  onUnmounted(() => {
    window.removeEventListener("keydown", keyboardSave);
  });
</script>

<template>
  <div v-if="item" class="pb-8">
    <section class="relative">
      <div
        class="sticky z-10 my-4 flex items-center justify-between gap-2"
        :class="{
          'top-[calc(var(--header-height-mobile)+0.25rem)] sm:top-[calc(var(--header-height)+0.25rem)]':
            !preferences.displayLegacyHeader,
          'top-[calc(var(--header-height-mobile)+0.25rem)] sm:top-[calc(var(--header-height)+0.25rem)] lg:top-1':
            preferences.displayLegacyHeader,
        }"
      >
        <TooltipProvider :delay-duration="0">
          <Tooltip>
            <TooltipTrigger as-child>
              <Label class="flex cursor-pointer items-center gap-2 backdrop-blur-sm">
                <Switch v-model="preferences.editorAdvancedView" />
                {{ $t("items.advanced") }}
              </Label>
            </TooltipTrigger>
            <TooltipContent>{{ $t("items.show_advanced_view_options") }}</TooltipContent>
          </Tooltip>
        </TooltipProvider>
        <Button size="sm" :disabled="saving" data-testid="location-save" @click="saveLocation(true)">
          <MdiLoading v-if="saving" class="animate-spin" />
          <MdiContentSaveOutline v-else />
          {{ $t("global.save") }}
        </Button>
      </div>
      <EntityWriteStatus :status="writeStatus" test-id="location-edit-write-status" class="mb-3" />
      <div v-if="!requestPending" class="space-y-6">
        <BaseCard class="overflow-visible">
          <template #title> {{ $t("locations.update_location") }} </template>
          <div class="mb-6 grid gap-4 border-t px-5 pt-2 md:grid-cols-2">
            <!-- #253 placement/type hook: connect moves and type changes through buildEntityMoveDraft/useEntityWrite. -->
            <div :class="{ 'pointer-events-none opacity-60': localWriteMode }" :aria-disabled="localWriteMode">
              <LocationSelector
                v-model="parent"
                :label="$t('components.location.selector.parent_location')"
                :current-location="item"
              />
            </div>
            <TagSelector v-model="item.tagIds" :tags="tags" />
            <div
              class="flex flex-col gap-1"
              :class="{ 'pointer-events-none opacity-60': localWriteMode }"
              :aria-disabled="localWriteMode"
            >
              <Label class="px-1">{{ $t("global.entity_type") }}</Label>
              <EntitySelector
                :entity-types="entityTypeStore.allTypes"
                :selected-entity-type="item.entityType?.id"
                @entity-type-changed="id => (item.entityType = entityTypeStore.findById(id))"
              />
            </div>
            <p
              v-if="localWriteMode"
              class="text-xs text-muted-foreground md:col-span-2"
              data-testid="offline-placement-notice"
            >
              {{ $t("offline.entity_form.placement_unavailable") }}
            </p>
          </div>

          <div class="border-t sm:p-0">
            <div v-for="field in mainFields" :key="field.ref" class="grid grid-cols-1 sm:divide-y">
              <div class="border-b px-4 pb-4 pt-2 sm:px-6">
                <FormTextArea
                  v-if="field.type === 'textarea'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <MarkdownEditor
                  v-else-if="field.type === 'markdown'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'text'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  type="text"
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'number'"
                  v-model.number="item[field.ref]"
                  type="number"
                  step="any"
                  :label="$t(field.label)"
                  inline
                />
                <FormCheckbox
                  v-else-if="field.type === 'checkbox'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                />
              </div>
            </div>
          </div>
        </BaseCard>

        <BaseCard v-if="preferences.editorAdvancedView">
          <template #title> {{ $t("items.custom_fields") }} </template>
          <div class="space-y-4 divide-y border-t px-5">
            <div
              v-for="(field, idx) in item.fields"
              :key="`field-${idx}`"
              class="grid grid-cols-2 gap-2 pt-4 md:grid-cols-4"
            >
              <FormTextField v-model="field.name" :label="$t('global.title')" />
              <div class="col-span-3 flex items-end">
                <FormTextField v-model="field.textValue" :label="$t('global.value')" :max-length="500" />
                <Tooltip>
                  <TooltipTrigger as-child>
                    <Button size="icon" variant="destructive" class="ml-2" @click="item.fields.splice(idx, 1)">
                      <MdiDelete />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{{ $t("global.delete") }}</TooltipContent>
                </Tooltip>
              </div>
            </div>
          </div>
          <div class="mt-4 flex justify-end px-5 pb-4">
            <Button size="sm" @click="addField"> {{ $t("global.add") }} </Button>
          </div>
        </BaseCard>

        <EntityEditAttachments
          :entity-id="item.id"
          :attachments="item.attachments"
          :prepared="localWriteMode"
          :allow-extended-types="false"
          @update:attachments="item.attachments = $event"
          @uploaded="saveLocation(false)"
        />
      </div>
    </section>
  </div>
</template>
