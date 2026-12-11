<template>
  <Badge
    v-if="appearance"
    variant="outline"
    data-testid="collection-status-badge"
    :title="t(appearance.label)"
    :class="appearance.badge"
  >
    <span class="mr-1 inline-block size-2 shrink-0 rounded-full" :class="appearance.dot" />
    <span v-if="!compact">{{ t(appearance.label) }}</span>
  </Badge>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { Badge } from "@/components/ui/badge";
  import { blockedClosureState, closureStatusKeys } from "~/lib/collection-status";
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

  const statusAppearance = {
    active: {
      label: "collection.status.active",
      badge: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 status-success",
      dot: "bg-emerald-500 status-dot-success",
    },
    inactive: {
      label: "collection.status.inactive",
      badge: "border-destructive/40 bg-destructive/10 text-destructive status-error",
      dot: "bg-destructive status-dot-error",
    },
    unconfirmed: {
      label: "collection.status.unconfirmed",
      badge: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400 status-warning",
      dot: "bg-amber-500 status-dot-warning",
    },
  } satisfies Record<CommercialStatus, { label: string; badge: string; dot: string }>;

  const closureAppearance = {
    open: {
      badge: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400 status-warning",
      dot: "bg-amber-500 status-dot-warning",
    },
    expired: {
      badge: "border-destructive/40 bg-destructive/10 text-destructive status-error",
      dot: "bg-destructive status-dot-error",
    },
  } satisfies Record<Exclude<CollectionClosureState, "cancelled">, { badge: string; dot: string }>;

  const appearance = computed(() => {
    const closure = blockedClosureState(props.closure);
    if (closure) {
      return { label: closureStatusKeys[closure].label, ...closureAppearance[closure] };
    }
    return props.status ? statusAppearance[props.status] : null;
  });
</script>
