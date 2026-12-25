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
      :class="{ 'animate-spin': meta?.icon === 'loading' }"
      aria-hidden="true"
    />
    <span class="font-medium">{{ label }}</span>
    <span v-if="reasonText" class="text-xs opacity-80">{{ reasonText }}</span>
  </div>
</template>

<script setup lang="ts">
  import { computed, type Component } from "vue";
  import { useI18n } from "vue-i18n";
  import {
    ENTITY_WRITE_PHASE_META,
    type EntityWritePhaseIcon,
    type EntityWritePhaseTone,
    type EntityWriteStatus,
  } from "~/composables/use-entity-write";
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

  const meta = computed(() => (props.status ? ENTITY_WRITE_PHASE_META[props.status.phase] : null));

  const toneClasses: Record<EntityWritePhaseTone, string> = {
    neutral: "border-primary/25 bg-primary/5 text-foreground",
    success: "border-emerald-500/40 bg-emerald-500/10 text-emerald-800 dark:text-emerald-200",
    warning: "border-amber-500/40 bg-amber-500/10 text-amber-900 dark:text-amber-200",
    danger: "border-destructive/40 bg-destructive/10 text-destructive",
  };
  const toneClass = computed(() => toneClasses[meta.value?.tone ?? "neutral"]);

  const icons: Record<EntityWritePhaseIcon, Component> = {
    info: MdiInformationOutline,
    loading: MdiLoading,
    local: MdiContentSaveOutline,
    offline: MdiCloudOffOutline,
    check: MdiCheckCircleOutline,
    alert: MdiAlertCircleOutline,
  };
  const icon = computed(() => icons[meta.value?.icon ?? "info"]);
</script>
