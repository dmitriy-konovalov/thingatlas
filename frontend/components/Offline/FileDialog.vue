<script setup lang="ts">
  import { onMounted, onUnmounted, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import MdiClose from "~icons/mdi/close";
  import MdiDownload from "~icons/mdi/download";
  import { Button, buttonVariants } from "@/components/ui/button";
  import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID, type DialogParamsMap } from "~/components/ui/dialog-provider/utils";
  import { useOfflineMode } from "~/composables/use-offline-mode";

  type PreviewState = "loading" | "image" | "pdf" | "text" | "unsupported" | "missing";
  type PreviewKind = Exclude<PreviewState, "loading" | "missing">;

  const { t } = useI18n();
  const offline = useOfflineMode();
  const { activeDialog, closeDialog, registerOpenDialogCallback } = useDialog();

  const state = ref<PreviewState>("loading");
  const title = ref("");
  const objectUrl = ref<string | null>(null);
  const textContent = ref("");
  let loadToken = 0;

  function previewKind(mimeType: string): PreviewKind {
    const normalized = mimeType.toLowerCase();
    if (normalized.startsWith("image/")) {
      return "image";
    }
    if (normalized === "application/pdf") {
      return "pdf";
    }
    if (
      normalized.startsWith("text/") ||
      normalized === "application/json" ||
      normalized === "application/xml" ||
      normalized.endsWith("+xml")
    ) {
      return "text";
    }
    return "unsupported";
  }

  function revokeObjectUrl(): void {
    if (objectUrl.value) {
      URL.revokeObjectURL(objectUrl.value);
      objectUrl.value = null;
    }
  }

  function resetPreview(): void {
    loadToken += 1;
    revokeObjectUrl();
    title.value = "";
    textContent.value = "";
    state.value = "loading";
  }

  async function load(params: DialogParamsMap[DialogID.OfflineFile]): Promise<void> {
    resetPreview();
    const token = loadToken;
    title.value = params.title ?? "";

    const client = offline.getClient();
    if (!client) {
      state.value = "missing";
      return;
    }

    const stored = await client.getFile(params.collectionId, params.fileId).catch(() => null);
    if (token !== loadToken) {
      return;
    }
    if (!stored) {
      state.value = "missing";
      return;
    }

    const kind = previewKind(stored.mimeType);
    const url = URL.createObjectURL(stored.blob);
    objectUrl.value = url;

    if (kind === "text") {
      const text = await stored.blob.text().catch(() => "");
      if (token !== loadToken) {
        return;
      }
      textContent.value = text;
    }
    state.value = kind;
  }

  function close(): void {
    resetPreview();
    closeDialog(DialogID.OfflineFile);
  }

  watch(activeDialog, next => {
    if (next !== DialogID.OfflineFile) {
      resetPreview();
    }
  });

  onMounted(() => {
    const cleanup = registerOpenDialogCallback(DialogID.OfflineFile, params => {
      void load(params);
    });

    onUnmounted(() => {
      cleanup();
      resetPreview();
    });
  });
</script>

<template>
  <Dialog :dialog-id="DialogID.OfflineFile">
    <DialogContent class="max-h-[90svh] w-[min(calc(100vw_-_1rem),48rem)] max-w-3xl overflow-y-auto" disable-close>
      <div class="grid gap-4" data-testid="offline-file-preview">
        <DialogHeader>
          <DialogTitle class="truncate pr-4">{{ title || t("offline.attachments.preview_title") }}</DialogTitle>
        </DialogHeader>

        <div class="min-h-32">
          <p v-if="state === 'loading'" class="py-8 text-center text-sm text-muted-foreground">
            {{ t("offline.attachments.preview_loading") }}
          </p>
          <p
            v-else-if="state === 'missing'"
            class="py-8 text-center text-sm text-muted-foreground"
            data-testid="offline-file-preview-missing"
          >
            {{ t("offline.attachments.preview_missing") }}
          </p>
          <p
            v-else-if="state === 'unsupported'"
            class="py-8 text-center text-sm text-muted-foreground"
            data-testid="offline-file-preview-unsupported"
          >
            {{ t("offline.attachments.preview_unavailable") }}
          </p>
          <img
            v-else-if="state === 'image' && objectUrl"
            :src="objectUrl"
            :alt="title"
            class="mx-auto max-h-[65svh] max-w-full rounded object-contain"
            data-testid="offline-file-preview-image"
          />
          <iframe
            v-else-if="state === 'pdf' && objectUrl"
            :src="objectUrl"
            :title="title"
            class="h-[65svh] w-full rounded border"
            data-testid="offline-file-preview-pdf"
          />
          <p
            v-if="state === 'pdf'"
            class="mt-2 text-center text-xs text-muted-foreground"
            data-testid="offline-file-preview-pdf-hint"
          >
            {{ t("offline.attachments.preview_pdf_hint") }}
          </p>
          <pre
            v-else-if="state === 'text'"
            class="max-h-[65svh] overflow-auto whitespace-pre-wrap break-words rounded border bg-muted p-3 text-sm"
            data-testid="offline-file-preview-text"
            >{{ textContent }}</pre>
        </div>

        <div class="flex flex-wrap items-center justify-end gap-2">
          <a
            v-if="objectUrl"
            :href="objectUrl"
            :download="title || 'attachment'"
            :class="buttonVariants({ size: 'sm' })"
            data-testid="offline-file-preview-download"
          >
            <MdiDownload class="mr-1 size-4" />
            {{ t("offline.settings.download") }}
          </a>
          <Button size="sm" variant="outline" data-testid="offline-file-preview-close" @click="close">
            <MdiClose class="mr-1 size-4" />
            {{ t("offline.attachments.close") }}
          </Button>
        </div>
      </div>
    </DialogContent>
  </Dialog>
</template>
