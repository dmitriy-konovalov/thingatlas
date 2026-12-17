<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import type { AnalyticsConsentNotice } from "~/lib/analytics";

  const props = defineProps<{
    notice: AnalyticsConsentNotice | null;
  }>();

  const { t } = useI18n();
  const message = computed(() => (props.notice ? t(`analytics.notice.${props.notice}`) : null));
</script>

<template>
  <p
    v-if="message"
    role="status"
    data-testid="analytics-notice"
    class="fixed inset-x-2 top-2 z-50 mx-auto max-w-2xl rounded-md border border-primary/30 bg-card px-4 py-3 text-sm text-card-foreground shadow-lg"
  >
    {{ message }}
  </p>
</template>
