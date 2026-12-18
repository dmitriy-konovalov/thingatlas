import { BaseAPI, route } from "../base";
import type {
  APIKeyCreate,
  APIKeyCreatedOut,
  APIKeyOut,
  AppKeyCreatePayload,
  AppKeyCreatedOut,
  AppKeyOut,
  ChangePassword,
  CommercialUsageSummary,
  UserOut,
} from "../types/data-contracts";
import type { Result } from "../types/non-generated";

export class UserApi extends BaseAPI {
  public self() {
    return this.http.get<Result<UserOut>>({ url: route("/users/self") });
  }

  /** Ends the local session. A hosted session also returns an end-session
   * URL the browser must follow to end the provider's SSO session; an empty
   * value means SSO logout is unavailable and must not be reported. */
  public logout() {
    return this.http.post<object, { endSessionUrl?: string }>({
      url: route("/users/logout"),
    });
  }

  /** Revokes every session token for the current user across all devices,
   * including this one. Use to invalidate a session that may have been leaked. */
  public logoutAll() {
    return this.http.post<object, void>({ url: route("/users/logout/all") });
  }

  public delete() {
    return this.http.delete<void>({ url: route("/users/self") });
  }

  /** Owner-wide commercial usage for the hosted profile. The summary is not
   * tied to the selected collection and is available without one. */
  public commercialUsage() {
    return this.http.get<Result<CommercialUsageSummary>>({
      url: route("/users/self/commercial-usage"),
    });
  }

  public changePassword(current: string, newPassword: string) {
    return this.http.put<ChangePassword, void>({
      url: route("/users/self/change-password"),
      body: {
        current,
        new: newPassword,
      },
    });
  }

  public getSettings() {
    return this.http.get<Result<Record<string, unknown>>>({
      url: route("/users/self/settings"),
    });
  }

  public setSettings(settings: Record<string, unknown>) {
    return this.http.put<Record<string, unknown>, Result<Record<string, unknown>>>({
      url: route("/users/self/settings"),
      body: settings,
    });
  }

  public listApiKeys() {
    return this.http.get<APIKeyOut[]>({ url: route("/users/self/api-keys") });
  }

  public createApiKey(body: APIKeyCreate) {
    return this.http.post<APIKeyCreate, APIKeyCreatedOut>({
      url: route("/users/self/api-keys"),
      body,
    });
  }

  public deleteApiKey(id: string) {
    return this.http.delete<void>({ url: route(`/users/self/api-keys/${id}`) });
  }

  /** Hosted App keys are managed by the interactive hosted session only. */
  public listAppKeys() {
    return this.http.get<AppKeyOut[]>({ url: route("/users/self/app-keys") });
  }

  public createAppKey(body: AppKeyCreatePayload) {
    return this.http.post<AppKeyCreatePayload, AppKeyCreatedOut>({
      url: route("/users/self/app-keys"),
      body,
    });
  }

  public deleteAppKey(id: string) {
    return this.http.delete<void>({ url: route(`/users/self/app-keys/${id}`) });
  }
}
