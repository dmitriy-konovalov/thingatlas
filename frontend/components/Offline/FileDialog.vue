<script setup lang="ts">
  import { onMounted, onUnmounted, ref, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import MdiClose from "~icons/mdi/close";
  import MdiDownload from "~icons/mdi/download";
  import MdiCloudCheckOutline from "~icons/mdi/cloud-check-outline";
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
  const sizeLabel = ref("");
  const mimeLabel = ref("");
  let loadToken = 0;

  function formatBytes(bytes: number): string {
    if (!bytes) return "0 B";
    const units = ["B", "KB", "MB", "GB"];
    let value = bytes;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
      value /= 1024;
      unit += 1;
    }
    return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: unit === 0 ? 0 : 1 }).format(value)} ${units[unit]}`;
  }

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
    sizeLabel.value = "";
    mimeLabel.value = "";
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

    sizeLabel.value = formatBytes(stored.blob.size || stored.sizeBytes);
    mimeLabel.value = stored.mimeType;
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

  function downloadFile(): void {
    if (!objectUrl.value) return;
    const link = document.createElement("a");
    link.href = objectUrl.value;
    link.download = title.value || "attachment";
    link.style.display = "none";
    document.body.appendChild(link);
    link.click();
    link.remove();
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
    <DialogContent
      class="offline-shell max-h-[92svh] w-[min(calc(100vw_-_1rem),48rem)] max-w-3xl gap-0 overflow-hidden rounded-2xl border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] p-0 text-[color:var(--offline-text)]"
      disable-close
    >
      <div class="grid" data-testid="offline-file-preview">
        <DialogHeader
          class="flex flex-row items-center gap-3 space-y-0 border-b border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] px-4 py-3.5 sm:px-5"
        >
          <span
            class="grid size-10 shrink-0 place-items-center rounded-xl border border-[color:var(--offline-line)] bg-[color:var(--offline-surface)] text-[color:var(--offline-muted)]"
          >
            <MdiCloudCheckOutline class="size-5" aria-hidden="true" />
          </span>
          <div class="min-w-0 text-left">
            <DialogTitle class="truncate pr-4 text-base font-semibold">
              {{ title || t("offline.attachments.preview_title") }}
            </DialogTitle>
            <p v-if="sizeLabel || mimeLabel" class="mt-0.5 truncate text-xs text-[color:var(--offline-muted)]">
              {{ [mimeLabel, sizeLabel].filter(Boolean).join(" · ") }}
            </p>
          </div>
        </DialogHeader>

        <div class="min-h-32 p-4 sm:p-5">
          <div
            v-if="state === 'loading'"
            class="grid min-h-40 place-items-center rounded-2xl border border-dashed border-[color:var(--offline-line)] text-sm text-[color:var(--offline-muted)]"
          >
            {{ t("offline.attachments.preview_loading") }}
          </div>
          <div
            v-else-if="state === 'missing'"
            class="grid min-h-40 place-items-center rounded-2xl border border-dashed border-[color:var(--offline-line)] px-4 text-center text-sm text-[color:var(--offline-muted)]"
            data-testid="offline-file-preview-missing"
          >
            {{ t("offline.attachments.preview_missing") }}
          </div>
          <div
            v-else-if="state === 'unsupported'"
            class="grid min-h-40 place-items-center rounded-2xl border border-dashed border-[color:var(--offline-line)] px-4 text-center text-sm text-[color:var(--offline-muted)]"
            data-testid="offline-file-preview-unsupported"
          >
            {{ t("offline.attachments.preview_unavailable") }}
          </div>
          <img
            v-else-if="state === 'image' && objectUrl"
            :src="objectUrl"
            :alt="title"
            class="mx-auto max-h-[65svh] max-w-full rounded-2xl object-contain shadow-sm"
            data-testid="offline-file-preview-image"
          />
          <object
            v-else-if="state === 'pdf' && objectUrl"
            :data="objectUrl"
            type="application/pdf"
            :title="title"
            class="h-[65svh] w-full rounded-2xl border border-[color:var(--offline-line)]"
            data-testid="offline-file-preview-pdf"
          >
            <p class="grid h-full place-items-center p-4 text-center text-sm text-[color:var(--offline-muted)]">
              {{ t("offline.attachments.preview_pdf_hint") }}
            </p>
          </object>
          <p
            v-if="state === 'pdf'"
            class="mt-2 text-center text-xs text-[color:var(--offline-muted)]"
            data-testid="offline-file-preview-pdf-hint"
          >
            {{ t("offline.attachments.preview_pdf_hint") }}
          </p>
          <pre
            v-else-if="state === 'text'"
            class="max-h-[65svh] overflow-auto whitespace-pre-wrap break-words rounded-2xl border border-[color:var(--offline-line)] bg-[color:var(--offline-canvas)] p-4 text-sm leading-relaxed"
            data-testid="offline-file-preview-text"
            >{{ textContent }}</pre>
        </div>

        <div
          class="flex flex-wrap items-center justify-end gap-2 border-t border-[color:var(--offline-line)] px-4 pb-[max(1rem,env(safe-area-inset-bottom))] pt-3.5 sm:px-5"
        >
          <Button
            v-if="objectUrl"
            type="button"
            size="sm"
            :class="buttonVariants({ size: 'sm' })"
            class="h-10 px-4"
            data-testid="offline-file-preview-download"
            @click="downloadFile"
          >
            <MdiDownload class="mr-1 size-4" />
            {{ t("offline.settings.download") }}
          </Button>
          <Button
            size="sm"
            variant="outline"
            class="h-10 border-[color:var(--offline-line)] px-4"
            data-testid="offline-file-preview-close"
            @click="close"
          >
            <MdiClose class="mr-1 size-4" />
            {{ t("offline.attachments.close") }}
          </Button>
        </div>
      </div>
    </DialogContent>
  </Dialog>
</template>
