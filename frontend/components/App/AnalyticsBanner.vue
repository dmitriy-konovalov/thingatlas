<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import { Button } from "@/components/ui/button";
  import { analyticsConsentActionUrl, analyticsLegalRevisionUrl, type AnalyticsConsentRevision } from "~/lib/analytics";

  const props = defineProps<{
    revision: AnalyticsConsentRevision;
    returnTo: string;
    landingUrl: string;
    settingsUrl?: string | null;
  }>();

  const emit = defineEmits<{
    dismiss: [];
  }>();

  const { t } = useI18n();
  const actionUrl = computed(() => analyticsConsentActionUrl(props.landingUrl));
  const revisionUrl = computed(() => analyticsLegalRevisionUrl(props.landingUrl, props.revision.legalRevisionPath));
</script>

<template>
  <section
    role="region"
    aria-labelledby="analytics-banner-title"
    data-testid="analytics-banner"
    data-analytics-banner="shown"
    class="fixed inset-x-2 bottom-2 z-50 mx-auto flex max-w-3xl flex-col gap-3 rounded-lg border border-primary/30 bg-card p-4 text-card-foreground shadow-xl sm:flex-row sm:items-center sm:gap-4 sm:p-5"
  >
    <div class="min-w-0 grow space-y-1">
      <h2 id="analytics-banner-title" class="text-base font-semibold">
        {{ t("analytics.banner.title") }}
      </h2>
      <p class="text-sm text-muted-foreground">
        {{ t("analytics.banner.description") }}
      </p>
      <div class="flex flex-wrap gap-x-4 gap-y-1 text-sm">
        <a
          :href="revisionUrl"
          data-testid="analytics-revision-link"
          class="rounded-sm font-medium text-primary underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
        >
          {{ t("analytics.banner.revision", { revision: revision.revision }) }}
        </a>
        <a
          v-if="settingsUrl"
          :href="settingsUrl"
          data-testid="analytics-settings-link"
          class="rounded-sm font-medium text-primary underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
        >
          {{ t("analytics.settings_link") }}
        </a>
      </div>
    </div>
    <div class="flex shrink-0 flex-col gap-2 sm:items-end">
      <form method="post" :action="actionUrl" class="flex flex-wrap gap-2">
        <input type="hidden" name="revisionId" :value="revision.revisionId" />
        <input type="hidden" name="returnTo" :value="returnTo" />
        <Button
          type="submit"
          name="decision"
          value="granted"
          variant="secondary"
          size="sm"
          class="min-h-10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 sm:min-h-8"
        >
          {{ t("analytics.banner.allow") }}
        </Button>
        <Button
          type="submit"
          name="decision"
          value="declined"
          variant="secondary"
          size="sm"
          class="min-h-10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 sm:min-h-8"
        >
          {{ t("analytics.banner.decline") }}
        </Button>
      </form>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        :aria-label="t('analytics.banner.hide_aria')"
        class="min-h-10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 sm:min-h-8"
        @click="emit('dismiss')"
      >
        {{ t("analytics.banner.hide") }}
      </Button>
    </div>
  </section>
</template>
