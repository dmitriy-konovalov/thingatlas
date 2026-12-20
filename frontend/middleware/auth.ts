import type { RouteLocationNormalized } from "vue-router";
import { linkedCollectionId } from "~/lib/collection-link";
import { resetSilentLoginSuppression } from "~/composables/use-silent-login";

// Keep the whole internal route for a later sign-in, but never carry the
// silent-attempt marker itself into the next login.
function redirectTarget(to: RouteLocationNormalized): string {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(to.query)) {
    if (key === "oidc_silent" || value === null) {
      continue;
    }
    for (const item of Array.isArray(value) ? value : [value]) {
      if (item !== null) {
        query.append(key, item);
      }
    }
  }
  const search = query.toString();
  return to.path + (search ? `?${search}` : "") + to.hash;
}

export default defineNuxtRouteMiddleware(async to => {
  const ctx = useAuthContext();
  const api = useUserApi();
  const redirectTo = useState("authRedirect");
  const silentLoginBlocked = useState<boolean>("silentLoginBlocked", () => false);

  if (to.query.oidc_silent === "blocked") {
    // A silent attempt needed interaction. Keep the login screen waiting for
    // the user even when browser storage is unavailable.
    silentLoginBlocked.value = true;
  }

  if (!ctx.isAuthorized()) {
    if (to.path !== "/") {
      console.debug("[middleware/auth] isAuthorized returned false, redirecting to /");
      redirectTo.value = redirectTarget(to);
      return navigateTo("/");
    }
    // A cold start without a local session must not call the authenticated
    // endpoint: its expected anonymous 401 would invalidate the session and
    // suppress the single hosted silent sign-in attempt on the login screen.
    return;
  }

  // A link may name the collection it opens (for example the maintenance
  // reminder email). Apply it before the page setup issues collection-scoped
  // requests so the previous selection cannot win the first load.
  if (ctx.isAuthorized() && import.meta.client) {
    const requested = linkedCollectionId(to.query);
    if (requested) {
      const { data: status } = await usePublicApi().status();
      if (status?.cloud === true) {
        const prefs = useViewPreferences();
        if (prefs.value.collectionId !== requested) {
          prefs.value.collectionId = requested;
        }
      }
    }
  }

  if (!ctx.user) {
    console.log("Fetching user data");
    const { data, error } = await api.user.self();
    if (error) {
      if (to.path !== "/") {
        console.debug("[middleware/user] user is null and fetch failed, redirecting to /");
        redirectTo.value = redirectTarget(to);
        return navigateTo("/");
      }
    }

    if (!error) {
      // An authenticated session was established, so a later sign-out may
      // start a fresh silent attempt.
      resetSilentLoginSuppression();
      silentLoginBlocked.value = false;
    }
    ctx.user = data.item;
  }
});
