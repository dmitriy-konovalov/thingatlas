<script setup lang="ts">
  import type { EntityOut } from "~~/lib/api/types/data-contracts";
  import BaseContainer from "@/components/Base/Container.vue";
  import EntityHistory from "~/components/Entity/History.vue";

  const props = defineProps<{
    item: EntityOut;
  }>();
</script>

<template>
  <BaseContainer class="flex flex-col gap-8">
    <EntityHistory :entity-id="props.item.id" />
  </BaseContainer>
</template>
