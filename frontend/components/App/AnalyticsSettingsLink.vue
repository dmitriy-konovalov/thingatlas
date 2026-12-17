<script setup lang="ts">
  import { useI18n } from "vue-i18n";

  defineProps<{
    href: string;
  }>();

  const { t } = useI18n();
</script>

<template>
  <a
    :href="href"
    data-testid="analytics-settings-link"
    class="fixed bottom-2 right-2 z-40 rounded-full border border-border bg-card/95 px-3 py-1.5 text-xs font-medium text-muted-foreground shadow-sm backdrop-blur transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
  >
    {{ t("analytics.settings_link") }}
  </a>
</template>
