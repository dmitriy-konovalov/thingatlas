const DEFAULT_PRODUCT_NAME = "ThingAtlas";
const RUSSIAN_PRODUCT_NAME = "Атлас вещей";

/**
 * Product name shown in the interface. It follows the interface language and
 * stays outside the synchronized locale dictionaries (see ADR 0014).
 */
export function productNameForLocale(locale: string | null | undefined): string {
  const language = (locale ?? "").split(/[-_]/)[0]?.toLowerCase();
  return language === "ru" ? RUSSIAN_PRODUCT_NAME : DEFAULT_PRODUCT_NAME;
}
