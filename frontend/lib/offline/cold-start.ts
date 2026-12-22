/**
 * Cold offline start needs an active service worker with the precached SPA
 * shell. IndexedDB copies alone can only be read while the app process is
 * still running; after a force-quit the browser must be able to serve the
 * shell without a network. This module reports whether that precondition is
 * satisfied so the offline settings screen can warn before the user leaves.
 */
export type OfflineColdStartState = "ready" | "pending" | "shell_missing" | "unsupported" | "insecure_context";

export interface OfflineColdStartReadiness {
  state: OfflineColdStartState;
  cachedEntries: number;
}

export interface OfflineColdStartServiceWorkerRegistration {
  active?: { state?: string } | null;
}

export interface OfflineColdStartServiceWorkerContainer {
  getRegistration(): Promise<OfflineColdStartServiceWorkerRegistration | undefined>;
}

export interface OfflineColdStartCache {
  keys(): Promise<Array<{ url: string }>>;
}

export interface OfflineColdStartCacheStorage {
  keys(): Promise<string[]>;
  open(name: string): Promise<OfflineColdStartCache>;
}

export interface OfflineColdStartEnvironment {
  isSecureContext?: boolean;
  serviceWorker?: OfflineColdStartServiceWorkerContainer | null;
  caches?: OfflineColdStartCacheStorage | null;
}

function browserEnvironment(): OfflineColdStartEnvironment {
  return {
    isSecureContext: typeof window !== "undefined" ? window.isSecureContext : undefined,
    serviceWorker:
      typeof navigator !== "undefined" && "serviceWorker" in navigator
        ? (navigator.serviceWorker as unknown as OfflineColdStartServiceWorkerContainer)
        : null,
    caches: typeof caches !== "undefined" ? (caches as unknown as OfflineColdStartCacheStorage) : null,
  };
}

function isShellRequest(url: string): boolean {
  try {
    return new URL(url).pathname === "/";
  } catch {
    return false;
  }
}

export async function checkOfflineColdStartReadiness(
  environment: OfflineColdStartEnvironment = browserEnvironment()
): Promise<OfflineColdStartReadiness> {
  if (environment.isSecureContext === false) {
    return { state: "insecure_context", cachedEntries: 0 };
  }
  if (!environment.serviceWorker) {
    return { state: "unsupported", cachedEntries: 0 };
  }

  let registration: OfflineColdStartServiceWorkerRegistration | undefined;
  try {
    registration = await environment.serviceWorker.getRegistration();
  } catch {
    return { state: "pending", cachedEntries: 0 };
  }
  if (!registration?.active || registration.active.state !== "activated") {
    return { state: "pending", cachedEntries: 0 };
  }
  if (!environment.caches) {
    return { state: "shell_missing", cachedEntries: 0 };
  }

  try {
    const cacheNames = (await environment.caches.keys()).filter(name => name.startsWith("workbox-precache"));
    let cachedEntries = 0;
    let hasShell = false;
    for (const name of cacheNames) {
      const cache = await environment.caches.open(name);
      const requests = await cache.keys();
      cachedEntries += requests.length;
      if (requests.some(request => isShellRequest(request.url))) {
        hasShell = true;
      }
    }
    return hasShell ? { state: "ready", cachedEntries } : { state: "shell_missing", cachedEntries };
  } catch {
    return { state: "shell_missing", cachedEntries: 0 };
  }
}
