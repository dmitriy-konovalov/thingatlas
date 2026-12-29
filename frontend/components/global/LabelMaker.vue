<script setup lang="ts">
  import { computed, ref, shallowRef, watch } from "vue";
  import { useI18n } from "vue-i18n";
  import { useMediaQuery } from "@vueuse/core";
  import { type QueryValue, route } from "../../lib/api/base/urls";
  import PageQRCode from "./PageQRCode.vue";
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { toast } from "@/components/ui/sonner";
  import MdiLoading from "~icons/mdi/loading";
  import MdiPrinterPos from "~icons/mdi/printer-pos";
  import MdiFileDownload from "~icons/mdi/file-download";

  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
  } from "@/components/ui/dialog";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { Button, ButtonGroup } from "@/components/ui/button";
  import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
  import { normalizeLabelSettings, type OfflineLocalView } from "~~/lib/offline";
  import {
    renderOfflineLabelPng,
    resolveOfflineLabelFromView,
    type OfflineLabelType,
  } from "~~/lib/offline/offline-labels";
  import { useAppStatus } from "~/composables/use-app-status";
  import { useCollectionReader } from "~/composables/use-collection-reader";
  import { useOfflineMode } from "~/composables/use-offline-mode";
  import { useViewPreferences } from "~/composables/use-preferences";

  const { t } = useI18n();
  const { openDialog, closeDialog } = useDialog();
  const showTitle = useMediaQuery("(min-width: 640px)");

  const props = defineProps<{
    type: string;
    id: string;
    entityId?: string;
  }>();

  const { status } = useAppStatus();
  const reader = useCollectionReader();
  const offline = useOfflineMode();
  const preferences = useViewPreferences();

  const offlineCollectionId = computed<string | null>(
    () => offline.activeCollectionId.value ?? preferences.value.collectionId ?? null
  );
  const localMode = computed(() => {
    if (reader.getMode() !== "online") {
      return true;
    }
    const state = offline.state.value;
    return Boolean(
      state &&
      state.saved &&
      state.writePrepared &&
      state.principalActive &&
      state.readAvailable &&
      state.collectionId === offlineCollectionId.value
    );
  });

  const localView = shallowRef<OfflineLocalView | null>(null);
  let viewToken = 0;

  async function refreshLocalView(): Promise<void> {
    const token = ++viewToken;
    const client = offline.getClient();
    const collectionId = offlineCollectionId.value;
    if (!localMode.value || !client || !collectionId) {
      localView.value = null;
      return;
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (token === viewToken) {
      localView.value = view;
    }
  }

  watch(
    () => [
      localMode.value,
      offlineCollectionId.value,
      offline.ready.value,
      offline.state.value,
      offline.queueSummary.value,
    ],
    () => {
      void refreshLocalView();
    },
    { immediate: true }
  );

  const localResolution = computed(() => {
    if (!localMode.value) {
      return null;
    }
    return resolveOfflineLabelFromView(localView.value, {
      type: props.type as OfflineLabelType,
      id: props.id,
      entityId: props.entityId,
      baseURL: typeof window !== "undefined" ? window.location.origin : "",
    });
  });

  const labelPrintable = computed(() => !localMode.value || localResolution.value?.printable === true);
  const localLabel = computed(() => (localResolution.value?.printable ? localResolution.value.label : null));
  const localLabelSettings = computed(() =>
    normalizeLabelSettings(localView.value?.snapshot?.collection?.labelSettings)
  );
  const labelUrl = computed(() => localLabel.value?.url ?? "");
  const localLabelImage = computed(() =>
    localLabel.value ? renderOfflineLabelPng(localLabel.value, localLabelSettings.value) : ""
  );

  const serverPrinting = ref(false);

  function browserPrint() {
    if (!labelPrintable.value) {
      return;
    }
    const target = localMode.value ? localLabelImage.value : getLabelUrl(false);
    if (!target) {
      return;
    }
    const printWindow = window.open(target, "popup=true");

    if (printWindow !== null) {
      const trigger = () => {
        try {
          printWindow.print();
        } catch {
          // Printing may be unavailable in the current browser context.
        }
      };
      printWindow.onload = trigger;
      if (printWindow.document?.readyState === "complete") {
        trigger();
      }
    }
  }

  async function serverPrint() {
    if (localMode.value) {
      browserPrint();
      return;
    }
    serverPrinting.value = true;
    try {
      await fetch(getLabelUrl(true));
    } catch (err) {
      console.error("Failed to print labels:", err);
      serverPrinting.value = false;
      toast.error(t("components.global.label_maker.toast.print_failed"));
      return;
    }

    toast.success(t("components.global.label_maker.toast.print_success"));
    closeDialog(DialogID.PrintLabel);
    serverPrinting.value = false;
  }

  function downloadLabel() {
    if (!labelPrintable.value) {
      return;
    }
    const link = document.createElement("a");
    link.download = `label-${props.id}.png`;
    link.href = localMode.value ? localLabelImage.value : getLabelUrl(false);
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
  }

  function getLabelUrl(print: boolean): string {
    const { selectedId } = useCollections();
    const params: Record<string, QueryValue> = { print };

    if (selectedId.value) {
      params.tenant = selectedId.value;
    }

    if (props.type === "item" || props.type === "entity") {
      return route(`/labelmaker/entity/${props.id}`, params);
    } else if (props.type === "location") {
      return route(`/labelmaker/location/${props.id}`, params);
    } else if (props.type === "asset") {
      return route(`/labelmaker/asset/${props.id}`, params);
    } else {
      throw new Error(`Unexpected labelmaker type ${props.type}`);
    }
  }
</script>

<template>
  <div>
    <Dialog :dialog-id="DialogID.PrintLabel">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {{ $t("components.global.label_maker.print") }}
          </DialogTitle>
          <DialogDescription>
            {{ $t("components.global.label_maker.confirm_description") }}
          </DialogDescription>
        </DialogHeader>
        <template v-if="localMode">
          <img
            v-if="labelPrintable && localLabelImage"
            :src="localLabelImage"
            :alt="$t('components.global.label_maker.titles')"
            :data-label-url="labelUrl"
            data-testid="label-maker-image"
          />
          <p v-else class="text-sm text-muted-foreground" data-testid="label-maker-unavailable">
            {{ $t("offline.labels.not_confirmed") }}
          </p>
        </template>
        <img v-else :src="getLabelUrl(false)" />
        <DialogFooter>
          <ButtonGroup>
            <Button
              v-if="!localMode && (status?.labelPrinting || false)"
              type="submit"
              :disabled="serverPrinting"
              @click="serverPrint"
            >
              <MdiLoading v-if="serverPrinting" class="animate-spin" />
              {{ $t("components.global.label_maker.server_print") }}
            </Button>
            <Button
              type="submit"
              data-testid="label-browser-print"
              :disabled="localMode && !labelPrintable"
              @click="browserPrint"
            >
              {{ $t("components.global.label_maker.browser_print") }}
            </Button>
          </ButtonGroup>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <TooltipProvider :delay-duration="0">
      <ButtonGroup>
        <Button v-if="showTitle" variant="outline" disabled class="disabled:opacity-100">
          {{ $t("components.global.label_maker.titles") }}
        </Button>

        <Tooltip>
          <TooltipTrigger as-child>
            <Button
              size="icon"
              data-testid="label-maker-download"
              :aria-label="$t('components.global.label_maker.download')"
              :disabled="localMode && !labelPrintable"
              @click="downloadLabel"
            >
              <MdiFileDownload name="mdi-file-download" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            {{ $t("components.global.label_maker.download") }}
          </TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger as-child>
            <Button
              size="icon"
              data-testid="label-maker-open"
              :aria-label="$t('components.global.label_maker.browser_print')"
              @click="openDialog(DialogID.PrintLabel)"
            >
              <MdiPrinterPos name="mdi-printer-pos" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            {{ $t("components.global.label_maker.browser_print") }}
          </TooltipContent>
        </Tooltip>

        <PageQRCode />
      </ButtonGroup>
    </TooltipProvider>
  </div>
</template>
