<template>
  <Dialog :dialog-id="DialogID.AttachmentEdit">
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{{ $t("items.edit.edit_attachment_dialog.title") }}</DialogTitle>
      </DialogHeader>

      <FormTextField v-model="editState.title" :label="$t('items.edit.edit_attachment_dialog.attachment_title')" />
      <div>
        <Label for="attachment-type"> {{ $t("items.edit.edit_attachment_dialog.attachment_type") }} </Label>
        <Select id="attachment-type" v-model:model-value="editState.type">
          <SelectTrigger>
            <SelectValue :placeholder="$t('items.edit.edit_attachment_dialog.select_type')">
              {{ selectedAttachmentType }}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="opt in attachmentOpts" :key="opt.value" :value="opt.value">
              {{ opt.text }}
            </SelectItem>
          </SelectContent>
        </Select>
      </div>
      <div v-if="editState.type == 'photo'" class="mt-3 flex items-center gap-2">
        <Checkbox
          id="primary"
          v-model="editState.primary"
          :label="$t('items.edit.edit_attachment_dialog.primary_photo')"
        />
        <label class="cursor-pointer text-sm" for="primary">
          <span class="font-semibold">{{ $t("items.edit.edit_attachment_dialog.primary_photo") }}</span>
          {{ $t("items.edit.edit_attachment_dialog.primary_photo_sub") }}
        </label>
      </div>

      <DialogFooter>
        <Button :disabled="editState.loading" @click="updateAttachment">
          <MdiLoading v-if="editState.loading" class="animate-spin" />
          {{ $t("global.update") }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>

  <!-- #254 attachment hook: prepared copies show read-only metadata until local attachments are connected. -->
  <Card
    ref="attDropZone"
    class="overflow-visible shadow-xl"
    data-testid="entity-edit-attachments-slot"
    @dragover.prevent
    @drop.prevent="handleAttachmentCardDrop"
  >
    <div class="px-4 py-5 sm:px-6">
      <h3 class="text-lg font-medium leading-6">{{ $t("items.attachments") }}</h3>
      <p class="text-xs">
        {{ prepared ? $t("offline.entity_form.attachments_later") : $t("items.changes_persisted_immediately") }}
      </p>
    </div>
    <div v-if="!prepared" class="border-t p-4">
      <div v-if="attDropZoneActive" class="grid gap-4" :class="allowExtendedTypes ? 'grid-cols-4' : 'grid-cols-2'">
        <DropZone data-link-type="photo" @drop="dropPhoto"> {{ $t("items.photos") }} </DropZone>
        <template v-if="allowExtendedTypes">
          <DropZone data-link-type="warranty" @drop="dropWarranty"> {{ $t("items.warranty") }} </DropZone>
          <DropZone data-link-type="manual" @drop="dropManual"> {{ $t("items.manuals") }} </DropZone>
          <DropZone data-link-type="attachment" @drop="dropAttachment"> {{ $t("items.attachments") }} </DropZone>
          <DropZone data-link-type="receipt" @drop="dropReceipt"> {{ $t("items.receipts") }} </DropZone>
        </template>
        <DropZone v-else data-link-type="attachment" @drop="dropAttachment"> {{ $t("items.attachments") }} </DropZone>
      </div>
      <button
        v-else
        data-link-type="attachment"
        class="grid h-24 w-full place-content-center border-2 border-dashed border-primary"
        @click="clickUpload"
      >
        <input ref="refAttachmentInput" hidden type="file" @change="uploadImage" />
        <p>{{ $t("items.drag_and_drop") }}</p>
      </button>
    </div>

    <div class="border-t p-4">
      <ul role="list" class="divide-y rounded-md border">
        <li
          v-for="attachment in attachments"
          :key="attachment.id"
          class="flex flex-col gap-3 p-3 text-sm sm:flex-row sm:items-center sm:gap-4 sm:py-3 sm:pl-3 sm:pr-4"
        >
          <div class="flex min-w-0 flex-1 flex-col gap-1 sm:flex-row sm:items-center sm:gap-4">
            <p class="min-w-0 flex-1 break-words font-medium leading-snug sm:font-normal">
              {{ attachment.title }}
            </p>
            <p class="shrink-0 whitespace-nowrap text-xs text-muted-foreground sm:w-28 sm:text-sm sm:text-foreground">
              {{ $t(`items.${attachment.type}`) }}
            </p>
          </div>
          <div v-if="!prepared" class="flex shrink-0 justify-end gap-2">
            <Tooltip v-if="attachment.type === 'photo'">
              <TooltipTrigger as-child>
                <Button
                  variant="outline"
                  size="icon"
                  @click="
                    openDialog(DialogID.ItemImage, {
                      params: {
                        type: 'attachment',
                        itemId: entityId,
                        attachmentId: attachment.id,
                        thumbnailId: attachment.thumbnail?.id,
                        mimeType: attachment.mimeType,
                      },
                      onClose: result => {
                        if (result?.action === 'delete') {
                          setAttachments(attachments.filter(a => a.id !== result.id));
                        }
                      },
                    })
                  "
                >
                  <MdiImageOutline />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ $t("items.edit.view_image") }}</TooltipContent>
            </Tooltip>
            <Tooltip
              v-if="
                allowExtendedTypes &&
                (attachment.mimeType === 'link/url' ||
                  (attachment.path ?? '').startsWith('http://') ||
                  (attachment.path ?? '').startsWith('https://'))
              "
            >
              <TooltipTrigger as-child>
                <a :href="attachment.path" target="_blank" rel="noopener noreferrer">
                  <Button variant="outline" size="icon">
                    <MdiOpenInNew />
                  </Button>
                </a>
              </TooltipTrigger>
              <TooltipContent>
                {{ $t("components.item.attachments_list.open_new_tab") }}
              </TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger as-child>
                <Button variant="destructive" size="icon" @click="deleteAttachment(attachment.id)">
                  <MdiDelete />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ $t("global.delete") }}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger as-child>
                <Button size="icon" @click="openAttachmentEditDialog(attachment)">
                  <MdiPencil />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ $t("global.edit") }}</TooltipContent>
            </Tooltip>
          </div>
        </li>
      </ul>
    </div>
  </Card>
