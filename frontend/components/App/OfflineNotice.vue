<template>
  <div
    role="status"
    :data-testid="testId"
    class="rounded-md border border-border bg-card p-4 text-sm text-muted-foreground"
  >
    {{ $t(messageKey) }}
  </div>
</template>

<script setup lang="ts">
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
