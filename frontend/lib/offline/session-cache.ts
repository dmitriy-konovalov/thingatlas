import type { UserOut } from "../api/types/data-contracts";
import { OfflineStore } from "./store";

const SESSION_CACHE_KEY = "homebox/offline/session";

interface LocalStorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

interface CachedSession {
  instanceId: string;
  user: UserOut;
}

/** Stable deployment identifier used by the offline store keys. */
export function offlineInstanceId(): string {
  if (typeof window !== "undefined" && window.location?.origin) {
    return window.location.origin;
  }
  return "thingatlas";
}

function browserStorage(): LocalStorageLike | null {
  try {
    if (typeof localStorage === "undefined") {
      return null;
    }
    return localStorage;
  } catch {
    return null;
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function makeUser(id: string, value: Record<string, unknown> = {}): UserOut {
  return {
    id,
    name: typeof value.name === "string" ? value.name : "",
    email: typeof value.email === "string" ? value.email : "",
    defaultGroupId: typeof value.defaultGroupId === "string" ? value.defaultGroupId : "",
    groupIds: Array.isArray(value.groupIds)
      ? value.groupIds.filter((entry): entry is string => typeof entry === "string")
      : [],
    isSuperuser: value.isSuperuser === true,
    oidcIssuer: typeof value.oidcIssuer === "string" ? value.oidcIssuer : "",
    oidcSubject: typeof value.oidcSubject === "string" ? value.oidcSubject : "",
  };
}

function sanitizeUser(value: unknown): UserOut | null {
  if (!isRecord(value)) {
    return null;
  }
  const id = typeof value.id === "string" ? value.id : "";
  if (!id.trim()) {
    return null;
  }
  return makeUser(id, value);
}

export function storeCachedUser(
  instanceId: string,
  user: UserOut,
  storage: LocalStorageLike | null = browserStorage()
): void {
  const safe = sanitizeUser(user);
  if (!safe || !storage) {
    return;
  }
  try {
    storage.setItem(SESSION_CACHE_KEY, JSON.stringify({ instanceId, user: safe } satisfies CachedSession));
  } catch {
    // Local storage may be unavailable or full; cold start falls back to IndexedDB.
  }
}

export function readCachedUser(
  instanceId: string,
  storage: LocalStorageLike | null = browserStorage()
): UserOut | null {
  if (!storage) {
    return null;
  }
  try {
    const raw = storage.getItem(SESSION_CACHE_KEY);
    if (!raw) {
      return null;
    }
    const parsed: unknown = JSON.parse(raw);
    if (!isRecord(parsed) || parsed.instanceId !== instanceId) {
      return null;
    }
    return sanitizeUser(parsed.user);
  } catch {
    return null;
  }
}

export function clearCachedUser(storage: LocalStorageLike | null = browserStorage()): void {
  if (!storage) {
    return;
  }
  try {
    storage.removeItem(SESSION_CACHE_KEY);
  } catch {
    // Ignore unavailable storage.
  }
}

/** Cold-start fallback when the identity cache is missing but a copy exists. */
export async function readActiveOfflinePrincipal(instanceId: string): Promise<string | null> {
  if (typeof indexedDB === "undefined") {
    return null;
  }
  let store: OfflineStore | null = null;
  try {
    store = await OfflineStore.open();
    return await store.getActivePrincipal(instanceId);
  } catch {
    return null;
  } finally {
    store?.close();
  }
}

export function syntheticCachedUser(principalId: string): UserOut {
  return makeUser(principalId);
}
