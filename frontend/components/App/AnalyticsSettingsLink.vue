<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { Button } from "@/components/ui/button";

  defineProps<{
    href: string;
  }>();

  const { t } = useI18n();
</script>

<template>
  <Button as-child variant="secondary" size="sm">
    <a :href="href" data-testid="analytics-settings-link">
      {{ t("analytics.settings_link") }}
    </a>
  </Button>
</template>
