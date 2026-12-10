<template>
  <ScannerARView />
</template>

<script setup lang="ts">
  import ScannerARView from "@/components/Scanner/ARView.vue";
  import { useI18n } from "vue-i18n";

  const { t } = useI18n();

  definePageMeta({
    middleware: ["auth"],
    layout: "empty",
  });

  useHead({
    title: () => t("scanner_ar.title"),
  });
</script>
