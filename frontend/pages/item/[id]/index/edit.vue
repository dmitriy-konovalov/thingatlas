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
  import FormDatePicker from "~/components/Form/DatePicker.vue";
  import FormCheckbox from "~/components/Form/Checkbox.vue";
  import LocationSelector from "~/components/Location/Selector.vue";
  import ItemSelector from "~/components/Item/Selector.vue";
  import TagSelector from "~/components/Tag/Selector.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import EditSaveFooter from "~/components/Item/EditSaveFooter.vue";
  import { Card } from "~/components/ui/card";
  import EntitySelector from "~/components/Entity/Selector.vue";
  import { useEntityTypeStore } from "~/stores/entityTypes";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";
  import EntityWriteStatus from "~/components/Entity/WriteStatus.vue";
  import EntityEditAttachments from "~/components/Entity/EditAttachments.vue";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineRefresh } from "~/composables/use-offline-view-version";
  import { useEntityEditWrite, useEntityWrite } from "~/composables/use-entity-write";
  import type { OfflineWriteSnapshot } from "~~/lib/offline";
  import {
    createUuid,
    type OfflineEntityFieldInput,
    type OfflineEntityPlacement,
    type OfflineEntityScalarKey,
  } from "~~/lib/offline/entity-forms";
  import { buildEntityMoveActionDraft } from "~~/lib/offline/entity-actions";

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

  const itemId = computed<string>(() => route.params.id as string);

  const tagStore = useTagStore();
  const tags = computed(() => tagStore.tags);

  const item = ref<EntityOut & { tagIds: string[] }>(null as never);
  let loadedEntityId: string | null = null;

  const { saving, captureBaseline, saveLocalEdit } = useEntityEditWrite(entityWrite, {
    entityId: itemId,
    failureMessageKey: "items.toast.failed_save",
    values: () =>
      item.value
        ? {
            scalars: item.value as unknown as Partial<Record<OfflineEntityScalarKey, unknown>>,
            tagIds: item.value.tagIds,
            fields: item.value.fields as unknown as OfflineEntityFieldInput[],
          }
        : null,
    onScalarsRebased: values => {
      if (item.value) {
        Object.assign(item.value, values);
      }
    },
    onTagsRebased: tagIds => {
      if (item.value) {
        item.value.tagIds = tagIds;
      }
    },
    onFieldsNormalized: fields => {
      if (item.value) {
        item.value.fields = fields as unknown as EntityFieldData[];
      }
    },
    onPlacementRebased: applyItemPlacement,
    moveValues: () =>
      item.value
        ? {
            parentId: formParentId(),
            locationId: formLocationId(),
            entityTypeId: item.value.entityType?.id ?? null,
            syncChildEntityLocations: Boolean(item.value.syncChildEntityLocations),
          }
        : null,
    beforeSave: () => {
      if (!item.value.entityType) {
        toast.error(t("items.toast.failed_save"));
        return false;
      }
      return true;
    },
    detailPath: id => (item.value?.entityType?.isLocation ? `/location/${id}` : `/item/${id}`),
    savedMessageKey: "items.toast.item_saved",
  });

  const { refresh } = useAsyncData(async () => {
    const currentId = itemId.value;
    const { data, error } = await reader.items.get(currentId);
    if (error) {
      toast.error(t("items.toast.failed_load_item"));
      navigateTo("/home");
      return;
    }

    if (loadedEntityId !== currentId) {
      loadedEntityId = currentId;
      if (data.parent && data.parent.entityType && !data.parent.entityType.isLocation) {
        parent.value = data.parent;
      } else {
        parent.value = undefined;
      }

      // The "Location" selector shows the resolved location (nearest ancestor
      // that is a location-type entity), not the direct parent — when the item
      // sits inside another item, the parent is shown in "Parent Item" and the
      // location stays e.g. "Attic" (#1589).
      location.value = data.location ?? (data.parent?.entityType?.isLocation ? data.parent : null);
      // locationId is only set when the item has its own location, so it tells us
      // whether to keep sending it back or let the item follow its parent (#1688).
      locationExplicit.value = !!data.locationId;
      item.value = {
        ...data,
        tagIds: data.tags.map(l => l.id) ?? [],
      };
    } else if (item.value) {
      item.value.attachments = data.attachments;
    }

    // A background refresh rebases server-confirmed changes onto untouched
    // fields instead of replacing the whole form and losing user edits.
    await captureBaseline();

    return data;
  });

  watch(itemId, () => {
    item.value = null as never;
    parent.value = undefined;
    location.value = undefined;
    locationExplicit.value = false;
    void refresh();
  });

  onMounted(() => {
    refresh();
  });

  useOfflineRefresh(
    () => refresh(),
    () => localWriteMode.value
  );

  function placementEntity(id: string | null, snapshot: OfflineWriteSnapshot) {
    if (!id) {
      return null;
    }
    const entity = snapshot.entities.find(entry => entry.id === id);
    return entity ? { id: entity.id, name: entity.name } : null;
  }

  function resolvedLocationFromSnapshot(snapshot: OfflineWriteSnapshot) {
    let current = snapshot.entities.find(entry => entry.id === itemId.value);
    const seen = new Set<string>();
    while (current && !seen.has(current.id)) {
      seen.add(current.id);
      if (current.locationId) {
        const explicit = snapshot.entities.find(entry => entry.id === current!.locationId);
        if (explicit) {
          return placementEntity(explicit.id, snapshot);
        }
      }
      if (!current.parentId) {
        return null;
      }
      const parentEntity = snapshot.entities.find(entry => entry.id === current!.parentId);
      if (!parentEntity) {
        return null;
      }
      const parentType = snapshot.entityTypes.find(type => type.id === parentEntity.entityTypeId);
      if (parentType?.isLocation) {
        return placementEntity(parentEntity.id, snapshot);
      }
      current = parentEntity;
    }
    return null;
  }

  function applyItemPlacement(placement: OfflineEntityPlacement, snapshot: OfflineWriteSnapshot) {
    if (!item.value) {
      return;
    }
    if (placement.entityTypeId) {
      const entityType = entityTypeStore.findById(placement.entityTypeId);
      if (entityType) {
        item.value.entityType = entityType;
      }
    }
    item.value.syncChildEntityLocations = placement.syncChildEntityLocations;
    const parentEntity = placement.parentId
      ? snapshot.entities.find(entry => entry.id === placement.parentId)
      : undefined;
    const parentType = parentEntity
      ? snapshot.entityTypes.find(type => type.id === parentEntity.entityTypeId)
      : undefined;
    parent.value = parentEntity && !parentType?.isLocation ? placementEntity(parentEntity.id, snapshot) : undefined;
    location.value = resolvedLocationFromSnapshot(snapshot);
    locationExplicit.value = placement.locationId !== null;
  }

  function formParentId(): string | null {
    return parent.value?.id || location.value?.id || null;
  }

  function formLocationId(): string | null {
    return parent.value?.id && locationExplicit.value ? location.value?.id || null : null;
  }

  async function saveItem(redirect: boolean) {
    if (!location.value?.id && !parent.value?.id) {
      toast.error(t("items.toast.failed_save_no_location"));
      return;
    }
    if (!item.value.entityType) {
      toast.error(t("items.toast.failed_save"));
      return;
    }
    if (entityWrite.offline.isReadOnly.value) {
      toast.error(t("offline.read_only_action"));
      return;
    }

    const isConvertingToLocation = item.value.entityType?.isLocation;
    if (localWriteMode.value) {
      await saveLocalEdit(redirect);
      return;
    }

    saving.value = true;
    if (isConvertingToLocation) {
      const { isCanceled } = await confirm.open(t("items.edit.change_entity_type_confirm"));
      if (isCanceled) {
        saving.value = false;
        return;
      }
    }

    let purchasePrice = 0;
    let soldPrice = 0;
    if (item.value.purchasePrice) {
      purchasePrice = item.value.purchasePrice;
    }
    if (item.value.soldPrice) {
      soldPrice = item.value.soldPrice;
    }

    console.log((item.value.purchasePrice ??= 0));
    console.log((item.value.soldPrice ??= 0));

    const payload: EntityUpdate = {
      ...item.value,
      // A selected parent item is the entity's real parent; otherwise the
      // item hangs directly off the chosen location.
      parentId: parent.value?.id || location.value?.id || null,
      // Only when it's inside another item and the user picked a location —
      // echoing back an inherited one would pin it (#1688).
      locationId: parent.value?.id && locationExplicit.value ? location.value?.id || null : null,
      tagIds: item.value.tagIds,
      assetId: item.value.assetId,
      purchasePrice,
      soldPrice,
      // Date-only fields stay as YYYY-MM-DD strings — see types.Date on the
      // backend. The form/picker hold strings; sending the spread above is
      // sufficient.
      syncChildEntityLocations: item.value.syncChildEntityLocations,
      entityTypeId: item.value.entityType.id,
    };

    const { error, data, status } = await api.items.update(itemId.value, payload);

    saving.value = false;

    if (error) {
      showCommercialError(status, data, "items.toast.failed_save");
      return;
    }

    toast.success(t("items.toast.item_saved"));
    if (isConvertingToLocation) {
      navigateTo("/location/" + itemId.value);
    } else if (redirect) {
      navigateTo("/item/" + itemId.value);
    }
  }

  type NonNullableStringKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends string ? K : never]: any }>;
  type NonNullableNumberKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends number ? K : never]: any }>;
  type BooleanKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends boolean ? K : never]: any }>;
  type DateKeys<T> = Extract<keyof T, keyof { [K in keyof T as T[K] extends Date | string ? K : never]: any }>;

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
    min?: number;
  };

  interface BoolFormField {
    type: "checkbox";
    label: string;
    ref: BooleanKeys<EntityOut>;
  }

  type DateFormField = {
    type: "date";
    label: string;
    ref: DateKeys<EntityOut>;
  };

  type FormField = TextFormField | BoolFormField | DateFormField | NumberFormField;

  const mainFields: FormField[] = [
    {
      type: "text",
      label: "items.name",
      ref: "name",
      maxLength: 255,
      minLength: 1,
    },
    {
      type: "number",
      label: "items.quantity",
      ref: "quantity",
      min: 0,
    },
    {
      type: "markdown",
      label: "items.description",
      ref: "description",
      maxLength: 1000,
    },
    {
      type: "text",
      label: "items.serial_number",
      ref: "serialNumber",
      maxLength: 255,
    },
    {
      type: "text",
      label: "items.model_number",
      ref: "modelNumber",
      maxLength: 255,
    },
    {
      type: "text",
      label: "items.manufacturer",
      ref: "manufacturer",
      maxLength: 255,
    },
    {
      type: "markdown",
      label: "items.notes",
      ref: "notes",
      maxLength: 1000,
    },
    {
      type: "checkbox",
      label: "items.insured",
      ref: "insured",
    },
    {
      type: "checkbox",
      label: "items.archived",
      ref: "archived",
    },
    {
      type: "text",
      label: "items.asset_id",
      ref: "assetId",
    },
  ];

  const purchaseFields: FormField[] = [
    {
      type: "text",
      label: "items.purchased_from",
      ref: "purchaseFrom",
      maxLength: 255,
    },
    {
      type: "number",
      label: "items.purchase_price",
      ref: "purchasePrice",
    },
    {
      type: "date",
      label: "items.purchase_date",
      ref: "purchaseDate",
    },
  ];

  const warrantyFields: FormField[] = [
    {
      type: "checkbox",
      label: "items.lifetime_warranty",
      ref: "lifetimeWarranty",
    },
    {
      type: "date",
      label: "items.warranty_expires",
      ref: "warrantyExpires",
    },
    {
      type: "textarea",
      label: "items.warranty_details",
      ref: "warrantyDetails",
      maxLength: 1000,
    },
  ];

  const soldFields: FormField[] = [
    {
      type: "text",
      label: "items.sold_to",
      ref: "soldTo",
      maxLength: 255,
    },
    {
      type: "number",
      label: "items.sold_price",
      ref: "soldPrice",
    },
    {
      type: "date",
      label: "items.sold_at",
      ref: "soldDate",
    },
  ];

  const confirm = useConfirm();

  function addField() {
    item.value.fields.push({
      id: localWriteMode.value ? createUuid() : null,
      name: "Field Name",
      type: "text",
      textValue: "",
      numberValue: 0,
      booleanValue: false,
      timeValue: null,
    } as unknown as EntityFieldData);
  }

  const { query, results, isLoading, triggerSearch } = useItemSearch(api, { immediate: false });
  const parent = ref();
  // Resolved location shown in the "Location" selector. Kept separate from
  // `parent` (the "Parent Item" selector): when a parent item is chosen it
  // becomes the entity's real parent, while this stays the location the item
  // ultimately lives in (#1589).
  const location = ref();
  // True when `location` is the user's own choice, not inherited. Only explicit
  // choices are written back, so nested items follow their parent by default.
  const locationExplicit = ref(false);

  async function keyboardSave(e: KeyboardEvent) {
    // Cmd + S
    if (e.metaKey && e.key === "s") {
      e.preventDefault();
      await saveItem(!e.shiftKey);
    }

    // Ctrl + S
    if (e.ctrlKey && e.key === "s") {
      e.preventDefault();
      await saveItem(!e.shiftKey);
    }
  }

  async function maybeSyncWithParentLocation() {
    if (parent.value && parent.value.id) {
      const { data, error } = await reader.items.get(parent.value.id);

      if (error) {
        toast.error(t("items.toast.error_loading_parent_data"));
        return;
      }

      // Show where it lands by default, i.e. the parent's location (#1589).
      // Leave a location the user picked alone — overwriting it here is what
      // made "child of X, stored in Y" impossible (#1688).
      if (!locationExplicit.value) {
        location.value = data.location ?? (data.parent?.entityType?.isLocation ? data.parent : null);
      }
      if (data.syncChildEntityLocations) {
        toast.info(t("items.toast.sync_child_location"));
      }
    }
  }

  function onLocationChanged() {
    // Location says where the item is stored, not what it belongs to, so the
    // parent stays selected (#1688).
    locationExplicit.value = !!location.value?.id;
  }

  async function queueSyncChildEntityLocationsLocally(): Promise<void> {
    if (!item.value.entityType) {
      return;
    }
    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!client || !collectionId) {
      return;
    }
    const previous = item.value.syncChildEntityLocations;
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (!view?.snapshot) {
      item.value.syncChildEntityLocations = !previous;
      return;
    }
    const draft = buildEntityMoveActionDraft(
      itemId.value,
      { snapshot: view.snapshot, operations: view.operations },
      {
        parentId: formParentId(),
        locationId: formLocationId(),
        entityTypeId: item.value.entityType.id,
        syncChildEntityLocations: Boolean(item.value.syncChildEntityLocations),
      }
    );
    if (!draft) {
      return;
    }
    const result = await entityWrite.saveDraft(draft, { collectionId });
    if (result.kind !== "queued") {
      item.value.syncChildEntityLocations = !previous;
      toast.error(t("items.toast.failed_save"));
      return;
    }
    toast.success(t("offline.entity_form.status_local"));
    await captureBaseline();
  }

  async function syncChildEntityLocations() {
    if (localWriteMode.value) {
      await queueSyncChildEntityLocationsLocally();
      return;
    }
    if (!location.value?.id && !parent.value?.id) {
      toast.error(t("items.toast.failed_save_no_location"));
      return;
    }
    if (!item.value.entityType) {
      toast.error(t("items.toast.failed_save"));
      return;
    }

    const payload: EntityUpdate = {
      ...item.value,
      parentId: parent.value?.id || location.value?.id || null,
      locationId: parent.value?.id && locationExplicit.value ? location.value?.id || null : null,
      tagIds: item.value.tagIds,
      assetId: item.value.assetId,
      syncChildEntityLocations: item.value.syncChildEntityLocations,
      entityTypeId: item.value.entityType.id,
    };

    const { error, data, status } = await api.items.update(itemId.value, payload);

    if (error) {
      showCommercialError(status, data, "items.toast.failed_save");
      return;
    }

    if (!item.value.syncChildEntityLocations) {
      toast.success(t("items.toast.child_items_location_no_longer_synced"));
    } else {
      toast.success(t("items.toast.child_items_location_synced"));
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
        <Button size="sm" :disabled="saving" @click="saveItem(true)">
          <MdiLoading v-if="saving" class="animate-spin" />
          <MdiContentSaveOutline v-else />
          {{ $t("global.save") }}
        </Button>
      </div>
      <EntityWriteStatus :status="writeStatus" test-id="item-edit-write-status" class="mb-3" />
      <div class="space-y-6">
        <BaseCard class="overflow-visible">
          <template #title> {{ $t("items.edit_details") }} </template>
          <div class="mb-6 grid gap-4 border-t px-5 pt-2 md:grid-cols-2">
            <div data-testid="item-location-field">
              <LocationSelector v-model="location" @update:model-value="onLocationChanged()" />
            </div>
            <div data-testid="item-parent-field">
              <ItemSelector
                v-model="parent"
                v-model:search="query"
                :items="results"
                item-text="name"
                :label="$t('items.parent_item')"
                no-results-text="Type to search..."
                :exclude-items="[item]"
                :is-loading="isLoading"
                :trigger-search="triggerSearch"
                @update:model-value="maybeSyncWithParentLocation()"
              />
            </div>
            <div class="flex flex-col gap-2" data-testid="item-sync-field">
              <Label class="px-1">{{ $t("items.sync_child_locations") }}</Label>
              <Switch v-model="item.syncChildEntityLocations" @update:model-value="syncChildEntityLocations()" />
            </div>
            <TagSelector v-model="item.tagIds" :tags="tags" :allow-create="!localWriteMode" />
            <div class="flex flex-col gap-1" data-testid="item-entity-type-field">
              <Label class="px-1">{{ $t("global.entity_type") }}</Label>
              <EntitySelector
                :entity-types="entityTypeStore.allTypes"
                :selected-entity-type="item.entityType?.id"
                @entity-type-changed="id => (item.entityType = entityTypeStore.findById(id))"
              />
            </div>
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
                  :min="field.min"
                  :label="$t(field.label)"
                  inline
                />
                <FormDatePicker
                  v-else-if="field.type === 'date'"
                  v-model="item[field.ref]"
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
          <EditSaveFooter :saving="saving" test-id="item-save-details" @save="saveItem(true)" />
        </BaseCard>

        <BaseCard v-if="preferences.editorAdvancedView">
          <template #title> {{ $t("items.custom_fields") }} </template>
          <div class="space-y-4 divide-y border-t px-5">
            <div
              v-for="(field, idx) in item.fields"
              :key="`field-${idx}`"
              class="grid grid-cols-2 gap-2 pt-4 md:grid-cols-4"
            >
              <!-- <FormSelect v-model:value="field.type" label="Field Type" :items="fieldTypes" value-key="value" /> -->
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
          <EditSaveFooter :saving="saving" test-id="item-save-custom-fields" @save="saveItem(true)">
            <Button type="button" size="sm" variant="outline" class="h-10" @click="addField">
              {{ $t("global.add") }}
            </Button>
          </EditSaveFooter>
        </BaseCard>

        <EntityEditAttachments
          :entity-id="item.id"
          :attachments="item.attachments"
          :prepared="localWriteMode"
          @update:attachments="item.attachments = $event"
          @uploaded="saveItem(false)"
        />

        <Card v-if="preferences.editorAdvancedView" class="overflow-visible shadow-xl">
          <div class="px-4 py-5 sm:px-6">
            <h3 class="text-lg font-medium leading-6">{{ $t("items.purchase_details") }}</h3>
          </div>
          <div class="border-t sm:p-0">
            <div v-for="field in purchaseFields" :key="field.ref" class="grid grid-cols-1 sm:divide-y">
              <div class="border-b px-4 pb-4 pt-2 sm:px-6">
                <FormTextArea
                  v-if="field.type === 'textarea'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'text'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'number'"
                  v-model.number="item[field.ref]"
                  type="number"
                  step="any"
                  :min="field.min"
                  :label="$t(field.label)"
                  inline
                />
                <FormDatePicker
                  v-else-if="field.type === 'date'"
                  v-model="item[field.ref]"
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
          <EditSaveFooter :saving="saving" test-id="item-save-purchase" @save="saveItem(true)" />
        </Card>

        <Card v-if="preferences.editorAdvancedView" class="overflow-visible shadow-xl">
          <div class="px-4 py-5 sm:px-6">
            <h3 class="text-lg font-medium leading-6">{{ $t("items.warranty_details") }}</h3>
          </div>
          <div class="border-t sm:p-0">
            <div v-for="field in warrantyFields" :key="field.ref" class="grid grid-cols-1 sm:divide-y">
              <div class="border-b px-4 pb-4 pt-2 sm:px-6">
                <FormTextArea
                  v-if="field.type === 'textarea'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'text'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'number'"
                  v-model.number="item[field.ref]"
                  type="number"
                  step="any"
                  :min="field.min"
                  :label="$t(field.label)"
                  inline
                />
                <FormDatePicker
                  v-else-if="field.type === 'date'"
                  v-model="item[field.ref]"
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
          <EditSaveFooter :saving="saving" test-id="item-save-warranty" @save="saveItem(true)" />
        </Card>

        <Card v-if="preferences.editorAdvancedView" class="overflow-visible shadow-xl">
          <div class="px-4 py-5 sm:px-6">
            <h3 class="text-lg font-medium leading-6">{{ $t("items.sold_details") }}</h3>
          </div>
          <div class="border-t sm:p-0">
            <div v-for="field in soldFields" :key="field.ref" class="grid grid-cols-1 sm:divide-y">
              <div class="border-b px-4 pb-4 pt-2 sm:px-6">
                <FormTextArea
                  v-if="field.type === 'textarea'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'text'"
                  v-model="item[field.ref]"
                  :label="$t(field.label)"
                  inline
                  :max-length="field.maxLength"
                  :min-length="field.minLength"
                />
                <FormTextField
                  v-else-if="field.type === 'number'"
                  v-model.number="item[field.ref]"
                  type="number"
                  step="any"
                  :min="field.min"
                  :label="$t(field.label)"
                  inline
                />
                <FormDatePicker
                  v-else-if="field.type === 'date'"
                  v-model="item[field.ref]"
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
          <EditSaveFooter :saving="saving" test-id="item-save-sold" @save="saveItem(true)" />
        </Card>
      </div>
    </section>
  </div>
</template>
