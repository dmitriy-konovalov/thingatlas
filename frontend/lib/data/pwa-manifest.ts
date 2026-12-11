/**
 * Public install metadata for the Atlas workspace. The hosted and self-hosted
 * images share the same static manifest; the public product name is
 * «Атлас вещей» in both cases.
 */
export const pwaManifest = {
  name: "Атлас вещей",
  short_name: "Атлас вещей",
  description: "Инвентарь коллекций: у каждой вещи есть адрес.",
  lang: "ru",
  theme_color: "#304F73",
  background_color: "#DCE9F7",
  start_url: "/home",
  display: "standalone",
  scope: "/",
} as const;
