import { resolveTheme } from "~~/lib/data/themes";
import { applyThemeToDocument } from "~~/composables/use-theme";

// Keep the first application render close to the pre-render paint. The
// telemetry plugin already waits for the same status endpoint, so this only
// reuses that one request and never turns a slow backend into a hung app.
const STATUS_WAIT_MS = 1500;

export default defineNuxtPlugin(async () => {
  const preferences = useViewPreferences();
  const { isCloud, status, ready } = useAppStatus();

  if (!status.value) {
    await Promise.race([ready, new Promise(resolve => setTimeout(resolve, STATUS_WAIT_MS))]);
  }

  applyThemeToDocument(resolveTheme(preferences.value.theme, isCloud.value));
});
