<template>
  <span
    v-if="availability.kind !== 'ready'"
    class="inline-flex shrink-0 items-center gap-1.5"
    :class="[
      compact ? 'text-[11px]' : 'text-[13px]',
      availability.kind === 'forbidden'
        ? 'collection-status-danger text-destructive'
        : 'collection-status-warning text-amber-700 dark:text-amber-400',
    ]"
    :title="t(availability.labelKey)"
    data-testid="collection-status-indicator"
    :data-status="availability.reason"
  >
    <MdiLockOutline v-if="availability.kind === 'forbidden'" class="size-4 shrink-0" aria-hidden="true" />
    <MdiProgressClock v-else class="size-4 shrink-0" aria-hidden="true" />
    <span class="font-medium">{{ t(availability.labelKey) }}</span>
  </span>
</template>

<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import MdiLockOutline from "~icons/mdi/lock-outline";
  import MdiProgressClock from "~icons/mdi/progress-clock";
  import { collectionAvailability } from "~/lib/collection-status";
  import type { CollectionClosureState, CommercialStatus } from "~/lib/api/types/non-generated";

  const props = withDefaults(
    defineProps<{
      status?: CommercialStatus | null;
      closure?: CollectionClosureState | null;
      compact?: boolean;
    }>(),
    { status: null, closure: null, compact: false }
  );

  const { t } = useI18n();

  const availability = computed(() =>
    collectionAvailability({
      commercialStatus: props.status,
      closure: { state: props.closure },
    })
  );
</script>
