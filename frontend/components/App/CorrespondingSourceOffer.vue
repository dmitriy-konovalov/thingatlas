<script lang="ts" setup>
  import MdiOpenInNew from "~icons/mdi/open-in-new";
  import { useAppStatus } from "~/composables/use-app-status";

  withDefaults(
    defineProps<{
      compact?: boolean;
    }>(),
    { compact: false }
  );

  const { status } = useAppStatus();
  const productName = useProductName();
  const offer = computed(() => status.value?.correspondingSource ?? null);
</script>

<template>
  <div
    v-if="offer"
    data-testid="corresponding-source"
    :class="
      compact
        ? 'text-center text-sm'
        : 'mt-6 rounded-md border border-primary/30 bg-primary/5 p-4 text-sm text-foreground'
    "
  >
    <template v-if="!compact">
      <p class="font-medium">
        {{ $t("global.corresponding_source.title") }}
      </p>
      <p class="mt-1 text-muted-foreground">
        {{
          $t("global.corresponding_source.body", {
            product: productName,
            version: offer.version,
            commit: offer.commit,
          })
        }}
      </p>
    </template>
    <a
      :href="offer.url"
      target="_blank"
      rel="noopener noreferrer"
      :class="
        compact
          ? 'inline-flex items-center gap-2 rounded-full border border-primary/30 bg-primary/5 px-3 py-1 font-medium hover:bg-primary/10'
          : 'mt-2 inline-flex items-center gap-1 font-medium underline underline-offset-2'
      "
      data-testid="corresponding-source-link"
    >
      {{ $t("global.corresponding_source.link") }}
      <MdiOpenInNew class="size-4" />
    </a>
  </div>
</template>