</template>

<script setup lang="ts">
  import { computed, reactive, ref } from "vue";
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import type { ItemAttachment } from "~~/lib/api/types/data-contracts";
  import { AttachmentTypes } from "~~/lib/api/types/non-generated";
  import MdiDelete from "~icons/mdi/delete";
  import MdiPencil from "~icons/mdi/pencil";
  import MdiImageOutline from "~icons/mdi/image-outline";
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import MdiLoading from "~icons/mdi/loading";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { Button } from "@/components/ui/button";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { Checkbox } from "@/components/ui/checkbox";
  import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
  import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
  import { Label } from "@/components/ui/label";
  import { Card } from "@/components/ui/card";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import DropZone from "~/components/global/DropZone.vue";
  import FormTextField from "~/components/Form/TextField.vue";
  import { useCommercialErrorToast } from "~/composables/use-commercial-error";

  const props = withDefaults(
    defineProps<{
      entityId: string;
      attachments: ItemAttachment[];
      prepared?: boolean;
      allowExtendedTypes?: boolean;
    }>(),
    {
      prepared: false,
      allowExtendedTypes: true,
    }
  );

  const emit = defineEmits<{
    "update:attachments": [attachments: ItemAttachment[]];
    uploaded: [];
  }>();

  const { t } = useI18n();
  const showCommercialError = useCommercialErrorToast();
  const api = useUserApi();
  const { openDialog, closeDialog } = useDialog();
  const confirm = useConfirm();

  const attDropZone = ref<HTMLDivElement>();
  const { isOverDropZone: attDropZoneActive } = useDropZone(attDropZone);
  const refAttachmentInput = ref<HTMLInputElement>();

  function setAttachments(attachments: ItemAttachment[]) {
    emit("update:attachments", attachments);
  }

  function clickUpload() {
    if (!refAttachmentInput.value || props.prepared) {
      return;
    }
    refAttachmentInput.value.click();
  }

  function uploadImage(e: Event) {
    if (props.prepared) return;
    const files = (e.target as HTMLInputElement).files;
    if (!files || !files.item(0)) {
      return;
    }
    const first = files.item(0);
    if (!first) {
      return;
    }
    uploadAttachment([first], null);
  }

  const dropPhoto = (files: File[] | null) => uploadAttachment(files, AttachmentTypes.Photo);
  const dropAttachment = (files: File[] | null) => uploadAttachment(files, AttachmentTypes.Attachment);
  const dropWarranty = (files: File[] | null) => uploadAttachment(files, AttachmentTypes.Warranty);
  const dropManual = (files: File[] | null) => uploadAttachment(files, AttachmentTypes.Manual);
  const dropReceipt = (files: File[] | null) => uploadAttachment(files, AttachmentTypes.Receipt);

  function getDroppedURL(event: DragEvent): string {
    const dt = event.dataTransfer;
    if (!dt) return "";
    const mozUrl = dt.getData("text/x-moz-url").split("\n")[0]?.trim() || "";
    const uriList = dt
      .getData("text/uri-list")
      .split("\n")
      .find(u => u.trim() && !u.startsWith("#"))
      ?.trim();
    return (mozUrl || uriList || dt.getData("text/plain").trim()).trim();
  }

  function isValidHttpURL(value: string): boolean {
    try {
      const parsed = new URL(value);
      return parsed.protocol === "http:" || parsed.protocol === "https:";
    } catch {
      return false;
    }
  }

  function fallbackLinkTitle(value: string): string {
    try {
      const parsed = new URL(value);
      return parsed.hostname + parsed.pathname;
    } catch {
      return value;
    }
  }

  async function handleAttachmentCardDrop(event: DragEvent) {
    event.preventDefault();
    if (props.prepared || !props.allowExtendedTypes) return;
    const dt = event.dataTransfer;
    if (!dt) return;
    if (dt.files && dt.files.length > 0) {
      return;
    }
    const droppedURL = getDroppedURL(event);
    if (!droppedURL) return;
    if (!isValidHttpURL(droppedURL)) {
      toast.error(t("items.toast.failed_upload_attachment"));
      return;
    }
    const targetEl = event.target as Element | null;
    const zoneEl = targetEl?.closest("[data-link-type]");
    const attachmentType = zoneEl?.getAttribute("data-link-type") || "attachment";
    const title = fallbackLinkTitle(droppedURL);
    const { data, error } = await api.items.attachments.addExternalLink(
      props.entityId,
      "link",
      droppedURL,
      title,
      attachmentType
    );
    if (error) {
      toast.error(t("items.toast.failed_upload_attachment"));
      return;
    }
    toast.success(t("items.toast.attachment_uploaded"));
    setAttachments(data.attachments);
  }

  async function uploadAttachment(files: File[] | null, type: AttachmentTypes | null) {
    if (props.prepared) return;
    if (!files || files.length === 0 || !files[0]) {
      return;
    }
    const { data, error, status } = await api.items.attachments.add(props.entityId, files[0], files[0].name, type);
    if (error) {
      showCommercialError(
        status,
        data,
        status === 507
          ? "items.toast.attachment_storage_full"
          : status === 413
            ? "items.toast.attachment_too_large"
            : "items.toast.failed_upload_attachment"
      );
      return;
    }
    toast.success(t("items.toast.attachment_uploaded"));
    setAttachments(data.attachments);
    emit("uploaded");
  }

  async function deleteAttachment(attachmentId: string) {
    if (props.prepared) return;
    const confirmed = await confirm.open(t("items.delete_attachment_confirm"));
    if (confirmed.isCanceled) {
      return;
    }
    const { error } = await api.items.attachments.delete(props.entityId, attachmentId);
    if (error) {
      toast.error(t("items.toast.failed_delete_attachment"));
      return;
    }
    toast.success(t("items.toast.attachment_deleted"));
    setAttachments(props.attachments.filter(a => a.id !== attachmentId));
  }

  const editState = reactive({
    loading: false,
    id: "",
    title: "",
    type: "",
    primary: false,
  });

  const attachmentOpts = computed(() =>
    Object.values(AttachmentTypes).map(value => ({
      text: t(`items.${value}`),
      value,
    }))
  );

  // SelectValue snapshots the option text on mount, so feed the closed option
  // the translated label explicitly to follow locale changes.
  const selectedAttachmentType = computed(() =>
    editState.type ? t(`items.${editState.type}`) : t("items.edit.edit_attachment_dialog.select_type")
  );

  function openAttachmentEditDialog(attachment: ItemAttachment) {
    if (props.prepared) return;
    editState.id = attachment.id;
    editState.title = attachment.title;
    editState.type = attachment.type;
    editState.primary = attachment.primary;
    openDialog(DialogID.AttachmentEdit);
  }

  async function updateAttachment() {
    if (props.prepared) return;
    editState.loading = true;
    const { error, data } = await api.items.attachments.update(props.entityId, editState.id, {
      title: editState.title,
      type: editState.type,
      primary: editState.primary,
    });
    if (error) {
      toast.error(t("items.toast.failed_update_attachment"));
      return;
    }
    setAttachments(data.attachments);
    editState.loading = false;
    closeDialog(DialogID.AttachmentEdit);
    editState.id = "";
    editState.title = "";
    editState.type = "";
    toast.success(t("items.toast.attachment_updated"));
  }
</script>
