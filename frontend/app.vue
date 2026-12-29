<template>
  <ConfigProvider :scroll-body="false">
    <DialogProvider>
      <NuxtLoadingIndicator color="hsl(var(--primary))" :height="3" :throttle="200" />
      <ClientOnly>
        <Toaster class="pointer-events-auto" />
      </ClientOnly>

      <NuxtLayout>
        <Html :lang="locale" :data-theme="theme" />
        <Link rel="manifest" href="/manifest.webmanifest" />
        <Meta name="theme-color" :content="pwaManifest.theme_color" />
        <NuxtPage />
      </NuxtLayout>
      <OfflineFileDialog />
      <AppAnalyticsConsent />
    </DialogProvider>
  </ConfigProvider>
</template>

<script lang="ts" setup>
  import { useI18n } from "vue-i18n";
  import { ConfigProvider } from "reka-ui";
  import NuxtLoadingIndicator from "#app/components/nuxt-loading-indicator";
  import { DialogProvider } from "@/components/ui/dialog-provider";
  import { Toaster } from "@/components/ui/sonner";
  import AppAnalyticsConsent from "~/components/App/AnalyticsConsent.vue";
  import OfflineFileDialog from "~/components/Offline/FileDialog.vue";
  import { pwaManifest } from "~/lib/data/pwa-manifest";

  const { theme } = useTheme();

  const { locale } = useI18n();
  const productName = useProductName();

  useHead(() => ({
    titleTemplate: (title?: string) => (title ? `${productName.value} | ${title}` : productName.value),
  }));

  useViewPreferencesSync();
</script>
