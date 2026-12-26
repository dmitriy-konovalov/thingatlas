import type { RouteLocationNormalized } from "vue-router";
import type { UserOut } from "~~/lib/api/types/data-contracts";
import { linkedCollectionId } from "~/lib/collection-link";
import { resetSilentLoginSuppression } from "~/composables/use-silent-login";
import { useOfflineMode } from "~/composables/use-offline-mode";
import {
  isBrowserOffline,
  isPreparedOfflineOnlineOnlyBlocked,
  isPreparedOfflineOnlineOnlyRoute,
  isWriteOrAdminRoute,
  preparedOfflineOnlineOnlyRedirectPath,
  readOnlyRedirectPath,
} from "~/lib/offline/guard";
import {
  offlineInstanceId,
  readActiveOfflinePrincipal,
  readCachedUser,
  storeCachedUser,
  syntheticCachedUser,
} from "~/lib/offline/session-cache";

const USER_SELF_TIMEOUT_MS = 4_000;
const CACHED_USER_SELF_TIMEOUT_MS = 1_000;

async function readOfflineUser(instanceId: string): Promise<UserOut | null> {
  const cached = readCachedUser(instanceId);
  if (cached) {
    return cached;
  }
  const principalId = await readActiveOfflinePrincipal(instanceId);
  return principalId ? syntheticCachedUser(principalId) : null;
}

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
      if (import.meta.client && isBrowserOffline()) {
        // The session cookie may expire while the saved IndexedDB copy is
        // still valid. Without network the local identity opens that copy;
        // an explicit sign-out removes both the cache and the copy.
        const cached = await readOfflineUser(offlineInstanceId());
        if (cached) {
          ctx.user = cached;
        }
      }
      if (!ctx.user) {
        console.debug("[middleware/auth] isAuthorized returned false, redirecting to /");
        redirectTo.value = redirectTarget(to);
        return navigateTo("/");
      }
    } else {
      // A cold start without a local session must not call the authenticated
      // endpoint: its expected anonymous 401 would invalidate the session and
      // suppress the single hosted silent sign-in attempt on the login screen.
      return;
    }
  }

  // A link may name the collection it opens (for example the maintenance
  // reminder email). Apply it before the page setup issues collection-scoped
  // requests so the previous selection cannot win the first load.
  if (ctx.isAuthorized() && import.meta.client) {
    const requested = linkedCollectionId(to.query);
    if (requested && !isBrowserOffline()) {
      try {
        const { data: status } = await usePublicApi().status();
        if (status?.cloud === true) {
          const prefs = useViewPreferences();
          if (prefs.value.collectionId !== requested) {
            prefs.value.collectionId = requested;
          }
        }
      } catch {
        // Offline cold start cannot ask the server for deployment mode.
      }
    }
  }

  if (!ctx.user) {
    const instanceId = offlineInstanceId();
    const browserOffline = import.meta.client && isBrowserOffline();
    const cachedIdentity =
      !browserOffline && ctx.isAuthorized() && import.meta.client ? readCachedUser(instanceId) : null;
    if (cachedIdentity) {
      // iOS can report navigator.onLine=true while the device is in Airplane
      // Mode. Wait briefly for the real identity so account switches update
      // before rendering; if the request hangs, open from cache and let the
      // in-flight request refresh the session later.
      const update = api.user
        .self()
        .then(({ data, error, status }) => {
          if (!error && data?.item) {
            resetSilentLoginSuppression();
            silentLoginBlocked.value = false;
            ctx.user = data.item;
            storeCachedUser(instanceId, data.item);
            return { kind: "user", user: data.item } as const;
          }
          return { kind: "error", status } as const;
        })
        .catch(() => ({ kind: "network" }) as const);
      let timeoutHandle: ReturnType<typeof setTimeout> | undefined;
      const timeout = new Promise<"timeout">(resolve => {
        timeoutHandle = setTimeout(() => resolve("timeout"), CACHED_USER_SELF_TIMEOUT_MS);
      });
      try {
        const result = await Promise.race([update, timeout]);
        if (result === "timeout" || result.kind === "network") {
          ctx.user = cachedIdentity;
        } else if (result.kind === "error") {
          // The server answered but rejected the session or the collection
          // retained from the previous user. Do not keep showing the stale
          // cached identity; let the normal redirect flow recover.
          if (result.status === 403) {
            const prefs = useViewPreferences();
            if (prefs.value.collectionId) {
              prefs.value.collectionId = null;
            }
          }
          ctx.user = undefined;
        }
      } finally {
        if (timeoutHandle) {
          clearTimeout(timeoutHandle);
        }
      }
    } else if (browserOffline && ctx.isAuthorized()) {
      // A cold offline start must not wait for a network request that iOS can
      // leave pending in Airplane Mode. Reuse the locally cached identity and
      // let IndexedDB serve the saved collection copy.
      const cached = await readOfflineUser(instanceId);
      if (cached) {
        ctx.user = cached;
      }
    } else {
      console.log("Fetching user data");
      let fetchedUser: UserOut | undefined;
      let networkError = false;
      let timeoutHandle: ReturnType<typeof setTimeout> | undefined;
      try {
        const request = api.user.self();
        const timeout = new Promise<"timeout">(resolve => {
          timeoutHandle = setTimeout(() => resolve("timeout"), USER_SELF_TIMEOUT_MS);
        });
        const result = await Promise.race([request, timeout]);
        if (result === "timeout") {
          networkError = true;
        } else {
          const { data, error } = result;
          if (!error && data?.item) {
            fetchedUser = data.item;
          }
        }
      } catch {
        networkError = true;
      } finally {
        if (timeoutHandle) {
          clearTimeout(timeoutHandle);
        }
      }

      if (fetchedUser) {
        // An authenticated session was established, so a later sign-out may
        // start a fresh silent attempt.
        resetSilentLoginSuppression();
        silentLoginBlocked.value = false;
        ctx.user = fetchedUser;
        storeCachedUser(instanceId, fetchedUser);
      } else if (networkError && ctx.isAuthorized() && import.meta.client) {
        // Cold offline start: the session cookie is still present but the
        // server cannot be reached or does not answer in time. Reuse the last
        // local identity to open the copy.
        const cached = await readOfflineUser(instanceId);
        if (cached) {
          ctx.user = cached;
        }
      }
    }

    if (!ctx.user && to.path !== "/") {
      console.debug("[middleware/user] user is null and fetch failed, redirecting to /");
      redirectTo.value = redirectTarget(to);
      return navigateTo("/");
    }
  }

  if (ctx.user && import.meta.client) {
    try {
      const offline = useOfflineMode();
      const prefs = useViewPreferences();
      await offline.initializeForUser(ctx.user, prefs.value.collectionId ?? null);
      await offline.refresh();

      const requested = linkedCollectionId(to.query);
      if (requested) {
        const requestedState = await offline.getCollectionState(requested);
        if (requestedState?.saved && requestedState.principalActive) {
          offline.setUnavailableCollection(null);
          if (prefs.value.collectionId !== requested) {
            prefs.value.collectionId = requested;
            await offline.setActiveCollection(requested);
            await offline.refresh();
          }
        } else {
          if (offline.isReadOnly.value || isBrowserOffline()) {
            offline.setUnavailableCollection(requested);
          } else {
            offline.setUnavailableCollection(null);
          }
        }
      } else {
        offline.setUnavailableCollection(null);
      }

      if (offline.isReadOnly.value && isWriteOrAdminRoute(to.path)) {
        const redirect = readOnlyRedirectPath(to.path);
        if (redirect && redirect !== to.path) {
          return navigateTo(redirect);
        }
      }
      if (isPreparedOfflineOnlineOnlyBlocked(offline.state.value) && isPreparedOfflineOnlineOnlyRoute(to.path)) {
        const redirect = preparedOfflineOnlineOnlyRedirectPath(to.path);
        if (redirect && redirect !== to.path) {
          return navigateTo(redirect);
        }
      }
    } catch {
      // Offline storage is an enhancement; never block ordinary online routes.
    }
  }
});
