<script setup lang="ts">
  import { DialogID } from "@/components/ui/dialog-provider/utils";
  import { route } from "~/lib/api/base";
  import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import MdiQrcode from "~icons/mdi/qrcode";
  import { renderQrSvgDataUrl } from "~~/lib/offline/offline-labels";
  import { isBrowserOffline } from "~~/lib/offline/guard";
  import { Button } from "@/components/ui/button";
  import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
  import { useDialog } from "@/components/ui/dialog-provider";

  const { openDialog } = useDialog();

  const offline = useOfflineMode();

  function getQRCodeUrl(): string {
    const currentURL = window.location.href;
    const localOnly =
      isBrowserOffline() || (offline.saved.value && (offline.isReadOnly.value || offline.status.value !== "online"));
    if (localOnly) {
      return renderQrSvgDataUrl(currentURL, { pixelSize: 6, border: 2 });
    }
    return route(`/qrcode`, { data: encodeURIComponent(currentURL) });
  }
</script>

<template>
  <Dialog :dialog-id="DialogID.PageQRCode">
    <DialogContent>
      <DialogHeader>
        <DialogTitle>
          {{ $t("components.global.page_qr_code.page_url") }}
        </DialogTitle>
      </DialogHeader>
      <img :src="getQRCodeUrl()" />
    </DialogContent>
  </Dialog>

  <Tooltip>
    <TooltipTrigger as-child>
      <Button
        size="icon"
        :aria-label="$t('components.global.page_qr_code.qr_tooltip')"
        @click="openDialog(DialogID.PageQRCode)"
      >
        <MdiQrcode name="mdi-qrcode" />
      </Button>
    </TooltipTrigger>
    <TooltipContent>
      {{ $t("components.global.page_qr_code.qr_tooltip") }}
    </TooltipContent>
  </Tooltip>
</template>
