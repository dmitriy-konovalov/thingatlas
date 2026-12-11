import type { ComputedRef } from "vue";
import { resolveTheme, themes as themeOptions, type DaisyTheme } from "~~/lib/data/themes";

export interface UseTheme {
  theme: ComputedRef<DaisyTheme>;
  setTheme: (theme: DaisyTheme) => void;
}

// Includes the legacy `dark` class that older builds may have left on <html>.
export const themes = ["dark", ...themeOptions.map(option => `theme-${option.value}`)];

function removeThemeClasses(htmlEl: HTMLElement) {
  const prefixedThemeClasses = Array.from(htmlEl.classList).filter(className => className.startsWith("theme-"));
  if (prefixedThemeClasses.length > 0) {
    htmlEl.classList.remove(...prefixedThemeClasses);
  }

  htmlEl.classList.remove(...themes);
}

/**
 * Applies a resolved theme before the application renders. The pre-render
 * bootstrap in `public/set-theme.js` performs the same class assignment, so
 * the first paint and the hydrated application agree.
 */
export function applyThemeToDocument(newTheme: DaisyTheme) {
  if (typeof document === "undefined") {
    return;
  }

  const htmlEl = document.documentElement;
  htmlEl.setAttribute("data-theme", newTheme);
  removeThemeClasses(htmlEl);
  htmlEl.classList.add("theme-" + newTheme);
}

export function useTheme(): UseTheme {
  const preferences = useViewPreferences();
  const { isCloud } = useAppStatus();

  // A saved theme always wins. Without one, the deployment default applies,
  // without turning that default into the user's saved choice.
  const theme = computed(() => resolveTheme(preferences.value.theme, isCloud.value));

  const setTheme = (newTheme: DaisyTheme) => {
    preferences.value.theme = newTheme;
  };

  if (import.meta.client) {
    applyThemeToDocument(theme.value);
  }

  onMounted(() => {
    applyThemeToDocument(theme.value);
  });

  watch(theme, newTheme => {
    applyThemeToDocument(newTheme);
  });

  return { theme, setTheme };
}

export function useIsThemeInList(list: DaisyTheme[]) {
  const theme = useTheme();

  return computed(() => {
    return list.includes(theme.theme.value);
  });
}
