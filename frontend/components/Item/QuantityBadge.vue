<template>
  <Tooltip>
    <TooltipTrigger :aria-label="$t('global.quantity')">
      <Badge data-testid="item-quantity-badge">
        {{ quantity }}
      </Badge>
    </TooltipTrigger>
    <TooltipContent>
      {{ $t("global.quantity") }}
    </TooltipContent>
  </Tooltip>
</template>

<script setup lang="ts">
  import { Badge } from "@/components/ui/badge";
  import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";

  defineProps<{
    quantity: number;
  }>();
</script>
