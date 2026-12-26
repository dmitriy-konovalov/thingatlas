import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";

const landingUrl = "https://landing.example.test";
const ownCollectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const revisionId = "11111111-1111-4111-8111-111111111111";
const revision = {
  revisionId,
  revision: 3,
  publishedAt: "2027-01-01T00:00:00.000Z",
  legalRevisionPath: `/legal/analytics-consent/${revisionId}/`,
};
const sensitivePaths = [
  "/",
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
];

test.use({ serviceWorkers: "block" });

type ShellMode = "hosted" | "incomplete" | "standalone";

async function mockHostedApi(page: Page, cloud = true) {
  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud,
          allowRegistration: false,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
          cabinet: cloud
            ? {
                homeUrl: "https://cabinet.example.test/account",
                passwordUrl: "https://cabinet.example.test/account/password",
              }
            : undefined,
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: false, allowLocal: !cloud, autoRedirect: false },
          title: "ThingAtlas",
          versions: [],
        },
      });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({
        json: {
          item: {
            id: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10",
            name: "Owner",
            email: "owner@example.test",
            defaultGroupId: ownCollectionId,
          },
        },
      });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru", collectionId: ownCollectionId } } });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [{ id: ownCollectionId, name: "Моя коллекция", role: "owner", commercialStatus: "active" }],
      });
      return;
    }
    if (path === "/api/v1/groups") {
      await route.fulfill({
        json: { id: ownCollectionId, name: "Моя коллекция", role: "owner", commercialStatus: "active" },
      });
      return;
    }
    if (path === "/api/v1/users/self/commercial-usage") {
      await route.fulfill({
        json: {
          item: {
            limitsActive: true,
            collectionPlaces: { used: 1, limit: 2 },
            items: { used: 0, limit: 100 },
            attachmentBytes: { used: 0, limit: 1048576 },
          },
        },
      });
      return;
    }
    if (path === "/api/v1/entities/tree" || path === "/api/v1/locations/tree") {
      await route.fulfill({ json: [] });
      return;
    }
    if (path.startsWith("/api/v1/entities")) {
      await route.fulfill({ json: { items: [], total: 0 } });
      return;
    }
    await route.fulfill({ json: [] });
  });
}

async function installShellState(context: BrowserContext, mode: ShellMode) {
  await context.addInitScript(
    ({ mode, landingUrl, revision, sensitivePaths }) => {
      const preferences = JSON.parse(localStorage.getItem("homebox/preferences/location") || "{}") as Record<
        string,
        unknown
      >;
      localStorage.setItem("homebox/preferences/location", JSON.stringify({ ...preferences, language: "ru" }));

      if (mode === "standalone") {
        return;
      }
      if (mode === "incomplete") {
        window.__thingatlasAnalyticsConsent = {
          kind: "unconfigured",
          landingUrl,
          returnTo: `${location.origin}${location.pathname}`,
          cleanup: false,
          sensitive: false,
          granted: false,
          pagePath: location.pathname,
        };
        return;
      }

      const choice = document.cookie
        .split("; ")
        .find(part => part.startsWith("test-analytics-choice="))
        ?.split("=")[1];
      const kind = choice === "declined" ? "declined" : choice === "granted" ? "granted" : "undecided";
      const sensitive = sensitivePaths.some(
        (prefix: string) => location.pathname === prefix || location.pathname.startsWith(`${prefix}/`)
      );
      window.__thingatlasAnalyticsConsent = {
        kind,
        revision,
        returnTo: `${location.origin}${location.pathname}${location.search}`,
        landingUrl,
        cleanup: kind !== "granted",
        counterId: kind === "granted" && !sensitive ? 99999999 : null,
        sensitive,
        granted: kind === "granted",
        pagePath: location.pathname,
      };
    },
    { mode, landingUrl, revision, sensitivePaths }
  );
}

function followLandingRedirect(route: Route, target: URL) {
  // WebKit refuses route.fulfill with a 3xx status; an HTML navigation to the
  // same safe returnTo keeps the browser flow while asserting the form fields.
  return route.fulfill({
    status: 200,
    contentType: "text/html",
    headers: { "cache-control": "no-store" },
    body: `<!doctype html><script>location.replace(${JSON.stringify(target.toString())})</script>`,
  });
}

async function installAnalyticsRoutes(context: BrowserContext, page: Page) {
  const yandexRequests: string[] = [];
  await context.route("https://mc.yandex.ru/**", async route => {
    yandexRequests.push(route.request().url());
    await route.abort();
  });
  await context.route(`${landingUrl}/**`, async route => {
    const request = route.request();
    if (request.method() === "POST" && new URL(request.url()).pathname === "/analytics/consent") {
      const form = new URLSearchParams(request.postData() ?? "");
      const decision = form.get("decision") ?? "declined";
      const returnTo = form.get("returnTo") ?? `${new URL(page.url()).origin}/`;
      await context.addCookies([{ url: new URL(page.url()).origin, name: "test-analytics-choice", value: decision }]);
      const target = new URL(returnTo);
      target.searchParams.set("analytics", "saved");
      await followLandingRedirect(route, target);
      return;
    }
    await route.fulfill({ json: { error: "unexpected landing request" }, status: 404 });
  });
  return yandexRequests;
}

