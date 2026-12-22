<template>
  <Card class="overflow-hidden shadow-xl">
    <CardHeader v-if="$slots.title" class="px-4 sm:px-6" :class="$slots['title-actions'] ? 'py-4 sm:py-5' : 'py-5'">
      <div class="flex items-center" :class="$slots['title-actions'] ? 'gap-1.5 sm:gap-2' : 'gap-2'">
        <component
          :is="collapsable ? 'button' : 'div'"
          class="min-w-0 text-left"
          v-on="collapsable ? { click: toggle } : {}"
        >
          <h3
            class="flex items-center whitespace-nowrap font-medium leading-6"
            :class="$slots['title-actions'] ? 'text-base sm:text-lg' : 'text-lg'"
          >
            <slot name="title" />
            <template v-if="collapsable">
              <span
                class="shrink-0 transition-transform"
                :class="[$slots['title-actions'] ? 'ml-1.5' : 'ml-2', { 'rotate-180': collapsed }]"
              >
                <MdiChevronDown :class="$slots['title-actions'] ? 'size-5 sm:size-6' : 'size-6'" />
              </span>
            </template>
          </h3>
        </component>
        <div v-if="$slots['title-actions']" class="ml-auto flex min-w-0 shrink items-center justify-end">
          <slot name="title-actions" />
        </div>
      </div>
      <p v-if="$slots.subtitle" class="mt-1 max-w-2xl text-sm text-foreground/70">
        <slot name="subtitle" />
      </p>
    </CardHeader>
    <CardContent
      :class="{
        'max-h-[9000px]': collapsable && !collapsed,
        'max-h-0 overflow-hidden': collapsed,
      }"
      class="p-0 transition-[max-height] duration-200"
    >
      <slot />
    </CardContent>
  </Card>
</template>

<script setup lang="ts">
  import MdiChevronDown from "~icons/mdi/chevron-down";
  import { Card, CardContent, CardHeader } from "@/components/ui/card";

  defineProps<{
    collapsable?: boolean;
  }>();

  function toggle() {
    collapsed.value = !collapsed.value;
  }

  const collapsed = ref(false);
</script>
