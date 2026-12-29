<template>
  {{ formattedValue }}
</template>

<script setup lang="ts">
  import { computed } from "vue";
  import { fmtCurrency } from "~/composables/utils";
  import { getLocaleCode, useCurrency } from "~/composables/use-formatters";

  type Props = {
    amount: string | number;
  };

  const props = defineProps<Props>();
  const currency = useCurrency();

  const formattedValue = computed(() => {
    const amount = !props.amount || props.amount === "0" ? 0 : props.amount;
    return fmtCurrency(amount, currency.value, getLocaleCode());
  });
</script>
