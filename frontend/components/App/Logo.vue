<script setup lang="ts">
  import BrandLogo from "~/components/App/BrandLogo.vue";

  withDefaults(
    defineProps<{
      /** Theme token of the surface the mark is painted on. */
      surface?: string;
    }>(),
    { surface: "--background" }
  );
</script>

<template>
  <BrandLogo variant="mark" :surface="surface" />
</template>
