<script setup lang="ts">
  import { computed, onMounted, ref, watch } from "vue";
  import { useRoute } from "#imports";
  import AnalyticsBanner from "~/components/App/AnalyticsBanner.vue";
  import AnalyticsNotice from "~/components/App/AnalyticsNotice.vue";
  import AnalyticsSettingsLink from "~/components/App/AnalyticsSettingsLink.vue";
  import {
    analyticsNoticeFor,
    analyticsReturnToFromUrl,
    analyticsSettingsUrl,
    hasSensitiveAnalyticsQuery,
    isAnalyticsPathSensitive,
    parseAnalyticsShellState,
    type AnalyticsShellState,
  } from "~/lib/analytics";
  import {
    cleanupYandexMetrikaBrowser,
    ensureYandexMetrika,
    isYandexMetrikaLoaded,
    pauseYandexMetrika,
    resumeYandexMetrika,
    sendYandexMetrikaHit,
  } from "~/lib/analytics/browser";

  const route = useRoute();
  const state = ref<AnalyticsShellState | null>(
    import.meta.client && typeof window !== "undefined"
      ? parseAnalyticsShellState(window.__thingatlasAnalyticsConsent)
      : null
  );
  const dismissed = ref(false);

  const revision = computed(() => state.value?.revision ?? null);
  const landingUrl = computed(() => state.value?.landingUrl ?? null);
  const notice = computed(() => analyticsNoticeFor(route.query.analytics));

  const returnTo = computed(() => {
    if (import.meta.client && typeof window !== "undefined") {
      try {
        return analyticsReturnToFromUrl(new URL(route.fullPath, window.location.origin), window.location.origin);
      } catch {
        return state.value?.returnTo ?? "";
      }
    }
    return state.value?.returnTo ?? "";
  });

  const settingsUrl = computed(() =>
    landingUrl.value ? analyticsSettingsUrl(landingUrl.value, returnTo.value) : null
  );
  const showBanner = computed(
    () => state.value?.kind === "undecided" && revision.value !== null && landingUrl.value !== null && !dismissed.value
  );

  let previousPath: string | null = null;
  let reloadingForCounter = false;

  function hasInvitationContinuation(): boolean {
    return hasSensitiveAnalyticsQuery(route.query);
  }

  function applyAnalyticsRoute() {
    const current = state.value;
    if (!current) {
      return;
    }
    if (!current.granted) {
      if (current.cleanup || current.kind === "declined") {
        cleanupYandexMetrikaBrowser(current.cookieDomain);
      }
      previousPath = route.path;
      return;
    }

    const path = route.path;
    if (isAnalyticsPathSensitive(path) || hasInvitationContinuation()) {
      pauseYandexMetrika();
      previousPath = path;
      return;
    }

    const counterId = current.counterId;
    if (!counterId) {
      if (current.sensitive && import.meta.client && typeof window !== "undefined" && !reloadingForCounter) {
        // The sensitive initial shell deliberately carries no counter
        // parameters; load a fresh non-sensitive shell with the verified
        // counter state instead of keeping analytics off after leaving it.
        reloadingForCounter = true;
        window.location.assign(route.fullPath);
        return;
      }
      previousPath = path;
      return;
    }

    resumeYandexMetrika();
    const alreadyLoaded = isYandexMetrikaLoaded();
    if (!alreadyLoaded) {
      ensureYandexMetrika(counterId, current.revision?.revisionId, path);
    } else if (previousPath !== null && previousPath !== path) {
      sendYandexMetrikaHit(counterId, path);
    }
    previousPath = path;
  }

  onMounted(() => {
    applyAnalyticsRoute();
  });

  watch(
    () => route.fullPath,
    () => {
      applyAnalyticsRoute();
    }
  );
</script>

<template>
  <div v-if="state" data-analytics-ui="true">
    <AnalyticsNotice :notice="notice" />
    <AnalyticsBanner
      v-if="showBanner && revision && landingUrl"
      :revision="revision"
      :return-to="returnTo"
      :landing-url="landingUrl"
      :settings-url="settingsUrl"
      @dismiss="dismissed = true"
    />
    <AnalyticsSettingsLink v-else-if="settingsUrl" :href="settingsUrl" />
  </div>
</template>
