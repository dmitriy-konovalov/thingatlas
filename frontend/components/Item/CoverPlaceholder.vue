<script setup lang="ts">
  const props = withDefaults(
    defineProps<{
      /** Theme token of the surface the cover sits on. */
      surface?: string;
    }>(),
    { surface: "--card" }
  );

  const tone = useSurfaceTone(() => props.surface);
  const source = computed(() => (tone.value === "dark" ? "/card-placeholder-inverse.svg" : "/card-placeholder.svg"));
</script>

<template>
  <img :src="source" alt="" aria-hidden="true" data-testid="card-placeholder" class="object-cover" />
</template>
