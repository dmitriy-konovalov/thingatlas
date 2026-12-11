<script setup lang="ts">
  const props = withDefaults(
    defineProps<{
      /** Full lockup with the product name, or the compact sign. */
      variant?: "full" | "mark";
      /** Theme token of the surface the artwork is painted on. */
      surface?: string;
      /** Hide the artwork from assistive technology when a text name is adjacent. */
      decorative?: boolean;
    }>(),
    {
      variant: "full",
      surface: "--background",
      decorative: false,
    }
  );

  const productName = useProductName();
  const tone = useSurfaceTone(() => props.surface);

  const source = computed(() => {
    if (props.variant === "mark") {
      return tone.value === "dark" ? "/mark-inverse.svg" : "/mark-color.svg";
    }
    return tone.value === "dark" ? "/logo-full-inverse.svg" : "/logo-full.svg";
  });
</script>

<template>
  <img
    :src="source"
    :alt="decorative ? '' : productName"
    :aria-hidden="decorative ? 'true' : undefined"
    data-testid="brand-logo"
    class="block object-contain"
  />
</template>
