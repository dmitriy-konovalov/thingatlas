<template>
  <DialogProvider>
    <ClientOnly>
      <Toaster class="pointer-events-auto" />
    </ClientOnly>

    <NuxtLayout>
      <Html :lang="locale" :data-theme="theme" />
      <Link rel="icon" type="image/svg+xml" href="/favicon.svg" sizes="any" />
      <Link rel="mask-icon" href="/mask-icon.svg" :color="pwaManifest.theme_color" />
      <Meta name="theme-color" :content="pwaManifest.theme_color" />
      <Link rel="manifest" href="/manifest.webmanifest" />
      <NuxtPage />
    </NuxtLayout>
  </DialogProvider>
</template>

<script lang="ts" setup>
  import { useI18n } from "vue-i18n";
  import { DialogProvider } from "@/components/ui/dialog-provider";
  import { Toaster } from "@/components/ui/sonner";
  import { pwaManifest } from "~/lib/data/pwa-manifest";

  const { theme } = useTheme();

  const { locale } = useI18n();
  const productName = useProductName();

  useHead(() => ({
    titleTemplate: (title?: string) => (title ? `${productName.value} | ${title}` : productName.value),
  }));

  useViewPreferencesSync();
</script>
