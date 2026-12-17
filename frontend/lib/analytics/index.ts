/**
 * Browser-safe contract of the shared visitor analytics consent. The hosted
 * core only verifies the landing's signed cookie and revision; this module
 * holds the client-side texts/links, route normalization and fail-closed state
 * parsing used by the Nuxt interface.
 */

export type AnalyticsConsentDecision = "granted" | "declined";
export type AnalyticsConsentStateKind = "unconfigured" | "unavailable" | "undecided" | "granted" | "declined";
export type AnalyticsConsentNotice = "saved" | "changed" | "unavailable" | "writeFailed" | "invalid";

export const ANALYTICS_NOTICE_KEYS: readonly AnalyticsConsentNotice[] = [
  "saved",
  "changed",
  "unavailable",
  "writeFailed",
  "invalid",
];

export const ANALYTICS_CONSENT_COOKIE = "analytics-consent";
export const ANALYTICS_CONSENT_COOKIE_SECURE_PREFIX = "__Secure-";
export const ANALYTICS_CONSENT_COOKIE_SECRET_MIN = 32;
export const ANALYTICS_COUNTER_PATTERN = /^[1-9][0-9]*$/;
export const ANALYTICS_COOKIE_DOMAIN_PATTERN = /^\.?[a-z0-9-]+(?:\.[a-z0-9-]+)*$/i;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export interface AnalyticsConsentRevision {
  revisionId: string;
  revision: number;
  publishedAt: string;
  legalRevisionPath: string;
}

export interface AnalyticsShellState {
  kind: AnalyticsConsentStateKind;
  revision?: AnalyticsConsentRevision | null;
  returnTo?: string;
  landingUrl?: string;
  cookieDomain?: string;
  cleanup: boolean;
  counterId?: number | null;
  sensitive: boolean;
  granted: boolean;
  pagePath?: string;
}

export function isAnalyticsIdentifier(value: unknown): value is string {
  return typeof value === "string" && UUID.test(value);
}

export function isAnalyticsDecision(value: unknown): value is AnalyticsConsentDecision {
  return value === "granted" || value === "declined";
}

export function parseAnalyticsCounterId(value: unknown): number | null {
  if (typeof value === "number") {
    return Number.isSafeInteger(value) && value > 0 ? value : null;
  }
  if (typeof value !== "string" || !ANALYTICS_COUNTER_PATTERN.test(value)) {
    return null;
  }
  const parsed = Number(value);
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : null;
}

export function normalizeAnalyticsLandingUrl(value: unknown): string | null {
  if (typeof value !== "string" || value.trim().length === 0) {
    return null;
  }
  try {
    const url = new URL(value.trim());
    return url.protocol === "http:" || url.protocol === "https:" ? url.origin : null;
  } catch {
    return null;
  }
}

export function normalizeAnalyticsCookieDomain(cookieDomain: string | undefined): string | null {
  if (!cookieDomain) {
    return null;
  }
  const value = cookieDomain.trim();
  if (value.length === 0 || value.length > 253 || !ANALYTICS_COOKIE_DOMAIN_PATTERN.test(value)) {
    return null;
  }
  return value;
}

export function analyticsConsentActionPath(): string {
  return "/analytics/consent";
}

export function analyticsSettingsPath(): string {
  return "/analytics/";
}

export function analyticsConsentActionUrl(landingUrl: string): string {
  return new URL(analyticsConsentActionPath(), `${landingUrl.replace(/\/+$/, "")}/`).toString();
}

export function analyticsSettingsUrl(landingUrl: string, returnTo?: string): string {
  const url = new URL(analyticsSettingsPath(), `${landingUrl.replace(/\/+$/, "")}/`);
  if (returnTo) {
    url.searchParams.set("returnTo", returnTo);
  }
  return url.toString();
}

export function analyticsLegalRevisionUrl(landingUrl: string, legalRevisionPath: string): string {
  return new URL(legalRevisionPath, `${landingUrl.replace(/\/+$/, "")}/`).toString();
}

/** The current page URL without the `analytics` notice parameter. */
export function analyticsReturnToFromUrl(url: URL, origin?: string): string {
  const copy = new URL(url.toString());
  copy.searchParams.delete("analytics");
  const search = copy.searchParams.toString();
  const path = `${copy.pathname}${search ? `?${search}` : ""}`;
  return origin ? `${origin}${path}` : path;
}

export function analyticsNoticeFor(value: unknown): AnalyticsConsentNotice | null {
  return typeof value === "string" && (ANALYTICS_NOTICE_KEYS as readonly string[]).includes(value)
    ? (value as AnalyticsConsentNotice)
    : null;
}

function parseRevision(value: unknown): AnalyticsConsentRevision | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return null;
  }
  const record = value as Record<string, unknown>;
  const revisionId = record.revisionId;
  const revision = record.revision;
  const publishedAt = record.publishedAt;
  const legalRevisionPath = record.legalRevisionPath;
  if (
    !isAnalyticsIdentifier(revisionId) ||
    typeof revision !== "number" ||
    !Number.isSafeInteger(revision) ||
    revision < 1 ||
    typeof publishedAt !== "string" ||
    Number.isNaN(Date.parse(publishedAt)) ||
    typeof legalRevisionPath !== "string" ||
    !legalRevisionPath.startsWith("/legal/") ||
    legalRevisionPath.startsWith("//") ||
    legalRevisionPath.includes("\\") ||
    legalRevisionPath.length > 2048
  ) {
    return null;
  }
  return { revisionId, revision, publishedAt, legalRevisionPath };
}

