export type DaisyTheme =
  | "homebox"
  | "atlas"
  | "light"
  | "dark"
  | "cupcake"
  | "bumblebee"
  | "emerald"
  | "corporate"
  | "synthwave"
  | "retro"
  | "cyberpunk"
  | "valentine"
  | "halloween"
  | "garden"
  | "forest"
  | "aqua"
  | "lofi"
  | "pastel"
  | "fantasy"
  | "wireframe"
  | "black"
  | "luxury"
  | "dracula"
  | "cmyk"
  | "autumn"
  | "business"
  | "acid"
  | "lemonade"
  | "night"
  | "coffee"
  | "winter";

export type ThemeOption = {
  label: string;
  value: DaisyTheme;
};

export const themes: ThemeOption[] = [
  {
    label: "Homebox",
    value: "homebox",
  },
  {
    label: "Atlas",
    value: "atlas",
  },
  {
    label: "Garden",
    value: "garden",
  },
  {
    label: "Light",
    value: "light",
  },
  {
    label: "Cupcake",
    value: "cupcake",
  },
  {
    label: "Bumblebee",
    value: "bumblebee",
  },
  {
    label: "Emerald",
    value: "emerald",
  },
  {
    label: "Corporate",
    value: "corporate",
  },
  {
    label: "Synthwave",
    value: "synthwave",
  },
  {
    label: "Retro",
    value: "retro",
  },
  {
    label: "Cyberpunk",
    value: "cyberpunk",
  },
  {
    label: "Valentine",
    value: "valentine",
  },
  {
    label: "Halloween",
    value: "halloween",
  },
  {
    label: "Forest",
    value: "forest",
  },
  {
    label: "Aqua",
    value: "aqua",
  },
  {
    label: "Lofi",
    value: "lofi",
  },
  {
    label: "Pastel",
    value: "pastel",
  },
  {
    label: "Fantasy",
    value: "fantasy",
  },
  {
    label: "Wireframe",
    value: "wireframe",
  },
  {
    label: "Black",
    value: "black",
  },
  {
    label: "Luxury",
    value: "luxury",
  },
  {
    label: "Dracula",
    value: "dracula",
  },
  {
    label: "Cmyk",
    value: "cmyk",
  },
  {
    label: "Autumn",
    value: "autumn",
  },
  {
    label: "Business",
    value: "business",
  },
  {
    label: "Acid",
    value: "acid",
  },
  {
    label: "Lemonade",
    value: "lemonade",
  },
  {
    label: "Night",
    value: "night",
  },
  {
    label: "Coffee",
    value: "coffee",
  },
  {
    label: "Winter",
    value: "winter",
  },
];

export const darkThemes: DaisyTheme[] = [
  "synthwave",
  "retro",
  "cyberpunk",
  "valentine",
  "halloween",
  "forest",
  "aqua",
  "black",
  "luxury",
  "dracula",
  "business",
  "night",
  "coffee",
];

/** Theme shown when no saved choice exists on a hosted deployment. */
export const hostedDefaultTheme: DaisyTheme = "atlas";

/** Theme shown when no saved choice exists on a self-hosted deployment. */
export const selfHostedDefaultTheme: DaisyTheme = "homebox";

const knownThemes = new Set<string>(themes.map(theme => theme.value));

export function isDaisyTheme(value: unknown): value is DaisyTheme {
  return typeof value === "string" && knownThemes.has(value);
}

/**
 * Theme choice order shared by the pre-render bootstrap, application startup
 * and preference sync: an explicit saved theme wins, then the deployment
 * default. A hosted deployment makes Atlas its first paint; every other
 * deployment keeps HomeBox.
 */
export function resolveTheme(saved: unknown, cloud: boolean): DaisyTheme {
  if (isDaisyTheme(saved)) {
    return saved;
  }
  return cloud ? hostedDefaultTheme : selfHostedDefaultTheme;
}
