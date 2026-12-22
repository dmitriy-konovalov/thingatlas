<template>
  <div
    role="status"
    :data-testid="testId"
    class="offline-shell offline-callout-info mx-auto flex w-full max-w-2xl items-start gap-3 rounded-2xl p-4 text-sm"
  >
    <span class="bg-current/10 grid size-8 shrink-0 place-items-center rounded-full">
      <MdiCloudOffOutline class="size-4" aria-hidden="true" />
    </span>
    <div class="min-w-0 space-y-2">
      <p class="leading-relaxed">{{ $t(messageKey) }}</p>
      <NuxtLink to="/offline" class="inline-flex items-center gap-1 font-semibold underline underline-offset-4">
        {{ $t("offline.settings.open_settings") }}
      </NuxtLink>
    </div>
  </div>
</template>

<script setup lang="ts">
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";

  withDefaults(
    defineProps<{
      messageKey: string;
      testId?: string;
    }>(),
    {
      testId: "offline-label-not-found",
    }
  );
</script>
