<template>
  <div class="flex flex-wrap items-center gap-3 border-t border-border bg-muted/20 px-4 py-3 sm:px-6">
    <div v-if="$slots.default" class="flex flex-wrap items-center gap-2">
      <slot />
    </div>
    <Button
      type="button"
      size="sm"
      class="h-10 w-full sm:ml-auto sm:w-auto sm:min-w-32"
      :disabled="saving"
      :data-testid="testId"
      @click="$emit('save')"
    >
      <MdiLoading v-if="saving" class="animate-spin" />
      <MdiContentSaveOutline v-else aria-hidden="true" />
      {{ $t("global.save") }}
    </Button>
  </div>
</template>

<script setup lang="ts">
  import MdiLoading from "~icons/mdi/loading";
  import MdiContentSaveOutline from "~icons/mdi/content-save-outline";
  import { Button } from "@/components/ui/button";

  withDefaults(
    defineProps<{
      saving: boolean;
      testId?: string;
    }>(),
    {
      testId: undefined,
    }
  );

  defineEmits<{
    save: [];
  }>();
</script>
