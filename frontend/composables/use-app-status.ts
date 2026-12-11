import type { APISummary } from "~/lib/api/types/data-contracts";

/**
 * Shared public status. Nuxt keys useAsyncData by name, so every component
 * that needs to know whether the hosted cloud mode is active makes at most one
 * /status request and receives the same value during SSR and hydration.
 */
export function useAppStatus() {
  const api = usePublicApi();

  const asyncData = useAsyncData<APISummary | null>("public-status", async () => {
    const { data } = await api.status();
    return data ?? null;
  });

  const status = computed(() => asyncData.data.value ?? null);
  const isCloud = computed(() => status.value?.cloud === true);

  return { status, isCloud, ready: asyncData };
}
