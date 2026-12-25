import { PublicApi } from "~~/lib/api/public";
import { UserClient } from "~~/lib/api/user";
import { personalDataConsentRedirect } from "~~/lib/api/consent";
import { isBlockedApiWrite, isPreparedOfflineOnlineOnlyBlocked } from "~~/lib/offline/guard";
import { Requests } from "~~/lib/requests";
import { useOfflineMode } from "~/composables/use-offline-mode";

export type Observer = {
  handler: (r: Response, req?: RequestInit) => void;
};

export type RemoveObserver = () => void;

const observers: Record<string, Observer> = {};

export function defineObserver(key: string, observer: Observer): RemoveObserver {
  observers[key] = observer;

  return () => {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
    delete observers[key];
  };
}

function logger(r: Response) {
  console.log(`${r.status}   ${r.url}   ${r.statusText}`);
}

export function usePublicApi(): PublicApi {
  const requests = new Requests("", "", {});
  return new PublicApi(requests);
}

export function useUserApi(): UserClient {
  const authCtx = useAuthContext();
  const prefs = useViewPreferences();

  const headers: Record<string, string> = {};
  if (prefs?.value?.collectionId) {
    headers["X-Tenant"] = prefs.value.collectionId;
  }

  const requests = new Requests("", "", headers);
  requests.setRequestGuard(request => {
    if (!isBlockedApiWrite(request.method, request.url)) {
      return null;
    }
    const offline = useOfflineMode();
    if (!offline.isReadOnly.value && !isPreparedOfflineOnlineOnlyBlocked(offline.state.value)) {
      return null;
    }
    return new Response(JSON.stringify({ error: "Read-only offline mode", code: "offline_read_only" }), {
      status: 423,
      headers: { "Content-Type": "application/json" },
    });
  });
  requests.addResponseInterceptor(logger);
  requests.addResponseInterceptor(async r => {
    if (r.status === 401) {
      // An anonymous cold-start check is not a revoked open session. Leave
      // the silent-login suppression untouched so the login screen may still
      // make its one hosted attempt.
      if (!authCtx.isAuthorized() && !authCtx.user) {
        return;
      }
      console.error("unauthorized request, invalidating session");
      authCtx.invalidateSession();
      navigateTo("/");
    }

    if (r.status === 403) {
      try {
        const contentType = r.headers.get("Content-Type") ?? "";
        if (!contentType.startsWith("application/json")) {
          return;
        }

        const body = (await r.json().catch(() => null)) as { error?: string } | null;

        const consentUrl = personalDataConsentRedirect(body, r.headers.get("x-thingatlas-consent-url"));
        if (consentUrl) {
          console.log("personal-data consent required, leaving for the cabinet");
          window.location.assign(consentUrl);
          return;
        }

        if (body?.error === "user does not have access to the requested tenant") {
          console.log("user does not have access to the requested tenant");
          if (window.location.pathname == "/") {
            // do nothing
            console.log("at root path, ignoring collectionId to prevent infinite redirect loop");
          } else if (!prefs?.value?.collectionId) {
            console.log("no collectionId set, ignoring");
          } else {
            console.log("clearing collectionId");
            prefs.value.collectionId = null;
          }
        }
      } catch {
        // ignore parsing errors to avoid breaking the interceptor chain
        console.log("failed to parse 403 response body");
      }
    }
  });

  for (const [_, observer] of Object.entries(observers)) {
    requests.addResponseInterceptor(observer.handler);
  }

  return new UserClient(requests, authCtx.attachmentToken || "");
}
