// The hosted core tries at most one silent OIDC sign-in per browser tab.
// An explicit sign-out, an unauthorized response or a failed silent attempt
// suppresses the next automatic attempt so the login screen never redirects
// in a loop.
const suppressionKey = "hb.auth.silent_login_suppressed";

function sessionStorageOrNull(): Storage | null {
  if (!import.meta.client) {
    return null;
  }

  try {
    return window.sessionStorage;
  } catch {
    // Storage can be unavailable when the browser blocks it.
    return null;
  }
}

export function silentLoginSuppressed(): boolean {
  try {
    return sessionStorageOrNull()?.getItem(suppressionKey) === "true";
  } catch {
    return false;
  }
}

export function suppressSilentLogin(): void {
  try {
    sessionStorageOrNull()?.setItem(suppressionKey, "true");
  } catch {
    // A blocked storage area must not break sign-out.
  }
}

export function resetSilentLoginSuppression(): void {
  try {
    sessionStorageOrNull()?.removeItem(suppressionKey);
  } catch {
    // A blocked storage area must not break sign-in.
  }
}