/**
 * Read the server-injected SPA shell state. Anything malformed or missing is
 * treated as analytics unavailable, so the interface fails closed.
 */
export function parseAnalyticsShellState(value: unknown): AnalyticsShellState | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return null;
  }
  const record = value as Record<string, unknown>;
  const kind = record.kind;
  if (
    kind !== "unconfigured" &&
    kind !== "unavailable" &&
    kind !== "undecided" &&
    kind !== "granted" &&
    kind !== "declined"
  ) {
    return null;
  }
  const needsRevision = kind === "undecided" || kind === "granted" || kind === "declined";
  const revision = needsRevision ? parseRevision(record.revision) : null;
  if (needsRevision && !revision) {
    return null;
  }
  const landingUrl = normalizeAnalyticsLandingUrl(record.landingUrl) ?? undefined;
  const cookieDomain = normalizeAnalyticsCookieDomain(
    typeof record.cookieDomain === "string" ? record.cookieDomain : undefined
  );
  const counterId = parseAnalyticsCounterId(record.counterId);
  return {
    kind,
    revision,
    returnTo: typeof record.returnTo === "string" ? record.returnTo : undefined,
    landingUrl,
    cookieDomain: cookieDomain ?? undefined,
    cleanup: record.cleanup === true,
    counterId,
    sensitive: record.sensitive === true,
    granted: record.granted === true,
    pagePath: typeof record.pagePath === "string" ? record.pagePath : undefined,
  };
}

/**
 * Normalize the path sent to the analytics provider. Query, hash, emails and
 * dynamic identifiers are removed before the hit leaves the page.
 */
export function normalizeAnalyticsPath(value: string): string {
  let pathname: string;
  try {
    if (/^https?:\/\//i.test(value)) {
      pathname = new URL(value).pathname;
    } else {
      pathname = value.split(/[?#]/, 1)[0] ?? "/";
    }
  } catch {
    pathname = "/";
  }
  if (pathname === "") {
    pathname = "/";
  }
  if (!pathname.startsWith("/")) {
    pathname = `/${pathname}`;
  }
  const segments = pathname.split("/").map(segment => {
    if (segment === "") {
      return segment;
    }
    let decoded: string;
    try {
      decoded = decodeURIComponent(segment);
    } catch {
      decoded = segment;
    }
    if (decoded.includes("@")) {
      return ":email";
    }
    if (UUID.test(decoded) || /^\d+$/.test(decoded) || /^[0-9a-f]{16,}$/i.test(decoded)) {
      return ":id";
    }
    return stripControlCharacters(decoded);
  });
  return segments.join("/") || "/";
}

function stripControlCharacters(value: string): string {
  return [...value]
    .filter(char => {
      const code = char.charCodeAt(0);
      return code >= 0x20 && code !== 0x7f;
    })
    .join("");
}

function isWithinPath(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

// Fixed in code and covered by tests; keep in sync with the Go sensitive
// route list in backend/internal/sys/analyticsconsent/scripts.go.
const CORE_SENSITIVE_EXACT_PATHS = ["/"] as const;
const CORE_SENSITIVE_ANALYTICS_PATHS = [
  "/forgot-password",
  "/reset-password",
  "/consent",
  "/personal-data-consent",
  "/profile",
  "/collection/members",
  "/collection/invites",
  "/auth",
  "/api",
  "/ws",
  "/swagger",
  "/maintenance",
  "/healthz",
  "/readyz",
] as const;

/** Sensitive hosted core routes never load the tag and never send hits. */
export function isAnalyticsPathSensitive(pathname: string): boolean {
  const clean = normalizeAnalyticsPath(pathname);
  if ((CORE_SENSITIVE_EXACT_PATHS as readonly string[]).includes(clean)) {
    return true;
  }
  return CORE_SENSITIVE_ANALYTICS_PATHS.some(prefix => isWithinPath(clean, prefix));
}

/** Invitation and preparation continuation markers are sensitive on any page
 * with the same query structure as the Go handler's check. */
export function hasSensitiveAnalyticsQuery(query: Record<string, unknown>): boolean {
  return ["token", "preparation", "invitation"].some(key => {
    const value = query[key];
    return (
      (typeof value === "string" && value !== "") ||
      (Array.isArray(value) && value.some(item => typeof item === "string" && item !== ""))
    );
  });
}

/** Accessible Metrika cookies the core removes when no current grant exists. */
export const KNOWN_METRIKA_COOKIES = [
  "_ym_uid",
  "_ym_d",
  "_ym_isad",
  "_ym_visorc",
  "_ym_hostIndex",
  "_ym_metrika_enabled",
  "_ym_retryReqs",
] as const;
