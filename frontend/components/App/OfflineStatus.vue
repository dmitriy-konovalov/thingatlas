<template>
  <div
    v-if="visible"
    role="status"
    aria-live="polite"
    aria-atomic="true"
    data-testid="offline-status"
    :data-status="status"
    class="flex min-h-8 shrink-0 items-center justify-center gap-2 border-b border-border bg-card px-3 py-1.5 text-center text-sm font-medium text-foreground"
  >
    <component
      :is="icon"
      class="size-4 shrink-0"
      :class="{ 'animate-spin [animation-direction:reverse]': status === 'syncing' }"
      aria-hidden="true"
    />
    <span>{{ $t(`offline.status.${status}`) }}</span>
  </div>
</template>

<script setup lang="ts">
  import { computed } from "vue";
  import MdiCloudCheckOutline from "~icons/mdi/cloud-check-outline";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiSync from "~icons/mdi/sync";
  import { useOfflineMode } from "~/composables/use-offline-mode";

  const offline = useOfflineMode();

  const status = computed(() => offline.status.value);
  const visible = computed(() => offline.saved.value && status.value !== null);

  const icon = computed(() => {
    if (status.value === "online") return MdiCloudCheckOutline;
    if (status.value === "syncing") return MdiSync;
    return MdiCloudOffOutline;
  });
</script>
