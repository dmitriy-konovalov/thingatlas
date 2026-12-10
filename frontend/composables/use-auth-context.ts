import type { CookieRef } from "nuxt/app";
import type { PublicApi } from "~~/lib/api/public";
import type { UserOut } from "~~/lib/api/types/data-contracts";
import type { UserClient } from "~~/lib/api/user";
import { resetSilentLoginSuppression, suppressSilentLogin } from "~/composables/use-silent-login";

export interface IAuthContext {
  get token(): boolean | null;
  get attachmentToken(): string | null;

  /**
   * The current user object for the session. This is undefined if the session is not authorized.
   */
  user?: UserOut;

  /**
   * Returns true if the session is authorized.
   */
  isAuthorized(): boolean;

  /**
   * Invalidates the session by removing the token and the expiresAt.
   */
  invalidateSession(): void;

  /**
   * Logs out the user and calls the invalidateSession method.
   */
  logout(api: UserClient): ReturnType<UserClient["user"]["logout"]>;

  /**
   * Logs in the user and sets the authorization context via cookies
   */
  login(api: PublicApi, email: string, password: string, stayLoggedIn: boolean): ReturnType<PublicApi["login"]>;
}

class AuthContext implements IAuthContext {
  private static _instance?: AuthContext;

  private static readonly cookieTokenKey = "hb.auth.session";
  private static readonly cookieAttachmentTokenKey = "hb.auth.attachment_token";

  user?: UserOut;
  private _token: CookieRef<string | null>;
  private _attachmentToken: CookieRef<string | null>;
  // The login response sets the session cookie on the server. Some browsers
  // do not expose it to script before the next navigation, so remember the
  // just-established session for the immediate route change too.
  private _sessionActive = false;

  get token() {
    // @ts-expect-error sometimes it's a boolean I guess?
    return this._sessionActive || this._token.value === "true" || this._token.value === true;
  }

  get attachmentToken() {
    return this._attachmentToken.value;
  }

  private constructor(token: string, attachmentToken: string) {
    this._token = useCookie(token);
    this._attachmentToken = useCookie(attachmentToken);
  }

  static get instance() {
    if (!this._instance) {
      this._instance = new AuthContext(AuthContext.cookieTokenKey, AuthContext.cookieAttachmentTokenKey);
    }

    return this._instance;
  }

  isExpired() {
    return !this.token;
  }

  isAuthorized() {
    console.debug("isAuthorized", this.token);
    return this.token;
  }

  invalidateSession() {
    this.user = undefined;
    this._sessionActive = false;

    // A session that ended explicitly or through an unauthorized response
    // must not be replaced by a silent OIDC attempt.
    suppressSilentLogin();

    // Delete the cookies
    this._token.value = null;
    this._attachmentToken.value = null;
    console.log("Session invalidated");
  }

  async login(api: PublicApi, email: string, password: string, stayLoggedIn: boolean) {
    const r = await api.login(email, password, stayLoggedIn);

    if (!r.error) {
      resetSilentLoginSuppression();
      this._sessionActive = true;
      const expiresAt = new Date(r.data.expiresAt);
      this._token = useCookie(AuthContext.cookieTokenKey);
      this._attachmentToken = useCookie(AuthContext.cookieAttachmentTokenKey, {
        expires: expiresAt,
      });
      this._attachmentToken.value = r.data.attachmentToken;

      // Some browsers expose the response cookies to script only after a
      // short delay. Wait for the readable session flag so the first
      // authenticated request already carries the HttpOnly token.
      if (import.meta.client) {
        const deadline = Date.now() + 500;
        while (Date.now() < deadline && !document.cookie.includes(`${AuthContext.cookieTokenKey}=`)) {
          await new Promise(resolve => setTimeout(resolve, 20));
        }
      }
    }

    return r;
  }

  async logout(api: UserClient) {
    const r = await api.user.logout();

    if (!r.error) {
      this.invalidateSession();
      // The provider's browser session can only be ended by the browser, so
      // follow the RP-initiated logout address after the local session ends.
      if (r.data?.endSessionUrl && typeof window !== "undefined") {
        window.location.assign(r.data.endSessionUrl);
      }
    }

    return r;
  }
}

export function useAuthContext(): IAuthContext {
  return AuthContext.instance;
}
