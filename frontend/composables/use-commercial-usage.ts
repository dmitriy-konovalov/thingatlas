import type { Ref } from "vue";
import type { CommercialUsageSummary } from "~~/lib/api/types/data-contracts";

/**
 * Owner-wide commercial usage and limits. The endpoint works without a
 * selected collection, so every hosted screen that needs to explain a blocked
 * action reads the same summary instead of recalculating it.
 *
 * The caller passes the hosted-mode flag it renders from, so the summary
 * follows exactly the same status read as the screen around it.
 *
 * Self-hosted builds have no commercial limits, so they never request it and
 * keep `usage` empty. A failed read is reported separately from "no limits" so
 * a screen never shows an invented zero.
 */
export function useCommercialUsage(isCloud: Ref<boolean>) {
  const api = useUserApi();

  const usage = ref<CommercialUsageSummary | null>(null);
  const loading = ref(false);
  const failed = ref(false);

  async function load() {
    if (!isCloud.value) {
      usage.value = null;
      loading.value = false;
      failed.value = false;
      return;
    }

    loading.value = true;
    failed.value = false;
    const { data, error } = await api.user.commercialUsage();
    loading.value = false;

    if (error || !data?.item) {
      usage.value = null;
      failed.value = true;
      return;
    }

    usage.value = data.item;
  }

  watch(
    isCloud,
    cloud => {
      if (cloud) {
        void load();
        return;
      }

      usage.value = null;
      loading.value = false;
      failed.value = false;
    },
    { immediate: true }
  );

  return { usage, loading, failed, load };
}
