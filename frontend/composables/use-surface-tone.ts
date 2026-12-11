import type { MaybeRefOrGetter } from "vue";

export type SurfaceTone = "light" | "dark";

// A surface at or above this lightness reads as light: its theme pairs it with
// a dark foreground, so the light brand artwork is used below it.
const LIGHT_SURFACE_LIGHTNESS = 55;

/**
 * Parses the lightness channel of a Tailwind HSL token such as
 * `212.239 41.104% 31.961%` or `hsl(212.239 41.104% 31.961%)`.
 */
export function lightnessFromHsl(value: string | null | undefined): number | null {
  if (!value) {
    return null;
  }

  const channels = value
    .trim()
    .replace(/^hsl\(\s*/i, "")
    .replace(/\s*\)$/, "")
    .split(/[\s,/]+/)
    .filter(Boolean);

  if (channels.length < 3) {
    return null;
  }

  const lightness = Number.parseFloat(channels[2] ?? "");
  return Number.isFinite(lightness) ? lightness : null;
}

function readLightness(cssVariable: string): number | null {
  if (typeof document === "undefined") {
    return null;
  }

  const styles = getComputedStyle(document.documentElement);
  let value = styles.getPropertyValue(cssVariable).trim();
  const visited = new Set<string>();

  // Atlas aliases its core tokens, so resolve `var(--atlas-*)` references.
  while (value.startsWith("var(") && !visited.has(value)) {
    visited.add(value);
    const referenced = value.slice(4, -1).split(",")[0]?.trim() ?? "";
    value = styles.getPropertyValue(referenced).trim();
  }

  return lightnessFromHsl(value);
}

/**
 * Tracks whether the surface painted with a theme token is light or dark.
 * Brand artwork switches between its colour and inverse variants with it.
 */
export function useSurfaceTone(cssVariable: MaybeRefOrGetter<string>) {
  const { theme } = useTheme();
  const tone = ref<SurfaceTone>("light");

  const update = () => {
    const lightness = readLightness(toValue(cssVariable));
    if (lightness !== null) {
      tone.value = lightness < LIGHT_SURFACE_LIGHTNESS ? "dark" : "light";
    }
  };

  if (import.meta.client) {
    update();
    onMounted(update);
    watch(theme, () => nextTick(update));
  }

  return tone;
}
