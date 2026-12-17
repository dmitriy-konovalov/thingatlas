import { KNOWN_METRIKA_COOKIES, normalizeAnalyticsPath } from "./index";

interface MetrikaRuntimeState {
  loaded?: boolean;
  counterId?: number;
  revisionId?: string | null;
  paused?: boolean;
}

declare global {
  interface Window {
    ym?: (...args: unknown[]) => void;
    __thingatlasAnalytics?: MetrikaRuntimeState;
    __thingatlasAnalyticsConsent?: unknown;
  }
}

/** Whether the tag is currently initialized in this page. */
export function isYandexMetrikaLoaded(): boolean {
  return typeof window !== "undefined" && window.__thingatlasAnalytics?.loaded === true;
}

/**
 * Load tag.js and initialize the shared counter once, only in the browser.
 * The injected server script may already have done this, in which case this is
 * a no-op.
 */
export function ensureYandexMetrika(counterId: number, revisionId?: string, initialPath?: string): boolean {
  if (typeof window === "undefined" || typeof document === "undefined") {
    return false;
  }
  if (!Number.isSafeInteger(counterId) || counterId <= 0) {
    return false;
  }
  const state = (window.__thingatlasAnalytics ??= {});
  if (!window.ym) {
    const ym = (...args: unknown[]) => {
      const queue = (ym as unknown as { a?: unknown[][] }).a ?? [];
      queue.push(args);
      (ym as unknown as { a?: unknown[][] }).a = queue;
    };
    window.ym = ym;
  }
  if (!state.loaded) {
    const existing = document.querySelector<HTMLScriptElement>('script[src="https://mc.yandex.ru/metrika/tag.js"]');
    if (!existing) {
      const script = document.createElement("script");
      script.async = true;
      script.src = "https://mc.yandex.ru/metrika/tag.js";
      document.head.appendChild(script);
    }
    window.ym?.(counterId, "init", {
      defer: true,
      clickmap: true,
      trackLinks: true,
      accurateTrackBounce: true,
      webvisor: false,
    });
    window.ym?.(counterId, "hit", normalizeAnalyticsPath(initialPath ?? window.location.pathname));
    state.loaded = true;
    state.counterId = counterId;
    state.revisionId = revisionId ?? null;
    state.paused = false;
    document.documentElement.setAttribute("data-analytics", "loaded");
    document.documentElement.setAttribute("data-analytics-counter", String(counterId));
  }
  return true;
}

/** Send one SPA hit with a normalized path, without query or identifiers. */
export function sendYandexMetrikaHit(counterId: number, path: string): boolean {
  if (typeof window === "undefined") {
    return false;
  }
  const state = window.__thingatlasAnalytics;
  if (!state?.loaded || state.counterId !== counterId || state.paused) {
    return false;
  }
  window.ym?.(counterId, "hit", normalizeAnalyticsPath(path));
  return true;
}

/**
 * Deinitialize the counter while a sensitive SPA route is open, so automatic
 * link/map activity stops as well as manual hits.
 */
export function pauseYandexMetrika(): void {
  if (typeof window === "undefined" || !window.__thingatlasAnalytics) {
    return;
  }
  const state = window.__thingatlasAnalytics;
  if (state.loaded && state.counterId) {
    window.ym?.(state.counterId, "destruct");
  }
  state.loaded = false;
  state.paused = true;
}

/** Resume hits after returning to a non-sensitive SPA route. */
export function resumeYandexMetrika(): void {
  if (typeof window !== "undefined" && window.__thingatlasAnalytics) {
    window.__thingatlasAnalytics.paused = false;
  }
}

function expireCookie(name: string, domain?: string): void {
  document.cookie = `${name}=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT`;
  if (domain) {
    document.cookie = `${name}=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Domain=${domain}`;
  }
}

/**
 * Remove accessible Metrika cookies and storage keys in the browser. Cookies
 * on Yandex's own domains are not accessible to the site and remain outside
 * this cleanup.
 */
export function cleanupYandexMetrikaBrowser(cookieDomain?: string): void {
  if (typeof window === "undefined" || typeof document === "undefined") {
    return;
  }
  for (const storage of [window.localStorage, window.sessionStorage]) {
    try {
      if (!storage) {
        continue;
      }
      for (let index = storage.length - 1; index >= 0; index -= 1) {
        const key = storage.key(index);
        if (key && /^(_ym_|yandex_)/i.test(key)) {
          storage.removeItem(key);
        }
      }
    } catch {
      // Storage may be disabled; cookies are still cleared below.
    }
  }
  const names = new Set<string>(KNOWN_METRIKA_COOKIES);
  try {
    for (const part of document.cookie.split(";")) {
      const name = part.trim().split("=", 1)[0];
      if (name && /^_ym_/i.test(name)) {
        names.add(name);
      }
    }
  } catch {
    // Reading cookies may be disabled.
  }
  for (const name of names) {
    expireCookie(name);
    if (cookieDomain) {
      expireCookie(name, cookieDomain);
    }
  }
  if (window.__thingatlasAnalytics) {
    window.__thingatlasAnalytics.loaded = false;
    window.__thingatlasAnalytics.paused = true;
  }
  document.documentElement.setAttribute("data-analytics", "off");
}
