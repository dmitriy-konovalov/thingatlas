<script setup lang="ts">
  import { ProgressIndicator, ProgressRoot, type ProgressRootProps } from "reka-ui";
  import { computed, type HTMLAttributes } from "vue";
  import { cn } from "@/lib/utils";

  const props = withDefaults(
    defineProps<
      ProgressRootProps & {
        class?: HTMLAttributes["class"];
        indicatorClass?: string;
        trackClass?: string;
      }
    >(),
    {
      modelValue: 0,
    }
  );

  const value = computed(() => {
    return props.modelValue ?? 0;
  });

  const delegatedProps = computed(() => {
    const { class: _, indicatorClass: __, trackClass: ___, ...delegated } = props;

    return delegated;
  });

  const indicatorClasses = computed(() =>
    cn(
      "size-full flex-1 transition-all",
      props.indicatorClass || {
        "bg-green-500": value.value > 50,
        "bg-yellow-500": value.value > 25 && value.value < 50,
        "bg-red-500": value.value < 25,
      }
    )
  );
</script>

<template>
  <ProgressRoot
    v-bind="delegatedProps"
    :class="cn('relative h-2 w-full overflow-hidden rounded-full bg-secondary', props.trackClass, props.class)"
  >
    <ProgressIndicator :class="indicatorClasses" :style="`transform: translateX(-${100 - value}%);`" />
  </ProgressRoot>
</template>
