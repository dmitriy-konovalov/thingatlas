/**
 * Public install metadata for the Atlas workspace. The hosted and self-hosted
 * images share the same static manifest; the public product name is
 * «Атлас вещей» in both cases.
 */
export type PwaIconPurpose = "any" | "maskable";

export interface PwaIcon {
  src: string;
  sizes: string;
  type: "image/png";
  purpose: PwaIconPurpose;
}

/**
 * Android installs use the regular icons as-is, while the maskable variant is
 * cropped to the launcher shape. Keep the maskable mark inside the W3C safe
 * circle (40% of the icon width) so no meaningful part is cut off.
 */
export const pwaIcons: PwaIcon[] = [
  {
    src: "pwa-192x192.png",
    sizes: "192x192",
    type: "image/png",
    purpose: "any",
  },
  {
    src: "pwa-512x512.png",
    sizes: "512x512",
    type: "image/png",
    purpose: "any",
  },
  {
    src: "pwa-maskable-512x512.png",
    sizes: "512x512",
    type: "image/png",
    purpose: "maskable",
  },
];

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
  icons: pwaIcons,
} as const;
