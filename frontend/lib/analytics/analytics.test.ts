import { describe, expect, test } from "vitest";
import {
  ANALYTICS_NOTICE_KEYS,
  analyticsConsentActionUrl,
  analyticsLegalRevisionUrl,
  analyticsNoticeFor,
  analyticsReturnToFromUrl,
  analyticsSettingsUrl,
  hasSensitiveAnalyticsQuery,
  isAnalyticsPathSensitive,
  normalizeAnalyticsCookieDomain,
  normalizeAnalyticsPath,
  parseAnalyticsCounterId,
  parseAnalyticsShellState,
} from "./index";

const revisionId = "11111111-1111-4111-8111-111111111111";
const revision = {
  revisionId,
  revision: 3,
  publishedAt: "2027-01-01T00:00:00.000Z",
  legalRevisionPath: `/legal/analytics-consent/${revisionId}/`,
};

describe("hosted analytics shell state", () => {
  test("parses the server-injected state and fails closed on malformed values", () => {
    const state = parseAnalyticsShellState({
      kind: "undecided",
      revision,
      returnTo: "https://core.example.test/home?plan=pro",
      landingUrl: "https://landing.example.test/",
      cookieDomain: ".thingatlas.example",
      cleanup: true,
      sensitive: false,
      granted: false,
      pagePath: "/home",
    });
    expect(state).toEqual({
      kind: "undecided",
      revision,
      returnTo: "https://core.example.test/home?plan=pro",
      landingUrl: "https://landing.example.test",
      cookieDomain: ".thingatlas.example",
      cleanup: true,
      counterId: null,
      sensitive: false,
      granted: false,
      pagePath: "/home",
    });

    for (const invalid of [
      null,
      "granted",
      {},
      { kind: "unknown" },
      { kind: "granted" },
      { kind: "undecided", revision: { ...revision, revisionId: "bad" } },
      {
        kind: "undecided",
        revision: { ...revision, legalRevisionPath: "https://evil.example/" },
      },
    ]) {
      expect(parseAnalyticsShellState(invalid), JSON.stringify(invalid)).toBeNull();
    }

    expect(
      parseAnalyticsShellState({
        kind: "granted",
        revision,
        landingUrl: "not a url",
        cookieDomain: "bad domain",
        counterId: 12345678,
        granted: true,
        sensitive: false,
        cleanup: false,
      })
    ).toMatchObject({
      kind: "granted",
      counterId: 12345678,
      landingUrl: undefined,
      cookieDomain: undefined,
      granted: true,
    });
  });

  test("keeps the counter off when the shell state has none", () => {
    const state = parseAnalyticsShellState({
      kind: "unconfigured",
      landingUrl: "https://landing.example.test",
    });
    expect(state?.counterId).toBeNull();
    expect(state?.granted).toBe(false);
  });
});

describe("hosted analytics links and notices", () => {
  test("builds the central action, settings and exact revision links", () => {
    expect(analyticsConsentActionUrl("https://landing.example.test")).toBe(
      "https://landing.example.test/analytics/consent"
    );
    expect(analyticsSettingsUrl("https://landing.example.test", "https://core.example.test/home?plan=pro")).toBe(
      "https://landing.example.test/analytics/?returnTo=https%3A%2F%2Fcore.example.test%2Fhome%3Fplan%3Dpro"
    );
    expect(analyticsLegalRevisionUrl("https://landing.example.test", revision.legalRevisionPath)).toBe(
      `https://landing.example.test/legal/analytics-consent/${revisionId}/`
    );
  });

  test("removes only the analytics notice parameter from returnTo", () => {
    const url = new URL("https://core.example.test/home?plan=pro&analytics=saved#section");
    expect(analyticsReturnToFromUrl(url, url.origin)).toBe("https://core.example.test/home?plan=pro");
    expect(analyticsReturnToFromUrl(url)).toBe("/home?plan=pro");
  });

  test("recognizes the shared notice values and keys", () => {
    expect(ANALYTICS_NOTICE_KEYS).toEqual(["saved", "changed", "unavailable", "writeFailed", "invalid"]);
    for (const key of ANALYTICS_NOTICE_KEYS) {
      expect(analyticsNoticeFor(key)).toBe(key);
    }
    expect(analyticsNoticeFor("other")).toBeNull();
    expect(analyticsNoticeFor(["saved"])).toBeNull();
  });

  test("normalizes counters, domains and analytics paths", () => {
    expect(parseAnalyticsCounterId("99999999")).toBe(99999999);
    expect(parseAnalyticsCounterId("0")).toBeNull();
    expect(parseAnalyticsCounterId("not-a-counter")).toBeNull();
    expect(normalizeAnalyticsCookieDomain(".thingatlas.ru")).toBe(".thingatlas.ru");
    expect(normalizeAnalyticsCookieDomain("bad domain")).toBeNull();
    expect(
      normalizeAnalyticsPath("/collections/5b7d2e01-7a0b-4f38-a3a4-8b6cbf2e5e91/items/42?email=a@b.test#top")
    ).toBe("/collections/:id/items/:id");
    expect(normalizeAnalyticsPath("https://core.example.test/checkout?x=1")).toBe("/checkout");
    expect(normalizeAnalyticsPath("/")).toBe("/");
    expect(normalizeAnalyticsPath("/users/person%40example.test/")).toBe("/users/:email/");
  });
});

describe("sensitive hosted core routes", () => {
  test("keeps sign-in, consent, sharing, account deletion and service routes sensitive", () => {
    for (const path of [
      "/",
      "/forgot-password",
      "/reset-password",
      "/profile",
      "/profile/security",
      "/collection/members",
      "/collection/invites/abc",
      "/consent/personal-data",
      "/personal-data-consent",
      "/api/v1/users/login/oidc",
      "/api/v1/groups/invitations/continue",
      "/swagger/index.html",
      "/ws/events",
      "/maintenance",
      "/healthz",
      "/readyz",
    ]) {
      expect(isAnalyticsPathSensitive(path), path).toBe(true);
    }
  });

  test("allows ordinary inventory routes", () => {
    for (const path of [
      "/home",
      "/items",
      "/item/11111111-1111-4111-8111-111111111111",
      "/locations",
      "/tags",
      "/search",
      "/templates",
      "/collection/tools",
      "/collection/settings",
    ]) {
      expect(isAnalyticsPathSensitive(path), path).toBe(false);
    }
  });

  test("treats invitation and preparation continuation queries as sensitive", () => {
    for (const query of [
      { token: "invite-secret" },
      { preparation: "prepared-id" },
      { invitation: "invitation-id" },
      { token: ["a", "b"] },
    ]) {
      expect(hasSensitiveAnalyticsQuery(query), JSON.stringify(query)).toBe(true);
    }
    for (const query of [{}, { token: "" }, { plan: "pro" }, { analytics: "saved" }]) {
      expect(hasSensitiveAnalyticsQuery(query), JSON.stringify(query)).toBe(false);
    }
  });
});
