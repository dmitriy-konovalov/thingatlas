<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import type { AnyDetail, Detail, Details } from "~~/components/global/DetailsSection/types";
  import { filterZeroValues } from "~~/components/global/DetailsSection/types";
  import type { ItemAttachment } from "~~/lib/api/types/data-contracts";
  import { newTemplateField } from "~/lib/template-fields";
  import MdiPackageVariant from "~icons/mdi/package-variant";
  import MdiPlus from "~icons/mdi/plus";
  import MdiMinus from "~icons/mdi/minus";
  import MdiDelete from "~icons/mdi/delete";
  import MdiPlusBoxMultipleOutline from "~icons/mdi/plus-box-multiple-outline";
  import MdiContentSaveEdit from "~icons/mdi/content-save-edit";
  import MdiDotsVertical from "~icons/mdi/dots-vertical";
  import { Separator } from "@/components/ui/separator";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
  } from "@/components/ui/dropdown-menu";
  import {
    Breadcrumb,
    BreadcrumbItem,
    BreadcrumbLink,
    BreadcrumbList,
    BreadcrumbSeparator,
  } from "@/components/ui/breadcrumb";
  import { Button, ButtonGroup } from "@/components/ui/button";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { Label } from "@/components/ui/label";
  import { Switch } from "@/components/ui/switch";
  import { Card } from "@/components/ui/card";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import BaseContainer from "@/components/Base/Container.vue";
  import ItemImageDialog from "~/components/Item/ImageDialog.vue";
  import ItemDuplicateSettings from "~/components/Item/DuplicateSettings.vue";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import TagChip from "~/components/Tag/Chip.vue";
  import DateTime from "~/components/global/DateTime.vue";
  import LabelMaker from "~/components/global/LabelMaker.vue";
  import Markdown from "~/components/global/Markdown.vue";
  import BaseCard from "@/components/Base/Card.vue";
  import OfflineNotice from "~/components/App/OfflineNotice.vue";
  import CopyText from "@/components/global/CopyText.vue";
  import DetailsSection from "~/components/global/DetailsSection/DetailsSection.vue";
  import ItemAttachmentsList from "~/components/Item/AttachmentsList.vue";
  import ItemAttachmentThumbnail from "~/components/Item/AttachmentThumbnail.vue";
  import ItemViewSelectable from "~/components/Item/View/Selectable.vue";
  import EntityWriteStatus from "~/components/Entity/WriteStatus.vue";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineRefresh } from "~/composables/use-offline-view-version";
  import { isUnconfirmedEntityWritePhase, useEntityWriteStatus } from "~/composables/use-entity-write";
  import { useEntityActions } from "~/composables/use-entity-actions";
  import { useTemplateWrites } from "~/composables/use-template-writes";

  const { t } = useI18n();
  const showCommercialError = useCommercialErrorToast();

  const { openDialog, closeDialog } = useDialog();

  definePageMeta({
    middleware: ["auth"],
  });

  const route = useRoute();
  const api = useUserApi();
  const reader = useCollectionReader();
  const offline = useOfflineMode();
  const isReadOnly = computed(() => offline.isReadOnly.value);

  const itemId = computed<string>(() => route.params.id as string);
  const preferences = useViewPreferences();
  const offlineCollectionId = computed(() => offline.activeCollectionId.value ?? undefined);
  const { status: writeStatus } = useEntityWriteStatus(itemId, offlineCollectionId);
  const entityActions = useEntityActions();
  const templateWrites = useTemplateWrites();
  const offlineLocalRead = computed(() => {
    const state = offline.state.value;
    return Boolean(
      state &&
      state.principalActive &&
      state.saved &&
      state.readAvailable &&
      state.collectionId === offlineCollectionId.value &&
      offline.status.value !== "online"
    );
  });

  // Attachment previews for a write-prepared copy also read local files while
  // online, because queued local attachments are not on the server yet.
  const offlineLocalAttachments = computed(() => {
    const state = offline.state.value;
    return Boolean(
      offlineLocalRead.value ||
      (state &&
        state.principalActive &&
        state.saved &&
        state.readAvailable &&
        state.writePrepared &&
        state.collectionId === offlineCollectionId.value)
    );
  });

  const temporaryDuplicateSettings = ref<DuplicateSettings>({
    copyMaintenance: preferences.value.duplicateSettings.copyMaintenance,
    copyAttachments: preferences.value.duplicateSettings.copyAttachments,
    copyCustomFields: preferences.value.duplicateSettings.copyCustomFields,
    copyPrefixOverride: preferences.value.duplicateSettings.copyPrefixOverride,
  });

  const hasNested = computed<boolean>(() => {
    return route.fullPath.split("/").at(-1) !== itemId.value;
  });

  const notFoundInCopy = ref(false);
  const { data: item, refresh } = useAsyncData(itemId.value, async () => {
    notFoundInCopy.value = false;
    const { data, error } = await reader.items.get(itemId.value);
    if (error) {
      if (reader.getMode() === "local") {
        notFoundInCopy.value = true;
        return;
      }
      toast.error(t("items.toast.failed_load_item"));
      navigateTo("/home");
      return;
    }
    return data;
  });
  onMounted(() => {
    refresh();
  });

  watch(
    () => [offlineLocalAttachments.value, offlineCollectionId.value],
    () => {
      void refresh();
    }
  );

  useOfflineRefresh(
    () => refresh(),
    () => reader.getMode() !== "online"
  );

  const lastRoute = ref(route.fullPath);
  watchEffect(() => {
    if (lastRoute.value.endsWith("edit")) {
      refresh();
    }

    lastRoute.value = route.fullPath;
  });

  async function adjustQuantity(amount: number) {
    if (!item.value || isReadOnly.value) {
      return;
    }

    const newQuantity = item.value.quantity + amount;
    if (newQuantity < 0) {
      toast.error(t("items.toast.quantity_cannot_negative"));
      return;
    }

    const current = item.value;
    const outcome = await entityActions.updateEntity(
      current.id,
      { scalars: { quantity: newQuantity } },
      {
        onlineFallback: () =>
          api.items.patch(current.id, {
            id: current.id,
            quantity: newQuantity,
          }),
      }
    );

    if (outcome.kind === "queued") {
      item.value = { ...current, quantity: newQuantity };
      toast.success(t("offline.entity_form.status_local"));
      return;
    }
    if (outcome.kind === "no_changes") {
      return;
    }
    if (outcome.kind === "failed") {
      toast.error(t("items.toast.failed_adjust_quantity"));
      return;
    }
    const resp = outcome.result as Awaited<ReturnType<typeof api.items.patch>>;
    if (resp.error) {
      toast.error(t("items.toast.failed_adjust_quantity"));
      return;
    }
    if (resp.data) {
      item.value = resp.data;
    }
  }

  type FilteredAttachments = {
    attachments: ItemAttachment[];
    warranty: ItemAttachment[];
    manuals: ItemAttachment[];
    receipts: ItemAttachment[];
  };

  type Photo = {
    thumbnailSrc?: string;
    originalSrc: string;
    attachmentId: string;
    originalType?: string;
    thumbnailId?: string;
    title?: string;
  };

  const itemTags = computed(() => {
    return useTagStore().withAncestors(item.value?.tags || []);
  });

  const photos = computed<Photo[]>(() => {
    if (!item.value) {
      return [];
    }
    return (
      item.value.attachments.reduce((acc, cur) => {
        if (cur.type === "photo") {
          if (offlineLocalAttachments.value) {
            acc.push({
              originalSrc: "",
              originalType: cur.mimeType,
              attachmentId: cur.id,
              thumbnailId: cur.thumbnail?.id,
              title: cur.title,
            });
            return acc;
          }
          const photo: Photo = {
            originalSrc: api.authURL(`/entities/${item.value!.id}/attachments/${cur.id}`),
            originalType: cur.mimeType,
            attachmentId: cur.id,
            thumbnailId: cur.thumbnail?.id,
            title: cur.title,
          };
          if (cur.thumbnail) {
            photo.thumbnailSrc = api.authURL(`/entities/${item.value!.id}/attachments/${cur.thumbnail.id}`);
          } else {
            photo.thumbnailSrc = photo.originalSrc; // fallback to itself if no thumbnail
          }
          acc.push(photo);
        }
        return acc;
      }, [] as Photo[]) || []
    );
  });

  const attachments = computed<FilteredAttachments>(() => {
    if (!item.value) {
      return {
        attachments: [],
        manuals: [],
        warranty: [],
        receipts: [],
      };
    }

    return item.value.attachments.reduce(
      (acc, attachment) => {
        if (attachment.type === "photo") {
          return acc;
        }
        if (attachment.type === "warranty") {
          acc.warranty.push(attachment);
        } else if (attachment.type === "manual") {
          acc.manuals.push(attachment);
        } else if (attachment.type === "receipt") {
          acc.receipts.push(attachment);
        } else {
          acc.attachments.push(attachment);
        }
        return acc;
      },
      {
        attachments: [] as ItemAttachment[],
        warranty: [] as ItemAttachment[],
        manuals: [] as ItemAttachment[],
        receipts: [] as ItemAttachment[],
      }
    );
  });

  const assetID = computed<Details>(() => {
    if (!item.value) {
      return [];
    }

    if (item.value?.assetId === "000-000") {
      return [];
    }

    if (!item.value.assetId) {
      if (isUnconfirmedEntityWritePhase(writeStatus.value?.phase)) {
        return [
          {
            name: "items.asset_id",
            text: t("offline.entity_form.asset_pending"),
          },
        ];
      }
      return [];
    }

    return [
      {
        name: "items.asset_id",
        text: item.value?.assetId,
      },
    ];
  });

  const itemDetails = computed<Details>(() => {
    if (!item.value) {
      return [];
    }

    const ret: Details = [
      {
        name: "items.quantity",
        text: item.value?.quantity,
        slot: "quantity",
      },
      {
        name: "items.serial_number",
        text: item.value?.serialNumber,
        copyable: true,
      },
      {
        name: "items.model_number",
        text: item.value?.modelNumber,
        copyable: true,
      },
      {
        name: "items.manufacturer",
        text: item.value?.manufacturer,
        copyable: true,
      },
      {
        name: "items.insured",
        text: item.value?.insured ? t("global.yes") : t("global.no"),
      },
      {
        name: "items.archived",
        text: item.value?.archived ? t("global.yes") : t("global.no"),
      },
      {
        name: "items.notes",
        type: "markdown",
        text: item.value?.notes,
      },
      ...assetID.value,
      ...item.value.fields.map(field => {
        /**
         * Support Special URL Syntax
         */
        const url = maybeUrl(field.textValue);
        if (url.isUrl) {
          return {
            type: "link",
            name: field.name,
            text: url.text,
            href: url.url,
          } as AnyDetail;
        }

        return {
          name: field.name,
          text: field.textValue,
        };
      }),
    ];

    if (!preferences.value.showEmpty) {
      return filterZeroValues(ret);
    }

    return ret;
  });

  const showAttachments = computed(() => {
    if (preferences.value?.showEmpty) {
      return true;
    }

    return (
      attachments.value.attachments.length > 0 ||
      attachments.value.warranty.length > 0 ||
      attachments.value.manuals.length > 0 ||
      attachments.value.receipts.length > 0
    );
  });

  const attachmentDetails = computed(() => {
    const details: Detail[] = [];

    const push = (name: string, slot: string) => {
      details.push({
        name,
        text: "",
        slot,
      });
    };

    if (attachments.value.attachments.length > 0) {
      push("items.attachments", "attachments");
    }

    if (attachments.value.warranty.length > 0) {
      push("items.warranty", "warranty");
    }

    if (attachments.value.manuals.length > 0) {
      push("items.manuals", "manuals");
    }

    if (attachments.value.receipts.length > 0) {
      push("items.receipts", "receipts");
    }

    return details;
  });

  const showWarranty = computed(() => {
    if (preferences.value.showEmpty) {
      return true;
    }
    return item.value?.lifetimeWarranty || validDate(item.value?.warrantyExpires);
  });

  const warrantyDetails = computed(() => {
    const details: Details = [
      {
        name: "items.lifetime_warranty",
        text: item.value?.lifetimeWarranty ? t("global.yes") : t("global.no"),
      },
    ];

    if (item.value?.lifetimeWarranty) {
      details.push({
        name: "items.warranty_expires",
        text: "N/A",
      });
    } else {
      details.push({
        name: "items.warranty_expires",
        text: item.value?.warrantyExpires || "",
        type: "date",
        date: true,
      });
    }

    details.push({
      name: "items.warranty_details",
      type: "markdown",
      text: item.value?.warrantyDetails || "",
    });

    if (!preferences.value.showEmpty) {
      return filterZeroValues(details);
    }

    return details;
  });

  const showPurchase = computed(() => {
    if (preferences.value.showEmpty) {
      return true;
    }
    return item.value?.purchaseFrom || item.value?.purchasePrice !== 0 || validDate(item.value?.purchaseDate);
  });

  const purchaseDetails = computed<Details>(() => {
    const v: Details = [
      {
        name: "items.purchased_from",
        text: item.value?.purchaseFrom || "",
      },
      {
        name: "items.purchase_price",
        text: String(item.value?.purchasePrice) || "",
        type: "currency",
      },
      {
        name: "items.purchase_date",
        text: item.value?.purchaseDate || "",
        type: "date",
        date: true,
      },
    ];

    if (!preferences.value.showEmpty) {
      return filterZeroValues(v);
    }

    return v;
  });

  const showSold = computed(() => {
    if (preferences.value.showEmpty) {
      return true;
    }
    return item.value?.soldTo || item.value?.soldPrice !== 0 || validDate(item.value?.soldDate);
  });

  const soldDetails = computed<Details>(() => {
    const v: Details = [
      {
        name: "items.sold_to",
        text: item.value?.soldTo || "",
      },
      {
        name: "items.sold_price",
        text: String(item.value?.soldPrice) || "",
        type: "currency",
      },
      {
        name: "items.sold_at",
        text: item.value?.soldDate || "",
        type: "date",
        date: true,
      },
    ];

    if (!preferences.value.showEmpty) {
      return filterZeroValues(v);
    }

    return v;
  });

  function openImageDialog(img: Photo, itemId: string) {
    openDialog(DialogID.ItemImage, {
      params: {
        type: "preloaded",
        originalSrc: img.originalSrc,
        originalType: img.originalType,
        thumbnailSrc: img.thumbnailSrc,
        attachmentId: img.attachmentId,
        itemId,
        ...(offlineLocalAttachments.value && offlineCollectionId.value
          ? {
              collectionId: offlineCollectionId.value,
              thumbnailId: img.thumbnailId,
              title: img.title,
            }
          : {}),
      },
      onClose: result => {
        if (result?.action === "delete") {
          item.value!.attachments = item.value!.attachments.filter(a => a.id !== result.id);
        }
      },
    });
  }

  const currentUrl = computed(() => {
    return window.location.href;
  });

  const currentPath = computed(() => {
    return route.path;
  });

  const tabs = computed(() => {
    return [
      {
        id: "details",
        name: "items.details",
        to: `/item/${itemId.value}`,
      },
      {
        id: "log",
        name: "global.maintenance",
        to: `/item/${itemId.value}/maintenance`,
      },
      {
        id: "history",
        name: "history.tab",
        to: `/item/${itemId.value}/history`,
      },
      {
        id: "edit",
        name: "global.edit",
        to: `/item/${itemId.value}/edit`,
      },
    ].filter(tab => !isReadOnly.value || tab.id !== "edit");
  });

  const fullpath = computedAsync(async () => {
    if (!item.value) {
      return [];
    }

    const resp = await reader.items.fullpath(item.value.id);
    if (resp.error) {
      toast.error(t("items.toast.failed_load_item"));
      return [];
    }

    return resp.data;
  });

  // The full path ends with the open item, which the title already shows.
  const breadcrumbPath = computed(() => (fullpath.value ?? []).filter(part => part.id !== itemId.value));

  const { data: items, refresh: refreshItemList } = useAsyncData(
    () => itemId.value + "_item_list",
    async () => {
      if (!itemId.value) {
        return [];
      }

      const resp = await reader.items.getAll({
        parentIds: [itemId.value],
      });

      if (resp.error) {
        toast.error(t("items.toast.failed_load_items"));
        return [];
      }

      return resp.data.items;
    },
    {
      watch: [itemId],
    }
  );

  async function duplicateItem(settings?: DuplicateSettings) {
    if (!item.value) {
      return;
    }

    const duplicateSettings = settings
      ? {
          copyMaintenance: settings.copyMaintenance,
          copyAttachments: settings.copyAttachments,
          copyCustomFields: settings.copyCustomFields,
          copyPrefix: settings.copyPrefixOverride ?? t("items.duplicate.prefix"),
        }
      : {
          copyMaintenance: preferences.value.duplicateSettings.copyMaintenance,
          copyAttachments: preferences.value.duplicateSettings.copyAttachments,
          copyCustomFields: preferences.value.duplicateSettings.copyCustomFields,
          copyPrefix: preferences.value.duplicateSettings.copyPrefixOverride ?? t("items.duplicate.prefix"),
        };

    const outcome = await entityActions.duplicateEntity(itemId.value, duplicateSettings, {
      onlineFallback: () => api.items.duplicate(itemId.value, duplicateSettings),
    });

    if (outcome.kind === "queued") {
      toast.success(t("offline.entity_form.status_local"));
      if (outcome.newEntityId) {
        await navigateTo(`/item/${outcome.newEntityId}`);
      }
      return;
    }
    if (outcome.kind === "no_changes") {
      return;
    }
    if (outcome.kind === "failed") {
      toast.error(t("items.toast.failed_duplicate_item"));
      return;
    }
    const resp = outcome.result as Awaited<ReturnType<typeof api.items.duplicate>>;
    if (resp.error) {
      showCommercialError(resp.status, resp.data, "items.toast.failed_duplicate_item");
      return;
    }

    navigateTo(`/item/${resp.data.id}`);
  }

  function handleDuplicateClick(event: MouseEvent) {
    if (event.shiftKey) {
      openDialog(DialogID.DuplicateTemporarySettings);
    } else {
      duplicateItem();
    }
  }

  const confirm = useConfirm();

  async function deleteItem() {
    const confirmed = await confirm.open(t("items.delete_item_confirm"));

    if (!confirmed.data) {
      return;
    }

    const outcome = await entityActions.deleteEntity(itemId.value, {
      onlineFallback: () => api.items.delete(itemId.value),
    });
    if (outcome.kind === "failed") {
      toast.error(t("items.toast.failed_delete_item"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.entity_form.status_local"));
      navigateTo("/home");
      return;
    }
    if (outcome.kind === "online") {
      const resp = outcome.result as Awaited<ReturnType<typeof api.items.delete>>;
      if (resp.error) {
        toast.error(t("items.toast.failed_delete_item"));
        return;
      }
      toast.success(t("items.toast.item_deleted"));
      navigateTo("/home");
    }
  }

  async function saveAsTemplate() {
    if (!item.value) {
      return;
    }

    const NIL_UUID = "00000000-0000-0000-0000-000000000000";

    // Create template from item data
    const templateData = {
      name: `Template: ${item.value.name}`,
      description: "",
      notes: "",
      defaultName: item.value.name,
      defaultDescription: item.value.description || "",
      defaultQuantity: item.value.quantity,
      defaultInsured: item.value.insured,
      defaultManufacturer: item.value.manufacturer || "",
      defaultModelNumber: item.value.modelNumber || "",
      defaultLifetimeWarranty: item.value.lifetimeWarranty,
      defaultWarrantyDetails: item.value.warrantyDetails || "",
      defaultLocationId: item.value.location?.id || item.value.parent?.id || "",
      defaultTagIds: item.value.tags?.map(l => l.id) || [],
      includeWarrantyFields: !!(
        item.value.warrantyDetails ||
        item.value.lifetimeWarranty ||
        item.value.warrantyExpires
      ),
      includePurchaseFields: !!(item.value.purchaseFrom || item.value.purchasePrice || item.value.purchaseDate),
      includeSoldFields: !!(item.value.soldTo || item.value.soldPrice || item.value.soldDate),
      fields: item.value.fields.map(field =>
        newTemplateField({
          id: NIL_UUID,
          name: field.name,
          type: field.type,
          textValue: field.textValue || "",
          numberValue: field.numberValue,
          booleanValue: field.booleanValue,
        })
      ),
    };

    const outcome = await templateWrites.createTemplate({
      name: templateData.name,
      description: templateData.description,
      notes: templateData.notes,
      defaultName: templateData.defaultName,
      defaultDescription: templateData.defaultDescription,
      defaultQuantity: templateData.defaultQuantity,
      defaultInsured: templateData.defaultInsured,
      defaultManufacturer: templateData.defaultManufacturer,
      defaultModelNumber: templateData.defaultModelNumber,
      defaultLifetimeWarranty: templateData.defaultLifetimeWarranty,
      defaultWarrantyDetails: templateData.defaultWarrantyDetails,
      defaultLocationId: templateData.defaultLocationId || null,
      defaultTagIds: templateData.defaultTagIds,
      includeWarrantyFields: templateData.includeWarrantyFields,
      includePurchaseFields: templateData.includePurchaseFields,
      includeSoldFields: templateData.includeSoldFields,
      fields: templateData.fields.map(field => ({
        id: field.id,
        type: field.type,
        name: field.name,
        textValue: field.textValue,
        numberValue: field.numberValue,
        booleanValue: field.booleanValue,
        timeValue: field.timeValue,
      })),
    });
    if (outcome.kind === "failed") {
      toast.error(t("components.template.toast.create_failed"));
      return;
    }
    if (outcome.kind === "queued") {
      toast.success(t("offline.templates.saved_locally"));
      navigateTo(`/template/${outcome.recordId}`);
      return;
    }
    if (outcome.result.error) {
      toast.error(t("components.template.toast.create_failed"));
      return;
    }

    toast.success(t("components.template.toast.saved_as_template", { name: templateData.name }));
    navigateTo(`/template/${outcome.result.data!.id}`);
  }

  async function createSubitem() {
    openDialog(DialogID.CreateEntity, {
      params: {
        baseType: "item",
        subItem: true,
      },
    });
  }
</script>

<template>
  <BaseContainer v-if="item">
    <!-- set page title -->
    <Title>{{ item.name }}</Title>
    <EntityWriteStatus :status="writeStatus" test-id="item-write-status" class="mb-3" />

    <ItemImageDialog />
    <Dialog :dialog-id="DialogID.DuplicateTemporarySettings">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ $t("items.duplicate.temporary_title") }}</DialogTitle>
        </DialogHeader>
        <ItemDuplicateSettings v-model="temporaryDuplicateSettings" />
        <DialogFooter>
          <Button
            @click="
              closeDialog(DialogID.DuplicateTemporarySettings);
              duplicateItem(temporaryDuplicateSettings);
            "
          >
            {{ $t("global.duplicate") }}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <section>
      <Card class="p-3">
        <header :class="{ 'mb-2': item.description }" data-testid="entity-header">
          <div class="flex flex-wrap items-start gap-2 sm:items-end">
            <!-- Keep the icon and the text column in one row so the text never wraps below the icon. -->
            <div class="flex min-w-0 basis-full items-start gap-2 sm:basis-auto">
              <div
                data-testid="entity-header-icon"
                class="flex size-12 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground"
              >
                <MdiPackageVariant class="size-7" />
              </div>
              <div class="min-w-0 flex-1">
                <Breadcrumb v-if="breadcrumbPath.length > 0">
                  <BreadcrumbList>
                    <BreadcrumbItem v-for="(part, idx) in breadcrumbPath" :key="part.id">
                      <BreadcrumbLink as-child class="text-foreground/70 hover:underline">
                        <NuxtLink :to="`/${part.type}/${part.id}`">
                          {{ part.name }}
                        </NuxtLink>
                      </BreadcrumbLink>
                      <BreadcrumbSeparator v-if="idx < breadcrumbPath.length - 1" />
                    </BreadcrumbItem>
                  </BreadcrumbList>
                </Breadcrumb>
                <h1 class="text-wrap pb-1 text-2xl">
                  {{ item ? item.name : "" }}
                </h1>
                <div class="flex flex-wrap gap-2 pb-1">
                  <TagChip v-for="tag in itemTags" :key="tag.id" :tag="tag" size="sm" :ancestors="tag.ancestors" />
                </div>
                <div class="flex flex-wrap gap-1 text-wrap text-xs">
                  <div>
                    {{ $t("items.created_at") }}
                    <DateTime :date="item?.createdAt" />
                  </div>
                  -
                  <div>
                    {{ $t("items.updated_at") }}
                    <DateTime :date="item?.updatedAt" />
                  </div>
                </div>
              </div>
            </div>
            <div
              class="ml-auto mt-2 flex flex-wrap items-center justify-between gap-2"
              data-testid="entity-header-actions"
            >
              <LabelMaker
                v-if="typeof item.assetId === 'string' && item.assetId != ''"
                :id="item.assetId"
                :entity-id="item.id"
                type="asset"
              />
              <LabelMaker v-else :id="item.id" :entity-id="item.id" type="item" />
              <Button
                class="w-9 md:w-auto"
                :aria-label="$t('global.create_subitem')"
                :disabled="isReadOnly"
                @click="createSubitem"
              >
                <MdiPlus />
                <span class="hidden md:inline">{{ $t("global.create_subitem") }}</span>
              </Button>

              <!-- More actions dropdown -->
              <DropdownMenu>
                <DropdownMenuTrigger as-child>
                  <Button
                    variant="outline"
                    size="icon"
                    data-testid="item-actions-menu"
                    :aria-label="$t('global.more_actions')"
                    :disabled="isReadOnly"
                  >
                    <MdiDotsVertical class="size-5" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" class="w-48">
                  <DropdownMenuItem :disabled="isReadOnly" @click="handleDuplicateClick">
                    <MdiPlusBoxMultipleOutline class="mr-2 size-4" />
                    {{ $t("global.duplicate") }}
                  </DropdownMenuItem>
                  <DropdownMenuItem :disabled="isReadOnly" @click="saveAsTemplate">
                    <MdiContentSaveEdit class="mr-2 size-4" />
                    {{ $t("components.template.save_as_template") }}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    class="text-destructive focus:text-destructive"
                    :disabled="isReadOnly"
                    @click="deleteItem"
                  >
                    <MdiDelete class="mr-2 size-4" />
                    {{ $t("global.delete") }}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          </div>
        </header>
        <Separator v-if="item.description" />
        <div v-if="item.description" class="prose max-w-full p-1">
          <Markdown class="text-base" :source="item.description" />
        </div>
      </Card>

      <div class="mb-6 mt-3 flex min-w-0 max-w-full items-center overflow-x-auto pb-0.5">
        <ButtonGroup class="whitespace-nowrap">
          <Button
            v-for="tab in tabs"
            :key="tab.id"
            as-child
            :variant="tab.to === currentPath ? 'default' : 'outline'"
            size="sm"
          >
            <NuxtLink :to="tab.to">
              {{ $t(tab.name) }}
            </NuxtLink>
          </Button>
        </ButtonGroup>
      </div>
    </section>

    <section>
      <div class="space-y-6">
        <!-- this renders the other pages content -->
        <NuxtPage :item="item" :page-key="itemId" />

        <!-- anything in this is not rendered if on another page -->
        <BaseCard v-if="!hasNested" collapsable>
          <template #title> {{ $t("items.details") }} </template>
          <template #title-actions>
            <div class="flex items-center gap-1.5 sm:gap-2" data-testid="details-controls">
              <Label
                class="flex cursor-pointer items-center gap-1.5 whitespace-nowrap text-xs font-medium text-foreground/80"
                :title="$t('items.show_empty')"
              >
                <Switch
                  v-model="preferences.showEmpty"
                  class="h-5 w-9 [&>span]:size-4 [&>span]:data-[state=checked]:translate-x-4"
                  :aria-label="$t('items.show_empty')"
                />
                <span class="min-[380px]:hidden">{{ $t("items.show_empty_compact") }}</span>
                <span class="hidden min-[380px]:inline">{{ $t("items.show_empty_short") }}</span>
              </Label>
              <CopyText
                :text="currentUrl"
                :icon-size="16"
                :tooltip="$t('items.copy_link')"
                button-class="size-8 shrink-0"
              />
            </div>
          </template>
          <DetailsSection :details="itemDetails" compact>
            <template #quantity="{ detail }">
              <div class="flex items-center">
                {{ detail.text }}
                <span
                  class="my-0 ml-4 inline-flex gap-2 opacity-10 transition-opacity duration-75 group-hover:opacity-100"
                >
                  <Button
                    size="icon"
                    variant="outline"
                    class="size-8 rounded-full"
                    data-testid="item-quantity-decrease"
                    :disabled="isReadOnly"
                    @click="adjustQuantity(-1)"
                  >
                    <MdiMinus class="size-3" />
                  </Button>
                  <Button
                    size="icon"
                    variant="outline"
                    class="size-8 rounded-full"
                    data-testid="item-quantity-increase"
                    :disabled="isReadOnly"
                    @click="adjustQuantity(1)"
                  >
                    <MdiPlus class="size-3" />
                  </Button>
                </span>
              </div>
            </template>
          </DetailsSection>
        </BaseCard>

        <!-- anything in this is not rendered if on another page -->
        <template v-if="!hasNested">
          <BaseCard v-if="photos && photos.length > 0">
            <template #title> {{ $t("items.photos") }} </template>
            <div class="scroll-bg container mx-auto flex max-h-[500px] flex-wrap gap-2 overflow-y-scroll border-t p-4">
              <button v-for="(img, i) in photos" :key="i" @click="openImageDialog(img, item.id)">
                <ItemAttachmentThumbnail
                  :offline-local="offlineLocalAttachments"
                  :collection-id="offlineCollectionId"
                  :thumbnail-id="img.thumbnailId"
                  :original-id="img.attachmentId"
                  :fallback-src="img.thumbnailSrc"
                  :alt="$t('items.photo')"
                />
              </button>
            </div>
          </BaseCard>

          <BaseCard v-if="showAttachments" collapsable>
            <template #title> {{ $t("items.attachments") }} </template>
            <DetailsSection v-if="attachmentDetails.length > 0" :details="attachmentDetails">
              <template #manuals>
                <ItemAttachmentsList
                  v-if="attachments.manuals.length > 0"
                  :attachments="attachments.manuals"
                  :item-id="item.id"
                  :offline-local="offlineLocalAttachments"
                  :collection-id="offlineCollectionId"
                />
              </template>
              <template #attachments>
                <ItemAttachmentsList
                  v-if="attachments.attachments.length > 0"
                  :attachments="attachments.attachments"
                  :item-id="item.id"
                  :offline-local="offlineLocalAttachments"
                  :collection-id="offlineCollectionId"
                />
              </template>
              <template #warranty>
                <ItemAttachmentsList
                  v-if="attachments.warranty.length > 0"
                  :attachments="attachments.warranty"
                  :item-id="item.id"
                  :offline-local="offlineLocalAttachments"
                  :collection-id="offlineCollectionId"
                />
              </template>
              <template #receipts>
                <ItemAttachmentsList
                  v-if="attachments.receipts.length > 0"
                  :attachments="attachments.receipts"
                  :item-id="item.id"
                  :offline-local="offlineLocalAttachments"
                  :collection-id="offlineCollectionId"
                />
              </template>
            </DetailsSection>
            <div v-else>
              <p class="px-6 pb-4 text-foreground/70">{{ $t("items.no_attachments") }}</p>
            </div>
          </BaseCard>

          <BaseCard v-if="showPurchase" collapsable>
            <template #title> {{ $t("items.purchase_details") }} </template>
            <DetailsSection :details="purchaseDetails" compact />
          </BaseCard>

          <BaseCard v-if="showWarranty" collapsable>
            <template #title> {{ $t("items.warranty_details") }} </template>
            <DetailsSection :details="warrantyDetails" compact />
          </BaseCard>

          <BaseCard v-if="showSold" collapsable>
            <template #title> {{ $t("items.sold_details") }} </template>
            <DetailsSection :details="soldDetails" compact />
          </BaseCard>
        </template>
      </div>
    </section>

    <section v-if="items && items.length > 0" class="mt-6">
      <ItemViewSelectable :items="items" @refresh="refreshItemList" />
    </section>
  </BaseContainer>
  <BaseContainer v-else-if="notFoundInCopy">
    <OfflineNotice message-key="offline.label_not_found_in_copy" />
  </BaseContainer>
</template>

<style lang="css" scoped>
  /* Style dialog background */
  dialog::backdrop {
    background: rgba(0, 0, 0, 0.5);
  }
</style>
