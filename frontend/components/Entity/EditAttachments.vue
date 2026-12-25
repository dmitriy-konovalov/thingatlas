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

  <Card
    ref="attDropZone"
    class="overflow-visible shadow-xl"
    data-testid="entity-edit-attachments-slot"
    @dragover.prevent
    @drop.prevent="handleAttachmentCardDrop"
  >
    <div class="flex flex-wrap items-start justify-between gap-2 px-4 py-5 sm:px-6">
      <div>
        <h3 class="text-lg font-medium leading-6">{{ $t("items.attachments") }}</h3>
        <p class="text-xs">
          {{ prepared ? $t("offline.attachments.managed_locally") : $t("items.changes_persisted_immediately") }}
        </p>
      </div>
      <Button
        v-if="prepared"
        type="button"
        variant="outline"
        size="sm"
        data-testid="entity-add-external-link"
        @click="linkState.open = !linkState.open"
      >
        {{ $t("offline.attachments.add_link") }}
      </Button>
    </div>
    <div class="border-t p-4">
      <form
        v-if="prepared && linkState.open"
        class="mb-4 grid gap-2 rounded-lg border p-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]"
        data-testid="entity-external-link-form"
        @submit.prevent="submitExternalLink"
      >
        <Input
          v-model="linkState.url"
          type="url"
          required
          :placeholder="$t('offline.attachments.link_url')"
          :aria-label="$t('offline.attachments.link_url')"
          data-testid="entity-external-link-url"
        />
        <Input
          v-model="linkState.title"
          type="text"
          :placeholder="$t('offline.attachments.link_title')"
          :aria-label="$t('offline.attachments.link_title')"
          data-testid="entity-external-link-title"
        />
        <div class="flex gap-2">
          <Button type="submit" size="sm" data-testid="entity-external-link-submit">
            {{ $t("offline.attachments.link_save") }}
          </Button>
          <Button type="button" size="sm" variant="outline" @click="closeLinkForm">
            {{ $t("offline.attachments.link_cancel") }}
          </Button>
        </div>
      </form>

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
        type="button"
        data-link-type="attachment"
        class="grid h-24 w-full place-content-center border-2 border-dashed border-primary"
        data-testid="entity-attachment-upload"
        @click="clickUpload"
      >
        <input ref="refAttachmentInput" hidden type="file" @change="uploadImage" />
        <p>{{ $t("items.drag_and_drop") }}</p>
      </button>
    </div>

    <div v-if="prepared" class="border-t px-4 py-3">
      <EntityWriteStatus :status="attachmentStatus" test-id="entity-attachments-write-status" />
    </div>

    <div class="border-t p-4">
      <ul role="list" class="divide-y rounded-md border">
        <li
          v-for="attachment in attachments"
          :key="attachment.id"
          class="flex flex-col gap-3 p-3 text-sm sm:flex-row sm:items-center sm:gap-4 sm:py-3 sm:pl-3 sm:pr-4"
          :data-testid="`attachment-row-${attachment.id}`"
        >
          <div class="flex min-w-0 flex-1 flex-col gap-1 sm:flex-row sm:items-center sm:gap-4">
            <div class="min-w-0 flex-1">
              <p class="break-words font-medium leading-snug sm:font-normal">
                {{ attachment.title }}
              </p>
              <div
                v-if="prepared && attachmentRowStatus(attachment.id)"
                class="mt-1 flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
                :data-testid="`attachment-write-status-${attachment.id}`"
                :data-phase="attachmentRowStatus(attachment.id)?.phase"
              >
                <span class="font-medium">{{ statusLabel(attachmentRowStatus(attachment.id)) }}</span>
                <span v-if="statusReason(attachmentRowStatus(attachment.id))">
                  {{ statusReason(attachmentRowStatus(attachment.id)) }}
                </span>
                <Button
                  v-if="canRetryAttachment(attachment.id)"
                  type="button"
                  size="sm"
                  variant="outline"
                  class="h-7 px-2 text-xs"
                  :data-testid="`attachment-retry-${attachment.id}`"
                  @click="retryAttachment(attachment.id)"
                >
                  {{ $t("offline.attachments.retry") }}
                </Button>
              </div>
            </div>
            <p class="shrink-0 whitespace-nowrap text-xs text-muted-foreground sm:w-28 sm:text-sm sm:text-foreground">
              {{ $t(`items.${attachment.type}`) }}
            </p>
          </div>
          <div class="flex shrink-0 justify-end gap-2">
            <template v-if="prepared">
              <Tooltip v-if="!isExternalLink(attachment) && !(attachment.type === 'photo')">
                <TooltipTrigger as-child>
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    :disabled="!canPreviewPrepared(attachment)"
                    :data-testid="`attachment-preview-${attachment.id}`"
                    @click="openPreparedPreview(attachment)"
                  >
                    <MdiEyeOutline />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("offline.attachments.preview_file") }}</TooltipContent>
              </Tooltip>
              <Tooltip v-if="attachment.type === 'photo'">
                <TooltipTrigger as-child>
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    :disabled="!canPreviewPrepared(attachment)"
                    :data-testid="`attachment-preview-${attachment.id}`"
                    @click="openPreparedPreview(attachment)"
                  >
                    <MdiImageOutline />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("items.edit.view_image") }}</TooltipContent>
              </Tooltip>
              <Tooltip v-if="isExternalLink(attachment) && attachment.path">
                <TooltipTrigger as-child>
                  <a :href="attachment.path" target="_blank" rel="noopener noreferrer">
                    <Button type="button" variant="outline" size="icon">
                      <MdiOpenInNew />
                    </Button>
                  </a>
                </TooltipTrigger>
                <TooltipContent>
                  {{ $t("components.item.attachments_list.open_new_tab") }}
                </TooltipContent>
              </Tooltip>
              <Tooltip v-if="attachment.type === 'photo' && !attachment.primary && !isExternalLink(attachment)">
                <TooltipTrigger as-child>
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    :data-testid="`attachment-set-primary-${attachment.id}`"
                    @click="setPrimaryPrepared(attachment)"
                  >
                    <MdiStarOutline />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("items.edit.edit_attachment_dialog.primary_photo") }}</TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger as-child>
                  <Button
                    type="button"
                    variant="destructive"
                    size="icon"
                    :data-testid="`attachment-delete-${attachment.id}`"
                    @click="deleteAttachment(attachment.id)"
                  >
                    <MdiDelete />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("global.delete") }}</TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger as-child>
                  <Button
                    type="button"
                    size="icon"
                    :data-testid="`attachment-edit-${attachment.id}`"
                    @click="openAttachmentEditDialog(attachment)"
                  >
                    <MdiPencil />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{{ $t("global.edit") }}</TooltipContent>
              </Tooltip>
            </template>
            <template v-else>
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
            </template>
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
  import MdiEyeOutline from "~icons/mdi/eye-outline";
  import MdiStarOutline from "~icons/mdi/star-outline";
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import MdiLoading from "~icons/mdi/loading";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { Button } from "@/components/ui/button";
  import { Input } from "@/components/ui/input";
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
  import EntityWriteStatus from "~/components/Entity/WriteStatus.vue";
  import { useEntityWrite, useEntityWriteStatus, resolveEntityWriteStatus } from "~/composables/use-entity-write";
  import type { EntityWriteStatus as EntityWriteStatusState } from "~/composables/use-entity-write";
  import { useOfflineCollectionFiles } from "~/composables/use-offline-collection-files";
  import {
    attachmentOutgoingFileInput,
    attachmentOperationTargetId,
    buildAttachmentCreateFileDraft,
    buildAttachmentCreateLinkDraft,
    buildAttachmentDeleteDraft,
    buildAttachmentUpdateDraft,
    canDiscardUnsentAttachmentOperation,
    collectAttachmentDependencyCommandIds,
    createUuid,
    inferOfflineAttachmentTypeFromName,
    normalizeOfflineAttachmentMimeType,
    normalizeOfflineAttachmentType,
    sanitizeOfflineAttachmentName,
    sha256Hex,
    type OfflineAttachmentType,
    type OfflineOperationDraft,
    type OfflineWriteEntity,
    type OfflineWriteSnapshot,
    type StoredOfflineOperation,
  } from "~~/lib/offline";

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

  const { t, te } = useI18n();
  const showCommercialError = useCommercialErrorToast();
  const api = useUserApi();
  const { openDialog, closeDialog } = useDialog();
  const confirm = useConfirm();
  const offline = useOfflineMode();
  const entityWrite = useEntityWrite();
  const { operations } = useEntityWriteStatus(props.entityId, entityWrite.collectionId);
  const offlineFiles = useOfflineCollectionFiles(() => (props.prepared ? entityWrite.collectionId.value : null));

  const attDropZone = ref<HTMLDivElement>();
  const { isOverDropZone: attDropZoneActive } = useDropZone(attDropZone);
  const refAttachmentInput = ref<HTMLInputElement>();

  const linkState = reactive({
    open: false,
    url: "",
    title: "",
  });

  function setAttachments(attachments: ItemAttachment[]) {
    emit("update:attachments", attachments);
  }

  function isExternalLink(attachment: ItemAttachment): boolean {
    return (
      attachment.mimeType === "link/url" ||
      (attachment.path ?? "").startsWith("http://") ||
      (attachment.path ?? "").startsWith("https://")
    );
  }

  const attachmentOperations = computed(() =>
    operations.value.filter(operation => operation.type.startsWith("attachment."))
  );

  function rowOperations(attachmentId: string): StoredOfflineOperation[] {
    return attachmentOperations.value.filter(operation => attachmentOperationTargetId(operation) === attachmentId);
  }

  function attachmentRowStatus(attachmentId: string): EntityWriteStatusState | null {
    return resolveEntityWriteStatus(rowOperations(attachmentId));
  }

  function statusLabel(status: EntityWriteStatusState | null): string {
    if (!status) return "";
    return te(status.labelKey) ? t(status.labelKey) : status.labelKey;
  }

  function statusReason(status: EntityWriteStatusState | null): string {
    const reason = status?.reason;
    if (!reason) return "";
    const key = `offline.entity_form.reason.${reason}`;
    return te(key) ? t(key) : reason;
  }

  const attachmentStatus = computed<EntityWriteStatusState | null>(() => {
    if (entityWrite.status.value?.phase === "error") {
      return entityWrite.status.value;
    }
    return resolveEntityWriteStatus(attachmentOperations.value) ?? entityWrite.status.value;
  });

  function rowRetryOperation(attachmentId: string): StoredOfflineOperation | null {
    return (
      rowOperations(attachmentId)
        .filter(operation => operation.status === "paused")
        .sort((left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId))[0] ??
      null
    );
  }

  function canRetryAttachment(attachmentId: string): boolean {
    return rowRetryOperation(attachmentId) !== null;
  }

  async function retryAttachment(attachmentId: string): Promise<void> {
    const operation = rowRetryOperation(attachmentId);
    const client = offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!operation || !client || !collectionId) return;
    await client.retryOperation(collectionId, operation.commandId);
  }

  function canPreviewPrepared(attachment: ItemAttachment): boolean {
    return !isExternalLink(attachment) && offlineFiles.availableFileIds.value.includes(attachment.id);
  }

  function openPreparedPreview(attachment: ItemAttachment): void {
    const collectionId = entityWrite.collectionId.value;
    if (!collectionId || !canPreviewPrepared(attachment)) return;
    if (attachment.type === "photo") {
      openDialog(DialogID.ItemImage, {
        params: {
          type: "preloaded",
          originalSrc: "",
          originalType: attachment.mimeType,
          thumbnailSrc: "",
          attachmentId: attachment.id,
          itemId: props.entityId,
          collectionId,
          thumbnailId: attachment.thumbnail?.id,
          title: attachment.title,
        },
      });
      return;
    }
    offlineFiles.openFile(attachment.id, attachment.title);
  }

  function reportPreparedFailure(reason: string | undefined, fallbackKey: string): void {
    const key = reason ? `offline.entity_form.reason.${reason}` : "";
    toast.error(key && te(key) ? t(key) : t(fallbackKey));
  }

  async function loadPreparedEntity(): Promise<{
    client: NonNullable<ReturnType<typeof offline.getClient>>;
    collectionId: string;
    view: NonNullable<Awaited<ReturnType<NonNullable<ReturnType<typeof offline.getClient>>["getLocalView"]>>>;
    entity: OfflineWriteEntity;
  } | null> {
    const client = offline.getClient();
    const collectionId = entityWrite.collectionId.value;
    if (!client || !collectionId) return null;
    const view = await client.getLocalView(collectionId);
    if (!view?.snapshot) return null;
    const entity = (view.snapshot as unknown as OfflineWriteSnapshot).entities.find(
      entry => entry.id === props.entityId
    );
    if (!entity) return null;
    return { client, collectionId, view, entity };
  }

  async function discardLocalAttachmentOperations(
    client: NonNullable<ReturnType<typeof offline.getClient>>,
    collectionId: string,
    attachmentId: string
  ): Promise<"discarded" | "busy" | "failed"> {
    const context = await loadPreparedEntity();
    if (!context) return "failed";
    const targetOps = context.view.operations.filter(
      operation => operation.status !== "accepted" && attachmentOperationTargetId(operation) === attachmentId
    );
    const createOps = targetOps.filter(
      operation => operation.type === "attachment.createFile" || operation.type === "attachment.createLink"
    );
    if (createOps.length === 0) {
      return "busy";
    }
    if (!targetOps.every(operation => canDiscardUnsentAttachmentOperation(operation))) {
      return "busy";
    }
    const ordered = [...targetOps].sort(
      (left, right) => right.sequence - left.sequence || right.commandId.localeCompare(left.commandId)
    );
    for (const operation of ordered) {
      const discarded = await client.discardOperation(collectionId, operation.commandId).catch(() => null);
      if (!discarded?.discarded) {
        return "failed";
      }
    }
    return "discarded";
  }

  async function discardUnsentUpdates(
    client: NonNullable<ReturnType<typeof offline.getClient>>,
    collectionId: string,
    attachmentId: string
  ): Promise<void> {
    const context = await loadPreparedEntity();
    if (!context) return;
    const targetOps = context.view.operations.filter(
      operation =>
        operation.status !== "accepted" &&
        attachmentOperationTargetId(operation) === attachmentId &&
        canDiscardUnsentAttachmentOperation(operation)
    );
    for (const operation of targetOps) {
      await client.discardOperation(collectionId, operation.commandId).catch(() => null);
    }
  }

  function clickUpload() {
    if (!refAttachmentInput.value) {
      return;
    }
    refAttachmentInput.value.click();
  }

  function uploadImage(e: Event) {
    const files = (e.target as HTMLInputElement).files;
    if (!files || !files.item(0)) {
      return;
    }
    const first = files.item(0);
    if (!first) {
      return;
    }
    (e.target as HTMLInputElement).value = "";
    void uploadAttachment([first], null);
  }

  const dropPhoto = (files: File[] | null) => void uploadAttachment(files, AttachmentTypes.Photo);
  const dropAttachment = (files: File[] | null) => void uploadAttachment(files, AttachmentTypes.Attachment);
  const dropWarranty = (files: File[] | null) => void uploadAttachment(files, AttachmentTypes.Warranty);
  const dropManual = (files: File[] | null) => void uploadAttachment(files, AttachmentTypes.Manual);
  const dropReceipt = (files: File[] | null) => void uploadAttachment(files, AttachmentTypes.Receipt);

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
      return (parsed.protocol === "http:" || parsed.protocol === "https:") && !parsed.username && !parsed.password;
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
    if (!props.prepared && !props.allowExtendedTypes) return;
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
    if (props.prepared) {
      await addPreparedLink(droppedURL, title, attachmentType);
      return;
    }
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

  function closeLinkForm() {
    linkState.open = false;
    linkState.url = "";
    linkState.title = "";
  }

  async function submitExternalLink() {
    const url = linkState.url.trim();
    if (!isValidHttpURL(url)) {
      toast.error(t("offline.attachments.link_invalid"));
      return;
    }
    const ok = await addPreparedLink(url, linkState.title.trim(), "attachment");
    if (ok) {
      closeLinkForm();
    }
  }

  async function addPreparedLink(url: string, title: string, attachmentType: string): Promise<boolean> {
    const context = await loadPreparedEntity();
    if (!context) return false;
    try {
      const normalizedType = normalizeOfflineAttachmentType(attachmentType) ?? "attachment";
      const attachmentId = createUuid();
      let draft = buildAttachmentCreateLinkDraft(
        {
          entityId: props.entityId,
          attachmentId,
          sourceType: "link",
          externalId: url,
          title,
          attachmentType: normalizedType,
        },
        {
          dependsOn: collectAttachmentDependencyCommandIds(context.view.operations, {
            entityId: props.entityId,
            attachmentId,
            localEffect: { kind: "attachment.createLink" },
          }),
        }
      );
      draft = withPreparedDependencies(draft, context.view, attachmentId);
      const saved = await entityWrite.saveDraft(draft, { collectionId: context.collectionId });
      if (saved.kind !== "queued") {
        reportPreparedFailure(
          saved.kind === "failed" ? saved.reason : undefined,
          "items.toast.failed_upload_attachment"
        );
        return false;
      }
      toast.success(t("offline.attachments.link_added"));
      return true;
    } catch {
      toast.error(t("offline.attachments.link_invalid"));
      return false;
    }
  }

  function withPreparedDependencies(
    draft: OfflineOperationDraft,
    view: { operations: StoredOfflineOperation[] },
    attachmentId: string | null
  ): OfflineOperationDraft {
    if (draft.dependsOn && draft.dependsOn.length > 0) {
      return draft;
    }
    const set = draft.localEffect.set ?? {};
    const dependsOn = collectAttachmentDependencyCommandIds(view.operations, {
      entityId: props.entityId,
      attachmentId,
      primary: set.primary === true,
      affectsPrimary: Object.hasOwn(set, "type"),
      localEffect: {
        kind: draft.localEffect.kind,
        set,
        attachmentType: draft.localEffect.attachmentType,
        attachment: draft.localEffect.attachment,
      },
    });
    return { ...draft, dependsOn };
  }

  async function uploadPreparedFiles(files: File[], type: AttachmentTypes | null): Promise<void> {
    let savedAny = false;
    for (const file of files) {
      if (!file) continue;
      const context = await loadPreparedEntity();
      if (!context) {
        reportPreparedFailure("not_saved", "items.toast.failed_upload_attachment");
        return;
      }
      const attachmentId = createUuid();
      const title = sanitizeOfflineAttachmentName(file.name) || "file";
      const normalizedType =
        type !== null
          ? (normalizeOfflineAttachmentType(String(type)) ?? "attachment")
          : inferOfflineAttachmentTypeFromName(title) === "photo" || file.type.startsWith("image/")
            ? "photo"
            : "attachment";
      const mimeType = normalizeOfflineAttachmentMimeType(file.type);
      let sha256: string;
      try {
        sha256 = await sha256Hex(file);
      } catch {
        reportPreparedFailure("transaction_failed", "offline.attachments.upload_failed");
        return;
      }
      const photos = context.entity.attachments.filter(
        attachment => attachment.kind === "original" && attachment.type === "photo"
      );
      const primary = normalizedType === "photo" && photos.length === 0;
      const currentPrimary = photos.find(attachment => attachment.primary)?.id ?? null;
      try {
        const draft = buildAttachmentCreateFileDraft(
          {
            entityId: props.entityId,
            attachmentId,
            attachmentType: normalizedType as OfflineAttachmentType,
            title,
            primary,
            mimeType,
            sizeBytes: file.size,
            sha256,
            expectedPrimaryPhotoId: primary ? currentPrimary : undefined,
          },
          {
            dependsOn: collectAttachmentDependencyCommandIds(context.view.operations, {
              entityId: props.entityId,
              attachmentId,
              primary,
              localEffect: {
                kind: "attachment.createFile",
                attachmentType: normalizedType,
                attachment: {
                  id: attachmentId,
                  kind: "original",
                  type: normalizedType,
                  primary,
                  title,
                  mimeType,
                  sizeBytes: file.size,
                  externalLink: false,
                  url: null,
                },
              },
            }),
          }
        );
        const outgoing = attachmentOutgoingFileInput(draft, file, mimeType);
        const saved = await entityWrite.saveDraft(draft, {
          collectionId: context.collectionId,
          outgoingFiles: [outgoing],
        });
        if (saved.kind !== "queued") {
          reportPreparedFailure(
            saved.kind === "failed" ? saved.reason : undefined,
            "offline.attachments.upload_failed"
          );
          return;
        }
        savedAny = true;
      } catch {
        reportPreparedFailure("invalid_request", "offline.attachments.upload_failed");
        return;
      }
    }
    if (savedAny) {
      toast.success(t("offline.entity_form.status_local"));
    }
  }

  async function uploadAttachment(files: File[] | null, type: AttachmentTypes | null) {
    if (!files || files.length === 0 || !files[0]) {
      return;
    }
    if (props.prepared) {
      await uploadPreparedFiles(files, type);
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
    const confirmed = await confirm.open(t("items.delete_attachment_confirm"));
    if (confirmed.isCanceled) {
      return;
    }
    if (props.prepared) {
      await deletePreparedAttachment(attachmentId);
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

  async function deletePreparedAttachment(attachmentId: string): Promise<void> {
    const context = await loadPreparedEntity();
    if (!context) {
      reportPreparedFailure("target_missing", "items.toast.failed_delete_attachment");
      return;
    }
    const base = context.entity.attachments.find(
      attachment => attachment.id === attachmentId && attachment.kind === "original"
    );
    if (!base) {
      reportPreparedFailure("target_missing", "items.toast.failed_delete_attachment");
      return;
    }
    if (!base.version) {
      const canceled = await discardLocalAttachmentOperations(context.client, context.collectionId, attachmentId);
      if (canceled === "discarded") {
        toast.success(t("items.toast.attachment_deleted"));
        return;
      }
      if (canceled === "busy") {
        toast.error(t("offline.attachments.delete_waiting"));
        return;
      }
      reportPreparedFailure("transaction_failed", "items.toast.failed_delete_attachment");
      return;
    }
    await discardUnsentUpdates(context.client, context.collectionId, attachmentId);
    try {
      const draft = buildAttachmentDeleteDraft(props.entityId, { id: base.id, version: base.version }, base.version, {
        dependsOn: [],
      });
      const saved = await entityWrite.saveDraft(draft, { collectionId: context.collectionId });
      if (saved.kind !== "queued") {
        reportPreparedFailure(
          saved.kind === "failed" ? saved.reason : undefined,
          "items.toast.failed_delete_attachment"
        );
        return;
      }
      toast.success(t("items.toast.attachment_deleted"));
    } catch {
      reportPreparedFailure("invalid_request", "items.toast.failed_delete_attachment");
    }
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

  function resetEditState() {
    editState.loading = false;
    editState.id = "";
    editState.title = "";
    editState.type = "";
    editState.primary = false;
  }

  function openAttachmentEditDialog(attachment: ItemAttachment) {
    editState.id = attachment.id;
    editState.title = attachment.title;
    editState.type = attachment.type;
    editState.primary = attachment.primary;
    openDialog(DialogID.AttachmentEdit);
  }

  async function updatePreparedAttachment(): Promise<void> {
    const context = await loadPreparedEntity();
    if (!context) {
      reportPreparedFailure("target_missing", "items.toast.failed_update_attachment");
      return;
    }
    const base = context.entity.attachments.find(
      attachment => attachment.id === editState.id && attachment.kind === "original"
    );
    if (!base) {
      reportPreparedFailure("target_missing", "items.toast.failed_update_attachment");
      return;
    }
    const currentPrimaryPhotoId =
      context.entity.attachments.find(
        attachment => attachment.kind === "original" && attachment.type === "photo" && attachment.primary
      )?.id ?? null;
    try {
      let draft = buildAttachmentUpdateDraft(
        props.entityId,
        base,
        { title: editState.title, type: editState.type, primary: editState.primary },
        { currentPrimaryPhotoId }
      );
      if (!draft) {
        closeDialog(DialogID.AttachmentEdit);
        resetEditState();
        entityWrite.markNoChanges();
        return;
      }
      draft = withPreparedDependencies(draft, context.view, base.id);
      const saved = await entityWrite.saveDraft(draft, { collectionId: context.collectionId });
      if (saved.kind !== "queued") {
        reportPreparedFailure(
          saved.kind === "failed" ? saved.reason : undefined,
          "items.toast.failed_update_attachment"
        );
        return;
      }
      closeDialog(DialogID.AttachmentEdit);
      resetEditState();
      toast.success(t("offline.entity_form.status_local"));
    } catch {
      reportPreparedFailure("invalid_request", "items.toast.failed_update_attachment");
    }
  }

  async function setPrimaryPrepared(attachment: ItemAttachment): Promise<void> {
    const context = await loadPreparedEntity();
    if (!context) return;
    const base = context.entity.attachments.find(entry => entry.id === attachment.id && entry.kind === "original");
    if (!base) return;
    const currentPrimaryPhotoId =
      context.entity.attachments.find(entry => entry.kind === "original" && entry.type === "photo" && entry.primary)
        ?.id ?? null;
    try {
      let draft = buildAttachmentUpdateDraft(props.entityId, base, { primary: true }, { currentPrimaryPhotoId });
      if (!draft) return;
      draft = withPreparedDependencies(draft, context.view, base.id);
      const saved = await entityWrite.saveDraft(draft, { collectionId: context.collectionId });
      if (saved.kind !== "queued") {
        reportPreparedFailure(
          saved.kind === "failed" ? saved.reason : undefined,
          "items.toast.failed_update_attachment"
        );
        return;
      }
      toast.success(t("offline.entity_form.status_local"));
    } catch {
      reportPreparedFailure("invalid_request", "items.toast.failed_update_attachment");
    }
  }

  async function updateAttachment() {
    if (props.prepared) {
      editState.loading = true;
      try {
        await updatePreparedAttachment();
      } finally {
        editState.loading = false;
      }
      return;
    }
    editState.loading = true;
    const { error, data } = await api.items.attachments.update(props.entityId, editState.id, {
      title: editState.title,
      type: editState.type,
      primary: editState.primary,
    });
    if (error) {
      toast.error(t("items.toast.failed_update_attachment"));
      editState.loading = false;
      return;
    }
    setAttachments(data.attachments);
    editState.loading = false;
    closeDialog(DialogID.AttachmentEdit);
    resetEditState();
    toast.success(t("items.toast.attachment_updated"));
  }
</script>
