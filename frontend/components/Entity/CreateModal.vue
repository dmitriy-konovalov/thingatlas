<template>
  <BaseModal :dialog-id="DialogID.CreateEntity">
    <template #title>
      <div class="flex items-center gap-2 text-nowrap">
        <span>{{ $t("global.create") }}</span>
        <EntitySelector
          :selected-entity-type="selectedEntityType?.id"
          :entity-types="subItemCreate ? entityTypes.filter(t => !t.isLocation) : entityTypes"
          size="sm"
          @entity-type-changed="onEntityTypeChanged"
        />
      </div>
    </template>
    <template #header-actions>
      <div class="flex gap-2">
        <TooltipProvider :delay-duration="0">
          <!-- Template selector button -->
          <Tooltip v-if="!selectedEntityType?.isLocation">
            <TooltipTrigger>
              <TemplateSelector v-model="selectedTemplate" compact @template-selected="handleTemplateSelected" />
            </TooltipTrigger>
            <TooltipContent>
              <p>{{ $t("components.template.apply_template") }}</p>
            </TooltipContent>
          </Tooltip>

          <ButtonGroup>
            <Tooltip>
              <TooltipTrigger>
                <Button variant="outline" :disabled="loading" size="icon" data-pos="start" @click="openQrScannerPage()">
                  <MdiBarcodeScan class="size-5" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                <p>{{ $t("components.entity.create_modal.product_tooltip_scan_barcode") }}</p>
              </TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger>
                <Button variant="outline" :disabled="loading" size="icon" data-pos="end" @click="openBarcodeDialog()">
                  <MdiBarcode class="size-5" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                <p>{{ $t("components.entity.create_modal.product_tooltip_input_barcode") }}</p>
              </TooltipContent>
            </Tooltip>
          </ButtonGroup>
        </TooltipProvider>
      </div>
    </template>

    <form class="flex min-w-0 flex-col gap-2" @submit.prevent="create()">
      <LocationSelector
        v-model="form.location"
        :label="selectedEntityType?.isLocation ? $t('components.location.selector.parent_location') : undefined"
      />

      <!-- Template Info Display - Collapsible banner with distinct styling -->
      <div v-if="templateData" class="rounded-lg border-l-4 border-l-primary bg-primary/5 p-3">
        <div class="flex items-start justify-between gap-2">
          <div class="flex flex-1 items-start gap-2">
            <MdiFileDocumentOutline class="mt-0.5 size-4 shrink-0 text-primary" />
            <div class="flex-1">
              <h4 class="text-sm font-medium text-foreground">
                {{ $t("components.template.using_template", { name: templateData.name }) }}
              </h4>
              <button
                type="button"
                class="mt-1 flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
                @click="showTemplateDetails = !showTemplateDetails"
              >
                <span v-if="!showTemplateDetails">{{ $t("components.template.show_defaults") }}</span>
                <span v-else>{{ $t("components.template.hide_defaults") }}</span>
                <MdiChevronDown class="size-4 transition-transform" :class="{ 'rotate-180': showTemplateDetails }" />
              </button>
            </div>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            class="size-7 shrink-0"
            :aria-label="$t('components.entity.create_modal.clear_template')"
            @click="clearTemplate"
          >
            <MdiClose class="size-4" />
          </Button>
        </div>

        <!-- Collapsible details section -->
        <div v-if="showTemplateDetails" class="mt-3 border-t border-primary/20 pt-3">
          <div class="flex flex-col gap-2 text-xs text-muted-foreground">
            <p v-if="templateData.description" class="text-foreground/80">{{ templateData.description }}</p>
            <div class="grid grid-cols-2 gap-x-4 gap-y-1">
              <div v-if="templateData.defaultName">
                <span class="font-medium">{{ $t("global.title") }}:</span> {{ templateData.defaultName }}
              </div>
              <div>
                <span class="font-medium">{{ $t("global.quantity") }}:</span> {{ templateData.defaultQuantity }}
              </div>
              <div>
                <span class="font-medium">{{ $t("global.insured") }}:</span>
                {{ templateData.defaultInsured ? $t("global.yes") : $t("global.no") }}
              </div>
              <div v-if="templateData.defaultManufacturer">
                <span class="font-medium">{{ $t("components.template.form.manufacturer") }}:</span>
                {{ templateData.defaultManufacturer }}
              </div>
              <div v-if="templateData.defaultModelNumber">
                <span class="font-medium">{{ $t("components.template.form.model_number") }}:</span>
                {{ templateData.defaultModelNumber }}
              </div>
              <div v-if="templateData.defaultLifetimeWarranty">
                <span class="font-medium">{{ $t("components.template.form.lifetime_warranty") }}:</span>
                {{ $t("global.yes") }}
              </div>
              <div v-if="templateData.defaultLocation">
                <span class="font-medium">{{ $t("components.template.form.location") }}:</span>
                {{ templateData.defaultLocation.name }}
              </div>
            </div>
            <div v-if="templateData.defaultTags && templateData.defaultTags.length > 0" class="mt-1">
              <span class="font-medium">{{ $t("global.tags") }}:</span>
              {{ templateData.defaultTags.map((t: any) => t.name).join(", ") }}
            </div>
            <div v-if="templateData.defaultDescription" class="mt-1">
              <p class="font-medium">{{ $t("components.template.form.item_description") }}:</p>
              <p class="ml-2">{{ templateData.defaultDescription }}</p>
            </div>
            <div v-if="templateData.fields && templateData.fields.length > 0" class="mt-1">
              <p class="font-medium">{{ $t("components.template.form.custom_fields") }}:</p>
              <ul class="ml-4 flex list-none flex-col gap-1">
                <li v-for="field in templateData.fields" :key="field.id">
                  <span class="font-medium">{{ field.name }}:</span>
                  <span> {{ field.textValue || $t("components.template.empty_value") }}</span>
                </li>
              </ul>
            </div>
          </div>
        </div>
      </div>

      <ItemSelector
        v-if="subItemCreate"
        v-model="parent"
        v-model:search="query"
        :label="$t('components.entity.create_modal.parent_item')"
        :items="results"
        item-text="name"
        :no-results-text="$t('components.entity.create_modal.item_selector_no_results_text')"
        :is-loading="isLoading"
        :trigger-search="triggerSearch"
      />
      <FormTextField
        ref="nameInput"
        v-model="form.name"
        :trigger-focus="focused"
        :autofocus="true"
        :label="
          $t('components.entity.create_modal.entity_name', {
            type: selectedTypeName,
          })
        "
        :max-length="255"
        :min-length="1"
      />
      <FormTextField
        v-if="!selectedEntityType?.isLocation"
        v-model.number="form.quantity"
        :label="
          $t('components.entity.create_modal.entity_quantity', {
            type: selectedTypeName,
          })
        "
        type="number"
        step="any"
        :min="0"
      />
      <FormTextArea
        v-model="form.description"
        :label="
          $t('components.entity.create_modal.entity_description', {
            type: selectedTypeName,
          })
        "
        :max-length="1000"
      />
      <TagSelector v-model="form.tags" :tags="tags ?? []" :allow-create="!localWriteMode" />
      <EntityCreateAttachments
        v-model="form.photos"
        v-model:local-files="form.localFiles"
        v-model:local-links="form.localLinks"
        :prepared="localWriteMode"
        :label="
          $t('components.entity.create_modal.entity_photo', {
            type: selectedTypeName,
          })
        "
        :button-label="$t('components.entity.create_modal.upload_photos')"
      />
      <EntityWriteStatus :status="writeStatus" test-id="entity-create-write-status" />
      <div class="mt-4 flex flex-row-reverse">
        <ButtonGroup>
          <Button :disabled="loading" type="submit" class="group">
            <div class="relative mx-2">
              <div
                class="absolute inset-0 flex items-center justify-center transition-transform duration-300 group-hover:rotate-[360deg]"
              >
                <MdiPackageVariant class="size-5 group-hover:hidden" />
                <MdiPackageVariantClosed class="hidden size-5 group-hover:block" />
              </div>
            </div>
            {{ $t("global.create") }}
          </Button>
          <Button variant="outline" :disabled="loading" type="button" @click="create(false)">
            {{ $t("global.create_and_add") }}
          </Button>
        </ButtonGroup>
      </div>
    </form>
  </BaseModal>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { toast } from "@/components/ui/sonner";
  import { Button, ButtonGroup } from "~/components/ui/button";
  import BaseModal from "@/components/App/CreateModal.vue";
  import type {
    EntityCreate,
    EntityTemplateOut,
    EntityTemplateSummary,
    EntityOut,
    EntitySummary,
    EntityTypeSummary,
  } from "~~/lib/api/types/data-contracts";
  import { useTagStore } from "~/stores/tags";
  import { useLocationStore } from "~~/stores/locations";
  import MdiBarcode from "~icons/mdi/barcode";
  import MdiBarcodeScan from "~icons/mdi/barcode-scan";
  import MdiPackageVariant from "~icons/mdi/package-variant";
  import MdiPackageVariantClosed from "~icons/mdi/package-variant-closed";
  import MdiFileDocumentOutline from "~icons/mdi/file-document-outline";
  import MdiChevronDown from "~icons/mdi/chevron-down";
  import MdiClose from "~icons/mdi/close";
  import { AttachmentTypes } from "~~/lib/api/types/non-generated";
  import { useDialog, useDialogHotkey } from "~/components/ui/dialog-provider";
  import TagSelector from "~/components/Tag/Selector.vue";
  import ItemSelector from "~/components/Item/Selector.vue";
  import TemplateSelector from "~/components/Template/Selector.vue";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "~/components/ui/tooltip";
  import LocationSelector from "~/components/Location/Selector.vue";
  import FormTextField from "~/components/Form/TextField.vue";
  import FormTextArea from "~/components/Form/TextArea.vue";
  import { dataURLtoFile, type PhotoPreview } from "~/components/Form/photo-uploader";
  import { useEntityTypeStore } from "~~/stores/entityTypes";
  import { entityTypeName } from "~/lib/entity-type-name";
  import EntitySelector from "~/components/Entity/Selector.vue";
  import EntityWriteStatus from "~/components/Entity/WriteStatus.vue";
  import EntityCreateAttachments from "~/components/Entity/CreateAttachments.vue";
  import { uploadPhotosUntilCommercialLimit } from "~/lib/api/growth-errors";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";
  import { useEntityWrite, type EntityWriteSaveResult } from "~/composables/use-entity-write";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { buildEntityCreateDraft, collectEntityDependencyCommandIds, createUuid } from "~~/lib/offline/entity-forms";
  import {
    attachmentOutgoingFileInput,
    buildAttachmentCreateFileDraft,
    buildAttachmentCreateLinkDraft,
    collectAttachmentDependencyCommandIds,
    normalizeOfflineAttachmentMimeType,
    normalizeOfflineAttachmentType,
    sanitizeOfflineAttachmentName,
    sha256Hex,
    type PendingOfflineAttachmentFile,
    type PendingOfflineAttachmentLink,
  } from "~~/lib/offline";
  import { buildCreateEntityFromTemplateDraft } from "~~/lib/offline/template-writes";
  import { templateWriteErrorTranslationKey } from "~/composables/use-template-writes";

  const { t, te } = useI18n();
  const showCommercialError = useCommercialErrorToast();
  const { openDialog, closeDialog, registerOpenDialogCallback } = useDialog();
  const entityWrite = useEntityWrite();
  const { localWriteMode, status: writeStatus } = entityWrite;
  const reader = useCollectionReader();

  useDialogHotkey(DialogID.CreateEntity, { code: "Digit1", shift: true }, () => ({
    baseType: "item",
  }));
  useDialogHotkey(DialogID.CreateEntity, { code: "Digit2", shift: true }, () => ({
    baseType: "location",
  }));

  const entityTypeStore = useEntityTypeStore();

  const api = useUserApi();

  const locationsStore = useLocationStore();
  const locations = computed(() => locationsStore.allLocations);

  const tagStore = useTagStore();
  const tags = computed(() => tagStore.tags);

  const route = useRoute();

  const parent = ref();
  const { query, results, isLoading, triggerSearch } = useItemSearch(api, { immediate: false });
  const subItemCreate = ref();

  const tagId = computed(() => {
    if (route.fullPath.includes("/tag/")) {
      return route.params.id;
    }
    return null;
  });

  const locationId = computed(() => {
    if (route.fullPath.includes("/location/")) {
      return route.params.id;
    }
    return null;
  });

  const itemId = computed(() => {
    if (route.fullPath.includes("/item/")) {
      return route.params.id;
    }
    return null;
  });

  const nameInput = ref<HTMLInputElement | null>(null);

  // Entity type selection
  const entityTypes = computed(() => entityTypeStore.allTypes);
  const selectedEntityType = ref<EntityTypeSummary | null>(null);
  const selectedTypeName = computed(() =>
    selectedEntityType.value
      ? entityTypeName(selectedEntityType.value, entityTypeStore.defaultTypeIds, t)
      : t("global.entity")
  );

  async function loadTemplate(id: string): Promise<EntityTemplateOut | null> {
    const { data, error } = await reader.templates.get(id);
    return error ? null : (data ?? null);
  }

  async function refreshLocalStoresForPreparedCollection(): Promise<void> {
    if (!localWriteMode.value) {
      return;
    }
    await Promise.allSettled([
      tagStore.refresh(),
      entityTypeStore.refresh(),
      locationsStore.refreshChildren(),
      locationsStore.refreshParents(),
      locationsStore.refreshTree(),
    ]);
  }

  async function onEntityTypeChanged(typeId: string) {
    const et = entityTypes.value.find(t => t.id === typeId);
    selectedEntityType.value = et || null;

    // A template the user picked explicitly takes precedence over the entity
    // type's default template, so don't overwrite it when the type changes.
    // (Locations don't use templates, so they still clear it below.)
    if (templateUserSelected.value && !et?.isLocation) {
      return;
    }

    if (localWriteMode.value) {
      selectedTemplate.value = null;
      templateData.value = null;
      templateUserSelected.value = false;
      showTemplateDetails.value = false;
      return;
    }

    // If the selected type has a default template and is not a location, auto-apply it
    if (et?.isLocation || !et?.defaultTemplateId || !et.defaultTemplate) {
      clearTemplate();
    } else {
      const data = await loadTemplate(et.defaultTemplateId);
      if (data) {
        selectedTemplate.value = {
          id: data.id,
          name: data.name,
          description: data.description,
        } as EntityTemplateSummary;
        templateData.value = data;
        form.quantity = data.defaultQuantity;
        if (data.defaultName) form.name = data.defaultName;
        if (data.defaultDescription) form.description = data.defaultDescription;
        if (data.defaultLocation) {
          const found = locations.value.find(l => l.id === data.defaultLocation!.id);
          if (found) form.location = found;
        }
        if (data.defaultTags && data.defaultTags.length > 0) {
          form.tags = data.defaultTags.map(l => l.id);
        }
        toast.success(t("components.template.toast.applied", { name: data.name }));
      }
    }
  }

  const LAST_TEMPLATE_KEY = "homebox:lastUsedTemplate";

  const loading = ref(false);
  const focused = ref(false);
  const selectedTemplate = ref<EntityTemplateSummary | null>(null);
  const templateData = ref<EntityTemplateOut | null>(null);
  // Tracks whether the current template was chosen explicitly by the user (vs.
  // auto-applied from an entity type's default template). User selections win.
  const templateUserSelected = ref(false);
  const showTemplateDetails = ref(false);
  const form = reactive({
    location: locations.value?.[0] ?? ({} as EntityOut),
    parentId: null,
    name: "",
    quantity: 1,
    description: "",
    color: "",
    // Populated by the barcode product-import flow; passed through on create (#1578).
    manufacturer: "",
    modelNumber: "",
    tags: [] as string[],
    photos: [] as PhotoPreview[],
    localFiles: [] as PendingOfflineAttachmentFile[],
    localLinks: [] as PendingOfflineAttachmentLink[],
  });

  // When a photo upload hits the owner's commercial limit after the item was
  // already created, the dialog stays open with the unsent photos and this id
  // so a retry uploads only the remaining files to the same item.
  const pendingPhotoItemId = ref<string | null>(null);
  // Prepared-copy counterpart: the entity command is already queued; a retry
  // saves only the remaining local photos against that entity command.
  const pendingLocalEntity = ref<{
    entityId: string;
    commandId: string;
    isLocation: boolean;
  } | null>(null);

  async function handleTemplateSelected(template: EntityTemplateSummary | null) {
    if (!template) {
      // Template was deselected, clear template data and remove from storage
      templateData.value = null;
      templateUserSelected.value = false;
      form.quantity = 1;
      localStorage.removeItem(LAST_TEMPLATE_KEY);
      return;
    }

    templateUserSelected.value = true;

    // Load full template details
    const data = await loadTemplate(template.id);
    if (!data) {
      toast.error(t("components.template.toast.load_failed"));
      return;
    }

    // Store template data for display and item creation
    templateData.value = data;

    // Pre-fill form with template defaults
    form.quantity = data.defaultQuantity;
    if (data.defaultName) {
      form.name = data.defaultName;
    }
    if (data.defaultDescription) {
      form.description = data.defaultDescription;
    }
    // Pre-fill location if template has one and current form doesn't
    if (data.defaultLocation && !form.location?.id) {
      const found = locations.value.find(l => l.id === data.defaultLocation!.id);
      if (found) {
        form.location = found;
      }
    }
    // Pre-fill tags from template
    if (data.defaultTags && data.defaultTags.length > 0) {
      form.tags = data.defaultTags.map(l => l.id);
    }

    // Save template ID to localStorage for persistence
    localStorage.setItem(LAST_TEMPLATE_KEY, template.id);

    toast.success(t("components.template.toast.applied", { name: data.name }));
  }

  async function restoreLastTemplate() {
    const lastTemplateId = localStorage.getItem(LAST_TEMPLATE_KEY);
    if (!lastTemplateId) return;

    // Load the template details
    const { data, error } = await reader.templates.get(lastTemplateId);
    if (error || !data) {
      // Template might have been deleted, clear the stored ID
      localStorage.removeItem(LAST_TEMPLATE_KEY);
      return;
    }

    // Set the template. A restored template reflects the user's last explicit
    // choice, so treat it as user-selected for override purposes.
    selectedTemplate.value = { id: data.id, name: data.name, description: data.description } as EntityTemplateSummary;
    templateData.value = data;
    templateUserSelected.value = true;
    form.quantity = data.defaultQuantity;
    if (data.defaultName) {
      form.name = data.defaultName;
    }
    if (data.defaultDescription) {
      form.description = data.defaultDescription;
    }
    // Pre-fill location if template has one
    if (data.defaultLocation) {
      const found = locations.value.find(l => l.id === data.defaultLocation!.id);
      if (found) {
        form.location = found;
      }
    }
    // Pre-fill tags from template
    if (data.defaultTags && data.defaultTags.length > 0) {
      form.tags = data.defaultTags.map(l => l.id);
    }
  }

  function clearTemplate() {
    selectedTemplate.value = null;
    templateData.value = null;
    templateUserSelected.value = false;
    showTemplateDetails.value = false;
    form.quantity = 1;
    localStorage.removeItem(LAST_TEMPLATE_KEY);
  }

  // Used at submit to tell "left at the default" from "stored elsewhere".
  const inheritedLocationId = ref<string | null>(null);

  function resolveInheritedLocation(entity: EntityOut | EntitySummary | null | undefined): string | null {
    if (!entity) return null;
    const resolved = (entity as EntityOut).location?.id;
    if (resolved) return resolved;
    return entity.parent?.entityType?.isLocation ? entity.parent.id : null;
  }

  const resolvedParent = ref<EntityOut | null>(null);
  let parentLookup = 0;

  watch(
    parent,
    async newParent => {
      if (newParent && newParent.id && subItemCreate.value) {
        form.parentId = newParent.id;
      } else {
        form.parentId = null;
      }

      const lookup = ++parentLookup;

      if (!newParent?.id) {
        inheritedLocationId.value = null;
        return;
      }

      if (resolvedParent.value?.id === newParent.id) {
        inheritedLocationId.value = resolveInheritedLocation(resolvedParent.value);
        return;
      }

      const { data, error } = await reader.items.get(newParent.id);
      if (lookup !== parentLookup) return;

      if (error || !data) {
        console.error("Parent item fetch error:", error);
        inheritedLocationId.value = resolveInheritedLocation(newParent);
        return;
      }

      resolvedParent.value = data;
      inheritedLocationId.value = resolveInheritedLocation(data);
    },
    { immediate: true }
  );

  const { shift } = useMagicKeys();
  function appendPhotos(photos: PhotoPreview[]) {
    form.photos = [...form.photos, ...photos];
  }

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.CreateEntity, async params => {
      await refreshLocalStoresForPreparedCollection();
      entityWrite.clearStatus();
      subItemCreate.value = false;
      pendingPhotoItemId.value = null;
      pendingLocalEntity.value = null;
      form.localFiles = [];
      form.localLinks = [];
      let parentItemLocationId = null;
      parent.value = {};
      resolvedParent.value = null;
      form.parentId = null;

      if (params.baseType === "item") {
        selectedEntityType.value = entityTypes.value.find(t => !t.isLocation) || null;

        subItemCreate.value = params.subItem;

        if (subItemCreate.value && itemId.value) {
          const itemIdRead = typeof itemId.value === "string" ? (itemId.value as string) : itemId.value[0]!;
          const { data, error } = await reader.items.get(itemIdRead);
          if (error || !data) {
            toast.error(t("components.entity.create_modal.toast.failed_load_parent"));
            console.error("Parent item fetch error:", error);
            return;
          }

          resolvedParent.value = data;
          parent.value = data;

          // What the sub-item inherits if left alone. Resolved location, not the
          // direct parent — those only match when the parent sits in one.
          parentItemLocationId = resolveInheritedLocation(data);
        }

        if (params.product) {
          form.name = params.product.item.name;
          form.description = params.product.item.description;
          // Carry the looked-up identifications into the create payload so the
          // created item isn't missing manufacturer/model (#1578).
          form.manufacturer = params.product.manufacturer ?? "";
          form.modelNumber = params.product.modelNumber ?? "";

          if (params.product.imageURL) {
            appendPhotos([
              {
                photoName: "product_view.jpg",
                fileBase64: params.product.imageBase64,
                primary: form.photos.length === 0,
                file: dataURLtoFile(params.product.imageBase64, "product_view.jpg"),
              },
            ]);
          }
        } else {
          // Restore last used template if available. Skipped for barcode
          // product imports: a template's defaults (name, quantity, …) would
          // clobber the just-looked-up product data, and the template create
          // endpoint has no way to carry manufacturer/model (#1578).
          await restoreLastTemplate();
        }
      } else {
        selectedEntityType.value = entityTypes.value.find(t => t.isLocation) || null;
      }

      const locId = locationId.value ? locationId.value : parentItemLocationId;

      if (locId) {
        const found = locations.value.find(l => l.id === locId);
        if (found) {
          form.location = found;
        }
      }

      if (tagId.value) {
        form.tags = tags.value.filter(l => l.id === tagId.value).map(l => l.id);
      }
    });

    onUnmounted(cleanup);
  });

  function resolveCreatePlacement(): {
    parentId: string | null;
    locationId: string | null;
  } {
    const isLocation = Boolean(selectedEntityType.value?.isLocation);
    const chosenLocationId = (form.location?.id as string) || null;
    if (isLocation) {
      return { parentId: chosenLocationId, locationId: null };
    }
    if (form.parentId) {
      return {
        parentId: form.parentId,
        locationId: chosenLocationId && chosenLocationId !== inheritedLocationId.value ? chosenLocationId : null,
      };
    }
    return { parentId: chosenLocationId, locationId: null };
  }

  async function createDependencies(entityTypeId: string): Promise<string[]> {
    if (!localWriteMode.value) {
      return [];
    }
    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!client || !collectionId) {
      return [];
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    const placement = resolveCreatePlacement();
    return collectEntityDependencyCommandIds(view?.operations, {
      parentId: placement.parentId,
      locationId: placement.locationId,
      tagIds: form.tags,
      entityTypeId,
    });
  }

  function buildCreateDraft(entityId: string, dependsOn: string[]) {
    const isLocation = Boolean(selectedEntityType.value?.isLocation);
    const { parentId, locationId } = resolveCreatePlacement();
    return buildEntityCreateDraft(
      {
        entityId,
        entityTypeId: selectedEntityType.value?.id || "",
        parentId,
        locationId,
        name: form.name,
        description: form.description,
        notes: "",
        quantity: isLocation ? 1 : form.quantity,
        insured: false,
        archived: false,
        manufacturer: form.manufacturer || "",
        modelNumber: form.modelNumber || "",
        lifetimeWarranty: false,
        warrantyDetails: "",
        tagIds: form.tags,
        fields: [],
      },
      { dependsOn }
    );
  }

  async function submitOnlineCreate(close: boolean): Promise<boolean> {
    let error, data, status;

    // If the selected entity type is a location, use the location creation endpoint
    if (selectedEntityType.value?.isLocation) {
      const result = await api.items.createLocation({
        name: form.name,
        description: form.description,
        parentId: form.location?.id || null,
        entityTypeId: selectedEntityType.value?.id || "",
        quantity: 1,
        tagIds: form.tags,
      });
      error = result.error;
      data = result.data;
      status = result.status;
    } else if (templateData.value) {
      // If a template is selected, use the template creation endpoint
      const templateRequest = {
        name: form.name,
        description: form.description,
        parentId: form.location.id as string,
        tagIds: form.tags,
        quantity: form.quantity,
        entityTypeId: selectedEntityType.value?.id || "",
      };

      const result = await api.templates.createItem(templateData.value.id, templateRequest);
      error = result.error;
      data = result.data;
      status = result.status;
    } else {
      // Normal item creation without template
      // Only pin a location when it differs from what the item would inherit,
      // so it otherwise still follows the parent (#1688).
      const chosenLocationId = (form.location?.id as string) || null;
      const out: EntityCreate = {
        parentId: form.parentId || (form.location.id as string),
        locationId:
          form.parentId && chosenLocationId && chosenLocationId !== inheritedLocationId.value ? chosenLocationId : null,
        name: form.name,
        quantity: form.quantity,
        description: form.description,
        manufacturer: form.manufacturer,
        modelNumber: form.modelNumber,
        tagIds: form.tags,
        entityTypeId: selectedEntityType.value?.id || "",
      };

      const result = await api.items.create(out);
      error = result.error;
      data = result.data;
      status = result.status;
    }

    if (error) {
      loading.value = false;
      showCommercialError(status, data, "components.entity.create_modal.toast.create_failed", {
        type: selectedTypeName.value,
      });
      return false;
    }

    toast.success(
      t("components.entity.create_modal.toast.create_success", {
        type: selectedTypeName.value,
      })
    );

    if (form.photos.length > 0) {
      const messageKey = await uploadPendingPhotos(data.id);
      if (messageKey) {
        // Keep the dialog and the unsent photos; the next submit retries them.
        loading.value = false;
        return false;
      }
    }

    await finishCreate(data.id, !!selectedEntityType.value?.isLocation, close);
    return true;
  }

  async function create(close = true) {
    // An empty entityTypeId serializes to "" and fails UUID unmarshalling on the
    // backend, so block creation up front rather than firing a doomed request.
    if (!selectedEntityType.value?.id) {
      toast.error(t("components.entity.create_modal.toast.please_select_entity_type"));
      return;
    }

    // Items must live somewhere, but a top-level location has no parent, so the
    // parent location selector is optional when creating a location.
    if (!selectedEntityType.value?.isLocation && !form.location?.id) {
      toast.error(t("components.entity.create_modal.toast.please_select_location"));
      return;
    }

    if (loading.value) {
      toast.error(
        t("components.entity.create_modal.toast.already_creating", {
          type: selectedTypeName.value,
        })
      );
      return;
    }

    if (entityWrite.offline.isReadOnly.value) {
      toast.error(t("offline.read_only_action"));
      return;
    }

    loading.value = true;

    if (shift?.value) close = false;

    // A previous attempt created the item but stopped at the owner's photo
    // limit. Retry only the photos that were not uploaded.
    if (pendingPhotoItemId.value) {
      const createdId = pendingPhotoItemId.value;
      const messageKey = await uploadPendingPhotos(createdId);
      if (messageKey) {
        loading.value = false;
        return;
      }
      await finishCreate(createdId, !!selectedEntityType.value?.isLocation, close);
      return;
    }

    if (pendingLocalEntity.value) {
      const pending = pendingLocalEntity.value;
      const saved = await uploadPendingLocalAttachments(pending);
      loading.value = false;
      if (!saved) {
        return;
      }
      pendingLocalEntity.value = null;
      await finishCreate(pending.entityId, pending.isLocation, close);
      return;
    }

    const entityId = createUuid();
    const entityTypeId = selectedEntityType.value.id;
    const isLocation = Boolean(selectedEntityType.value.isLocation);
    let draft = null as
      ReturnType<typeof buildCreateDraft> | ReturnType<typeof buildCreateEntityFromTemplateDraft> | null;
    if (localWriteMode.value && templateData.value && !isLocation) {
      const client = entityWrite.offline.getClient();
      const collectionId = entityWrite.collectionId.value;
      const view = client && collectionId ? await client.getLocalView(collectionId).catch(() => null) : null;
      if (!view?.snapshot) {
        loading.value = false;
        toast.error(t("offline.templates.item_create_failed"));
        return;
      }
      const placement = resolveCreatePlacement();
      const built = buildCreateEntityFromTemplateDraft(
        templateData.value.id,
        {
          name: form.name,
          description: form.description,
          quantity: form.quantity,
          parentId: placement.parentId,
          locationId: placement.locationId,
          entityTypeId,
          tagIds: [...form.tags],
        },
        { snapshot: view.snapshot, operations: view.operations },
        { entityId }
      );
      if (!built.ok) {
        loading.value = false;
        toast.error(t(templateWriteErrorTranslationKey({ code: built.code, reason: built.code })));
        return;
      }
      draft = built.draft;
    } else {
      const dependsOn = await createDependencies(entityTypeId);
      draft = buildCreateDraft(entityId, dependsOn);
    }
    let onlineResult: boolean | null = null;

    const result = await entityWrite.saveDraft(draft, {
      collectionId: entityWrite.collectionId.value,
      onlineFallback: async () => {
        onlineResult = await submitOnlineCreate(close);
        return onlineResult;
      },
    });

    if (result.kind === "online") {
      if (onlineResult === null) {
        loading.value = false;
      }
      return;
    }

    if (result.kind === "failed") {
      loading.value = false;
      toast.error(
        t("components.entity.create_modal.toast.create_failed", {
          type: selectedTypeName.value,
        })
      );
      return;
    }

    const pending = {
      entityId,
      commandId: result.operation.commandId,
      isLocation: !!selectedEntityType.value?.isLocation,
    };
    pendingLocalEntity.value = pending;
    const attachmentsSaved = await uploadPendingLocalAttachments(pending);
    loading.value = false;
    if (!attachmentsSaved) {
      return;
    }
    pendingLocalEntity.value = null;
    toast.success(t("offline.entity_form.status_local"));
    await finishCreate(entityId, pending.isLocation, close);
  }

  function reportPreparedAttachmentFailure(saved: EntityWriteSaveResult<unknown>, fallbackKey: string): void {
    const reason = saved.kind === "failed" ? saved.reason : undefined;
    const key = reason ? `offline.entity_form.reason.${reason}` : "";
    toast.error(key && te(key) ? t(key) : t(fallbackKey));
  }

  async function uploadPendingLocalAttachments(pending: {
    entityId: string;
    commandId: string;
    isLocation: boolean;
  }): Promise<boolean> {
    if (form.photos.length === 0 && form.localFiles.length === 0 && form.localLinks.length === 0) {
      return true;
    }
    const client = entityWrite.offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!client || !collectionId) {
      toast.error(t("offline.attachments.upload_failed"));
      return false;
    }

    const loadLocalEntity = async (): Promise<{
      view: NonNullable<Awaited<ReturnType<typeof client.getLocalView>>>;
      entity: { id: string; attachments: Array<Record<string, unknown>> };
    } | null> => {
      const view = await client.getLocalView(collectionId).catch(() => null);
      const entity = (
        view?.snapshot?.entities as Array<{ id: string; attachments: Array<Record<string, unknown>> }> | undefined
      )?.find(entry => entry.id === pending.entityId);
      if (!view || !entity) {
        toast.error(t("offline.attachments.upload_failed"));
        return null;
      }
      return { view, entity };
    };

    for (const photo of [...form.photos]) {
      const context = await loadLocalEntity();
      if (!context) {
        return false;
      }
      const { view, entity } = context;
      const photos = entity.attachments.filter(
        attachment => attachment.kind === "original" && attachment.type === "photo"
      );
      const primary = photos.length === 0 || Boolean(photo.primary);
      const currentPrimary = (photos.find(attachment => attachment.primary)?.id as string | undefined) ?? null;
      const attachmentId = createUuid();
      const title = sanitizeOfflineAttachmentName(photo.photoName) || t("offline.attachments.default_photo_title");
      const mimeType = normalizeOfflineAttachmentMimeType(photo.file.type);
      let sha256: string;
      try {
        sha256 = await sha256Hex(photo.file);
      } catch {
        toast.error(t("offline.attachments.upload_failed"));
        return false;
      }
      try {
        const draft = buildAttachmentCreateFileDraft(
          {
            entityId: pending.entityId,
            attachmentId,
            attachmentType: "photo",
            title,
            primary,
            mimeType,
            sizeBytes: photo.file.size,
            sha256,
            expectedPrimaryPhotoId: primary ? currentPrimary : undefined,
          },
          {
            dependsOn: collectAttachmentDependencyCommandIds(view.operations, {
              entityId: pending.entityId,
              attachmentId,
              primary,
              localEffect: {
                kind: "attachment.createFile",
                attachmentType: "photo",
                attachment: {
                  id: attachmentId,
                  kind: "original",
                  type: "photo",
                  primary,
                  title,
                  mimeType,
                  sizeBytes: photo.file.size,
                  externalLink: false,
                  url: null,
                },
              },
            }),
          }
        );
        const outgoing = attachmentOutgoingFileInput(draft, photo.file, mimeType);
        const saved = await entityWrite.saveDraft(draft, { collectionId, outgoingFiles: [outgoing] });
        if (saved.kind !== "queued") {
          reportPreparedAttachmentFailure(saved, "offline.attachments.upload_failed");
          return false;
        }
      } catch {
        toast.error(t("offline.attachments.upload_failed"));
        return false;
      }
      const index = form.photos.indexOf(photo);
      if (index >= 0) {
        form.photos.splice(index, 1);
      }
    }

    for (const entry of [...form.localFiles]) {
      const context = await loadLocalEntity();
      if (!context) {
        return false;
      }
      const { view } = context;
      const attachmentId = createUuid();
      const attachmentType = normalizeOfflineAttachmentType(entry.attachmentType) ?? "attachment";
      const title = sanitizeOfflineAttachmentName(entry.title) || t("offline.attachments.default_file_title");
      const mimeType = normalizeOfflineAttachmentMimeType(entry.file.type);
      let sha256: string;
      try {
        sha256 = await sha256Hex(entry.file);
      } catch {
        toast.error(t("offline.attachments.upload_failed"));
        return false;
      }
      try {
        const draft = buildAttachmentCreateFileDraft(
          {
            entityId: pending.entityId,
            attachmentId,
            attachmentType,
            title,
            primary: false,
            mimeType,
            sizeBytes: entry.file.size,
            sha256,
          },
          {
            dependsOn: collectAttachmentDependencyCommandIds(view.operations, {
              entityId: pending.entityId,
              attachmentId,
              localEffect: {
                kind: "attachment.createFile",
                attachmentType,
                attachment: {
                  id: attachmentId,
                  kind: "original",
                  type: attachmentType,
                  primary: false,
                  title,
                  mimeType,
                  sizeBytes: entry.file.size,
                  externalLink: false,
                  url: null,
                },
              },
            }),
          }
        );
        const outgoing = attachmentOutgoingFileInput(draft, entry.file, mimeType);
        const saved = await entityWrite.saveDraft(draft, { collectionId, outgoingFiles: [outgoing] });
        if (saved.kind !== "queued") {
          reportPreparedAttachmentFailure(saved, "offline.attachments.upload_failed");
          return false;
        }
      } catch {
        toast.error(t("offline.attachments.upload_failed"));
        return false;
      }
      form.localFiles = form.localFiles.filter(candidate => candidate.id !== entry.id);
    }

    for (const entry of [...form.localLinks]) {
      const context = await loadLocalEntity();
      if (!context) {
        return false;
      }
      const { view } = context;
      try {
        const attachmentId = createUuid();
        const attachmentType = normalizeOfflineAttachmentType(entry.attachmentType) ?? "attachment";
        const draft = buildAttachmentCreateLinkDraft(
          {
            entityId: pending.entityId,
            attachmentId,
            sourceType: "link",
            externalId: entry.url,
            title: entry.title,
            attachmentType,
          },
          {
            dependsOn: collectAttachmentDependencyCommandIds(view.operations, {
              entityId: pending.entityId,
              attachmentId,
              localEffect: { kind: "attachment.createLink" },
            }),
          }
        );
        const saved = await entityWrite.saveDraft(draft, { collectionId });
        if (saved.kind !== "queued") {
          reportPreparedAttachmentFailure(saved, "offline.attachments.upload_failed");
          return false;
        }
      } catch {
        toast.error(t("offline.attachments.upload_failed"));
        return false;
      }
      form.localLinks = form.localLinks.filter(candidate => candidate.id !== entry.id);
    }
    return true;
  }

  // Uploads the photos still in the form to an already created item. Returns
  // the translation key when the owner's commercial limit stopped the uploads,
  // so the caller can keep the form open for a retry.
  async function uploadPendingPhotos(itemId: string): Promise<string | null> {
    const total = form.photos.length;
    if (total === 0) {
      return null;
    }

    toast.info(t("components.entity.create_modal.toast.uploading_photos", { count: total }));

    const { remaining, failures, limitMessageKey } = await uploadPhotosUntilCommercialLimit(
      form.photos,
      async photo => {
        const { error, status, data } = await api.items.attachments.add(
          itemId,
          photo.file,
          photo.photoName,
          AttachmentTypes.Photo,
          photo.primary
        );
        return { error, status, data };
      }
    );

    // Already uploaded photos are gone; a limit keeps the rest for the retry.
    form.photos = remaining;

    for (const failure of failures) {
      toast.error(
        failure.status === 507
          ? t("items.toast.attachment_storage_full")
          : t("components.entity.create_modal.toast.upload_failed", { photoName: failure.photo.photoName })
      );
      console.error(failure.data);
    }

    if (limitMessageKey) {
      pendingPhotoItemId.value = itemId;
      toast.error(t(limitMessageKey));
      return limitMessageKey;
    }

    if (failures.length > 0) {
      toast.warning(t("components.entity.create_modal.toast.some_photos_failed", { count: total }));
    } else {
      toast.success(t("components.entity.create_modal.toast.upload_success", { count: total }));
    }

    return null;
  }

  async function finishCreate(itemId: string, isLocation: boolean, close: boolean) {
    resetForm();
    loading.value = false;

    if (close) {
      closeDialog(DialogID.CreateEntity);
      navigateTo(isLocation ? `/location/${itemId}` : `/item/${itemId}`);
    } else if (!isLocation) {
      // "Create and Add Another" keeps the dialog open, so the open-dialog
      // callback (which normally restores the persisted template) never
      // fires — re-apply it here so the selection isn't cleared (#1489).
      await restoreLastTemplate();
    }
  }

  function resetForm() {
    form.name = "";
    form.quantity = 1;
    form.description = "";
    form.color = "";
    form.manufacturer = "";
    form.modelNumber = "";
    form.photos = [];
    form.localFiles = [];
    form.localLinks = [];
    form.tags = [];
    selectedTemplate.value = null;
    templateData.value = null;
    templateUserSelected.value = false;
    showTemplateDetails.value = false;
    focused.value = false;
    pendingPhotoItemId.value = null;
    pendingLocalEntity.value = null;
  }

  function openQrScannerPage() {
    openDialog(DialogID.Scanner);
  }

  function openBarcodeDialog() {
    openDialog(DialogID.ProductImport);
  }
</script>
