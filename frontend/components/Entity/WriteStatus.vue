<template>
  <div
    v-if="status && status.phase !== 'idle'"
    role="status"
    aria-live="polite"
    :data-testid="testId"
    :data-phase="status.phase"
    class="inline-flex max-w-full flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border px-3 py-2 text-sm leading-snug"
    :class="toneClass"
  >
    <component
      :is="icon"
      class="size-4 shrink-0"
      :class="{ 'animate-spin': status.phase === 'saving' }"
      aria-hidden="true"
    />
    <span class="font-medium">{{ label }}</span>
    <span v-if="reasonText" class="text-xs opacity-80">{{ reasonText }}</span>
  </div>
</template>

<script setup lang="ts">
  import { computed } from "vue";
  import { useI18n } from "vue-i18n";
  import type { EntityWriteStatus } from "~/composables/use-entity-write";
  import MdiAlertCircleOutline from "~icons/mdi/alert-circle-outline";
  import MdiCheckCircleOutline from "~icons/mdi/check-circle-outline";
  import MdiCloudOffOutline from "~icons/mdi/cloud-off-outline";
  import MdiContentSaveOutline from "~icons/mdi/content-save-outline";
  import MdiInformationOutline from "~icons/mdi/information-outline";
  import MdiLoading from "~icons/mdi/loading";

  const props = withDefaults(
    defineProps<{
      status: EntityWriteStatus | null | undefined;
      testId?: string;
    }>(),
    {
      testId: "entity-write-status",
    }
  );

  const { t, te } = useI18n();

  const label = computed(() => {
    if (!props.status) return "";
    return te(props.status.labelKey) ? t(props.status.labelKey) : props.status.labelKey;
  });

  const reasonText = computed(() => {
    const reason = props.status?.reason;
    if (!reason) return "";
    const key = `offline.entity_form.reason.${reason}`;
    if (te(key)) {
      return t("offline.entity_form.reason_detail", { reason: t(key) });
    }
    return t("offline.entity_form.reason_detail", { reason });
  });

  const toneClass = computed(() => {
    switch (props.status?.phase) {
      case "accepted":
      case "online":
        return "border-emerald-500/40 bg-emerald-500/10 text-emerald-800 dark:text-emerald-200";
      case "paused":
        return "border-amber-500/40 bg-amber-500/10 text-amber-900 dark:text-amber-200";
      case "conflict":
      case "requires_review":
      case "error":
        return "border-destructive/40 bg-destructive/10 text-destructive";
      default:
        return "border-primary/25 bg-primary/5 text-foreground";
    }
  });

  const icon = computed(() => {
    switch (props.status?.phase) {
      case "saving":
        return MdiLoading;
      case "local":
        return MdiContentSaveOutline;
      case "paused":
        return MdiCloudOffOutline;
      case "accepted":
      case "online":
        return MdiCheckCircleOutline;
      case "conflict":
      case "requires_review":
      case "error":
        return MdiAlertCircleOutline;
      default:
        return MdiInformationOutline;
    }
  });
</script>
