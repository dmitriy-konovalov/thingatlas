/**
 * Owner invitations are delivered as a URL fragment, never as a query string
 * or path segment. Keeping the credential in the fragment means it is not sent
 * to the server, reverse-proxy logs, or Referer headers. The only place the raw
 * token is persisted client-side is sessionStorage, and it is removed as soon
 * as the invitation is consumed.
 */
export const OWNER_INVITATION_HASH_KEY = "owner-invitation";
export const OWNER_INVITATION_STORAGE_KEY = "hb.owner-invitation";

const OWNER_TOKEN_RE = /^owner_[A-Z2-7]{26}$/;

export function isOwnerInvitationToken(value: string | null | undefined): boolean {
  return typeof value === "string" && OWNER_TOKEN_RE.test(value);
}

function decodeHashValue(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

export function readOwnerInvitationTokenFromHash(
  hash = typeof window === "undefined" ? "" : window.location.hash
): string | null {
  if (!hash) return null;

  const normalized = hash.startsWith("#") ? hash.slice(1) : hash;
  const separator = normalized.indexOf("=");
  if (separator === -1) return null;

  const key = normalized.slice(0, separator);
  if (key !== OWNER_INVITATION_HASH_KEY) return null;

  const token = decodeHashValue(normalized.slice(separator + 1));
  return isOwnerInvitationToken(token) ? token : null;
}

/** Remove the owner token from the address bar without a navigation. */
export function clearOwnerInvitationHash(): void {
  if (typeof window === "undefined") return;

  const url = new URL(window.location.href);
  if (!url.hash) return;

  url.hash = "";
  window.history.replaceState(window.history.state, "", url.toString());
}

export function storeOwnerInvitationToken(token: string): void {
  if (!isOwnerInvitationToken(token) || typeof window === "undefined") return;

  try {
    window.sessionStorage.setItem(OWNER_INVITATION_STORAGE_KEY, token);
  } catch {
    // sessionStorage can be unavailable (private mode / blocked storage). The
    // hash remains the fallback while the user is on this page.
  }
}

export function getStoredOwnerInvitationToken(): string | null {
  if (typeof window === "undefined") return null;

  try {
    const token = window.sessionStorage.getItem(OWNER_INVITATION_STORAGE_KEY);
    return isOwnerInvitationToken(token) ? token : null;
  } catch {
    return null;
  }
}

export function clearStoredOwnerInvitationToken(): void {
  if (typeof window === "undefined") return;

  try {
    window.sessionStorage.removeItem(OWNER_INVITATION_STORAGE_KEY);
  } catch {
    // Nothing to clean up when storage is unavailable.
  }
}

/** Build the authenticated hand-off URL. The token stays in the fragment. */
export function ownerInvitationHomePath(token: string): string {
  return `/home#${OWNER_INVITATION_HASH_KEY}=${encodeURIComponent(token)}`;
}
