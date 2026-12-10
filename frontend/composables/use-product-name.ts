import { computed } from "vue";
import { useI18n } from "vue-i18n";
import { productNameForLocale } from "~/lib/product-name";

/** Reactive product name for the current interface language. */
export function useProductName() {
  const { locale } = useI18n();
  return computed(() => productNameForLocale(locale.value));
}