async function signIn(context: BrowserContext, baseURL: string) {
  await context.addCookies([{ url: baseURL, name: "hb.auth.session", value: "true" }]);
}

async function metrikaQueue(page: Page): Promise<unknown[][]> {
  return page.evaluate(() => {
    const runtime = (window as unknown as { ym?: { a?: unknown[][] } }).ym;
    return (runtime?.a ?? []) as unknown[][];
  });
}

async function gotoWithMocks(page: Page, path: string) {
  await mockHostedApi(page);
  await page.goto(path);
}

test.describe("hosted analytics consent and Yandex Metrika", () => {
  test("shows the banner before consent, sends no Metrika request and closes locally", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL!);
    await installShellState(context, "hosted");
    const yandexRequests = await installAnalyticsRoutes(context, page);
    await gotoWithMocks(page, "/home");

    const banner = page.getByTestId("analytics-banner");
    await expect(banner).toBeVisible();
    await expect(banner).toContainText("Аналитика помогает улучшать сайт");
    await expect(banner.getByRole("button", { name: "Принять" })).toBeVisible();
    await expect(banner.getByRole("button", { name: "Отказаться" })).toBeVisible();
    await expect(page.getByTestId("analytics-revision-link")).toHaveAttribute(
      "href",
      `${landingUrl}/legal/analytics-consent/${revisionId}/`
    );
    await expect(page.getByTestId("analytics-revision-link")).toHaveText("Согласие на аналитику, редакция 3");
    const settingsLink = page.getByTestId("analytics-settings-link");
    await expect(settingsLink).toHaveAttribute(
      "href",
      `${landingUrl}/analytics/?returnTo=${encodeURIComponent(`${baseURL}/home`)}`
    );
    const form = banner.locator("form");
    await expect(form).toHaveAttribute("action", `${landingUrl}/analytics/consent`);
    await expect(form.locator('input[name="revisionId"]')).toHaveValue(revisionId);
    await expect(form.locator('input[name="returnTo"]')).toHaveValue(`${baseURL}/home`);

    expect(yandexRequests).toEqual([]);
    expect(await page.locator('script[src*="mc.yandex.ru"]').count()).toBe(0);
    expect(await page.getByTestId("analytics-notice").count()).toBe(0);
    expect(await page.evaluate(() => document.documentElement.getAttribute("data-analytics"))).not.toBe("loaded");
    const cookiesBefore = await context.cookies();
    expect(cookiesBefore.filter(cookie => cookie.name.startsWith("_ym_"))).toEqual([]);
    expect(
      await page.evaluate(() => JSON.stringify(Object.keys(localStorage).filter(key => key.startsWith("_ym_"))))
    ).toBe("[]");

    await banner.getByRole("button", { name: "Скрыть предложение" }).click();
    await expect(banner).toBeHidden();
    await expect(page.getByTestId("analytics-settings-link")).toHaveCount(0);
    await expect(page.locator("header").getByTestId("analytics-settings-link")).toHaveCount(0);
    expect((await context.cookies()).map(cookie => cookie.name).sort()).toEqual(
      cookiesBefore.map(cookie => cookie.name).sort()
    );
    expect(
      await page.evaluate(() =>
        Object.keys(localStorage).filter(key => key.includes("analytics") || key.includes("_ym_"))
      )
    ).toEqual([]);

    await page.locator('a[href="/profile"]').first().click();
    await expect(page).toHaveURL(/\/profile$/);
    const profileSettingsLink = page.getByTestId("profile-actions").getByTestId("analytics-settings-link");
    await expect(profileSettingsLink).toBeVisible();
    await expect(profileSettingsLink).toHaveText("Настройки аналитики");
    await expect(profileSettingsLink).toHaveAttribute(
      "href",
      `${landingUrl}/analytics/?returnTo=${encodeURIComponent(`${baseURL}/profile`)}`
    );
    await expect(page.locator("header").getByTestId("analytics-settings-link")).toHaveCount(0);

    await page.goto("/items");
    expect(yandexRequests).toEqual([]);
    await expect(page.getByTestId("analytics-banner")).toBeVisible();
  });

  test("a central grant loads the shared counter and SPA hits stop on sensitive routes", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL!);
    await installShellState(context, "hosted");
    const yandexRequests = await installAnalyticsRoutes(context, page);
    const submissions: URLSearchParams[] = [];
    await context.route(`${landingUrl}/analytics/consent`, async route => {
      const request = route.request();
      const form = new URLSearchParams(request.postData() ?? "");
      submissions.push(form);
      await context.addCookies([
        { url: new URL(page.url()).origin, name: "test-analytics-choice", value: form.get("decision") ?? "declined" },
      ]);
      const target = new URL(form.get("returnTo") ?? `${baseURL}/home`);
      target.searchParams.set("analytics", "saved");
      await followLandingRedirect(route, target);
    });
    await gotoWithMocks(page, "/home");

    await Promise.all([
      page.waitForURL(/\/home\?analytics=saved$/),
      page.getByTestId("analytics-banner").getByRole("button", { name: "Принять" }).click(),
    ]);
    expect(submissions).toHaveLength(1);
    expect(submissions[0]?.get("decision")).toBe("granted");
    expect(submissions[0]?.get("revisionId")).toBe(revisionId);
    expect(submissions[0]?.get("returnTo")).toBe(`${baseURL}/home`);

    await expect(page.getByTestId("analytics-notice")).toHaveText("Выбор сохранён.");
    await expect(page.getByTestId("analytics-banner")).toHaveCount(0);
    await expect.poll(() => yandexRequests.filter(url => url.includes("/metrika/tag.js")).length).toBeGreaterThan(0);
    expect(yandexRequests.filter(url => url.includes("/watch/"))).toEqual([]);
    const script = page.locator('script[src="https://mc.yandex.ru/metrika/tag.js"]');
    await expect(script).toHaveCount(1);
    expect(await page.locator("noscript").count()).toBe(0);
    expect(await page.locator('link[href*="mc.yandex.ru"]').count()).toBe(0);
    expect(await page.evaluate(() => document.documentElement.getAttribute("data-analytics"))).toBe("loaded");
    expect(
      await page.evaluate(
        () =>
          (window as unknown as { __thingatlasAnalytics?: { loaded?: boolean; counterId?: number } })
            .__thingatlasAnalytics
      )
    ).toMatchObject({ loaded: true, counterId: 99999999 });
    const initialQueue = await metrikaQueue(page);
    expect(initialQueue).toContainEqual([
      99999999,
      "init",
      { defer: true, clickmap: true, trackLinks: true, accurateTrackBounce: true, webvisor: false },
    ]);
    expect(initialQueue).toContainEqual([99999999, "hit", "/home"]);

    await page.locator('input[type="search"]').first().fill("секрет@example.test");
    await page.locator('input[type="search"]').first().press("Enter");
    await expect(page).toHaveURL(/\/search\?q=/);
    await expect
      .poll(async () => (await metrikaQueue(page)).some(call => call[1] === "hit" && call[2] === "/search"))
      .toBe(true);
    const afterSearch = await metrikaQueue(page);
    expect(afterSearch.filter(call => call[1] === "hit").every(call => !String(call[2]).includes("?"))).toBe(true);

    // Let the debounced input search settle before leaving /search; otherwise
    // its delayed router.push can cancel the navigation to /profile.
    await page.waitForTimeout(400);
    await page.locator('a[href="/profile"]').first().click();
    await expect(page).toHaveURL(/\/profile$/);
    await expect.poll(async () => (await metrikaQueue(page)).some(call => call[1] === "destruct")).toBe(true);
    const whileSensitive = await metrikaQueue(page);
    expect(whileSensitive.some(call => call[1] === "hit" && call[2] === "/profile")).toBe(false);
    await page.waitForTimeout(300);
    expect((await metrikaQueue(page)).length).toBe(whileSensitive.length);

    await page.locator('a[href="/locations"]').first().click();
    await expect(page).toHaveURL(/\/locations$/);
    await expect
      .poll(async () => (await metrikaQueue(page)).some(call => call[1] === "hit" && call[2] === "/locations"))
      .toBe(true);
    const finalHits = (await metrikaQueue(page)).filter(call => call[1] === "hit");
    expect(finalHits.every(call => !String(call[2]).includes("секрет") && !String(call[2]).includes("@"))).toBe(true);
  });

  test("sensitive initial routes and normalized dynamic paths never leak data", async ({ page, context, baseURL }) => {
    await signIn(context, baseURL!);
    await installShellState(context, "hosted");
    await context.addCookies([{ url: baseURL!, name: "test-analytics-choice", value: "granted" }]);
    const yandexRequests = await installAnalyticsRoutes(context, page);

    await gotoWithMocks(page, `/item/22222222-2222-4222-8222-222222222222?email=user%40example.test#top`);
    await expect.poll(async () => (await metrikaQueue(page)).some(call => call[1] === "hit")).toBe(true);
    const queue = await metrikaQueue(page);
    expect(queue).toContainEqual([99999999, "hit", "/item/:id"]);

    const before = yandexRequests.length;
    const sensitivePage = await context.newPage();
    await mockHostedApi(sensitivePage);
    await sensitivePage.goto("/profile");
    await sensitivePage.waitForTimeout(300);
    expect(yandexRequests.length).toBe(before);
    expect(await sensitivePage.locator("noscript").count()).toBe(0);
    expect(await sensitivePage.locator('script[src*="mc.yandex.ru"]').count()).toBe(0);
    expect(await sensitivePage.getByTestId("analytics-banner").count()).toBe(0);
    expect(await sensitivePage.evaluate(() => (window as unknown as { ym?: { a?: unknown[][] } }).ym?.a ?? [])).toEqual(
      []
    );

    // Leaving the sensitive initial route loads a non-sensitive shell with the
    // verified counter instead of leaving analytics disabled for the session.
    await Promise.all([sensitivePage.waitForURL(/\/home$/), sensitivePage.locator('a[href="/home"]').first().click()]);
    await sensitivePage.locator('script[src="https://mc.yandex.ru/metrika/tag.js"]').waitFor({ state: "attached" });
    await expect
      .poll(async () => (await metrikaQueue(sensitivePage)).some(call => call[1] === "hit" && call[2] === "/home"))
      .toBe(true);
    await expect.poll(() => yandexRequests.filter(url => url.includes("/metrika/tag.js")).length).toBeGreaterThan(1);
    await sensitivePage.close();
  });

  test("a decline clears accessible Metrika cookies and storage and keeps the tag off", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL!);
    await installShellState(context, "hosted");
    const yandexRequests = await installAnalyticsRoutes(context, page);
    const base = new URL(baseURL!);
    await context.addCookies([
      { url: baseURL!, name: "_ym_uid", value: "old" },
      { url: baseURL!, name: "_ym_d", value: "old" },
    ]);
    expect(base.origin).toBeTruthy();
    await gotoWithMocks(page, "/home");
    await page.evaluate(() => {
      localStorage.setItem("_ym_uid", "old");
      localStorage.setItem("yandex_shared", "old");
      localStorage.setItem("unrelated", "keep");
      sessionStorage.setItem("_ym_d", "old");
      sessionStorage.setItem("unrelated_session", "keep");
    });

    await Promise.all([
      page.waitForURL(/\/home\?analytics=saved$/),
      page.getByTestId("analytics-banner").getByRole("button", { name: "Отказаться" }).click(),
    ]);
    await expect(page.getByTestId("analytics-notice")).toHaveText("Выбор сохранён.");
    await expect(page.getByTestId("analytics-banner")).toHaveCount(0);
    expect(yandexRequests).toEqual([]);
    const cookies = await context.cookies();
    expect(cookies.filter(cookie => cookie.name.startsWith("_ym_"))).toEqual([]);
    expect(await page.evaluate(() => localStorage.getItem("_ym_uid"))).toBeNull();
    expect(await page.evaluate(() => localStorage.getItem("yandex_shared"))).toBe("old");
    expect(await page.evaluate(() => localStorage.getItem("unrelated"))).toBe("keep");
    expect(await page.evaluate(() => sessionStorage.getItem("_ym_d"))).toBeNull();
    expect(await page.evaluate(() => sessionStorage.getItem("unrelated_session"))).toBe("keep");
    expect(await page.locator('script[src*="mc.yandex.ru"]').count()).toBe(0);
    expect(await page.locator('[data-analytics-ui="true"]').count()).toBe(1);
  });

  test("incomplete configuration and standalone mode keep analytics and the banner off", async ({
    page,
    context,
    browser,
    baseURL,
  }) => {
    await signIn(context, baseURL!);
    await installShellState(context, "incomplete");
    const yandexRequests = await installAnalyticsRoutes(context, page);
    await gotoWithMocks(page, "/home");
    await expect(page.getByTestId("analytics-banner")).toHaveCount(0);
    expect(await page.locator('script[src*="mc.yandex.ru"]').count()).toBe(0);
    expect(yandexRequests).toEqual([]);

    const standaloneContext = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
    await standaloneContext.route("https://mc.yandex.ru/**", async route => {
      yandexRequests.push(route.request().url());
      await route.abort();
    });
    const standalonePage = await standaloneContext.newPage();
    await mockHostedApi(standalonePage, false);
    await standalonePage.goto("/");
    await expect(standalonePage.getByTestId("analytics-banner")).toHaveCount(0);
    expect(await standalonePage.locator('[data-analytics-ui="true"]').count()).toBe(0);
    expect(await standalonePage.getByTestId("analytics-settings-link").count()).toBe(0);
    expect(yandexRequests).toEqual([]);
    await standaloneContext.close();
  });
});
