import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

type MockOptions = {
  usage?: unknown;
  failUsage?: boolean;
  failUsageOnce?: boolean;
  usageGate?: Promise<void>;
  cabinetHomeUrl?: string | null;
};

const defaultCabinetHomeUrl = "https://cabinet.example.test/account";

function usage(used: number, limit: number | null, limitsActive = true) {
  return {
    limitsActive,
    collectionPlaces: { used, limit },
    items: { used: 4, limit: 10 },
    attachmentBytes: { used: 512, limit: 1024 },
  };
}

async function mockHostedEmpty(page: Page, options: MockOptions = {}) {
  const cabinetHomeUrl =
    options.cabinetHomeUrl === null ? undefined : (options.cabinetHomeUrl ?? defaultCabinetHomeUrl);
  let usageCalls = 0;

  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: true,
          allowRegistration: false,
          build: {
            version: "v0.0.0",
            commit: "test",
            buildTime: "2026-12-10T00:00:00Z",
          },
          cabinet: cabinetHomeUrl ? { homeUrl: cabinetHomeUrl, passwordUrl: `${cabinetHomeUrl}/password` } : undefined,
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: true, allowLocal: false, autoRedirect: false },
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
          },
        },
      });
      return;
    }

    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "en" } } });
      return;
    }

    if (path === "/api/v1/users/self/commercial-usage") {
      usageCalls += 1;
      if (options.failUsage || (options.failUsageOnce && usageCalls === 1)) {
        await route.fulfill({ status: 500, json: { error: "usage unavailable" } });
        return;
      }
      if (options.usageGate) {
        await options.usageGate;
      }
      await route.fulfill({ json: { item: options.usage } });
      return;
    }

    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: [] });
      return;
    }

    await route.fulfill({ json: [] });
  });
}

// The production build registers a PWA service worker. WebKit routes requests
// from it past page.route, which lets mocked API calls reach the real backend.
test.use({ serviceWorkers: "block" });

test.describe("hosted empty collections", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("shows the current collection-place limit while a place is free", async ({ page }) => {
    await mockHostedEmpty(page, { usage: usage(1, 3) });
    await page.goto("/no-collections");

    await expect(page.getByTestId("no-collections-places-available")).toHaveText(
      "Collection places: 1 of 3 used, 2 free."
    );
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeEnabled();
    await expect(page.getByTestId("no-collections-places-exhausted")).toHaveCount(0);
  });

  test("opens the create dialog while a place is free", async ({ page }) => {
    await mockHostedEmpty(page, { usage: usage(0, 1) });
    await page.goto("/no-collections");

    await page.getByRole("button", { name: "Create a new collection" }).click();

    await expect(page.getByRole("heading", { name: "Create Collection" })).toBeVisible();
  });

  test("explains an exhausted limit and links to the cabinet", async ({ page }) => {
    await mockHostedEmpty(page, { usage: usage(2, 2) });
    await page.goto("/no-collections");

    const notice = page.getByTestId("no-collections-places-exhausted");
    await expect(notice).toBeVisible();
    await expect(notice).toContainText("No free collection places: 2 of 2 used.");
    await expect(notice).toContainText("Check your plan in the account cabinet");

    const link = page.getByTestId("no-collections-cabinet-link");
    await expect(link).toHaveAttribute("href", defaultCabinetHomeUrl);
    await link.focus();
    await expect(link).toBeFocused();

    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeDisabled();
  });

  test("suggests the operator when the cabinet address is absent", async ({ page }) => {
    await mockHostedEmpty(page, { cabinetHomeUrl: null, usage: usage(2, 2) });
    await page.goto("/no-collections");

    const notice = page.getByTestId("no-collections-places-exhausted");
    await expect(notice).toContainText("Contact the service operator");
    await expect(page.getByTestId("no-collections-cabinet-link")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeDisabled();
  });

  test("keeps creation available when usage cannot be read", async ({ page }) => {
    await mockHostedEmpty(page, { failUsage: true });
    await page.goto("/no-collections");

    await expect(page.getByTestId("no-collections-places-unknown")).toContainText(
      "Could not check collection places. Collection creation is not blocked on this screen."
    );
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeEnabled();
    await expect(page.getByText("0 of 0")).toHaveCount(0);
    await expect(page.getByTestId("no-collections-places-exhausted")).toHaveCount(0);
  });

  test("keeps creation available while the limit is loading", async ({ page }) => {
    let releaseUsage!: () => void;
    const usageGate = new Promise<void>(resolve => {
      releaseUsage = resolve;
    });
    await mockHostedEmpty(page, { usage: usage(2, 2), usageGate });
    await page.goto("/no-collections");

    await expect(page.getByTestId("no-collections-places-loading")).toBeVisible();
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeEnabled();

    releaseUsage();

    await expect(page.getByTestId("no-collections-places-exhausted")).toBeVisible();
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeDisabled();
  });

  test("recovers the limit after a failed read", async ({ page }) => {
    await mockHostedEmpty(page, { failUsageOnce: true, usage: usage(1, 2) });
    await page.goto("/no-collections");

    await expect(page.getByTestId("no-collections-places-unknown")).toBeVisible();
    await page.getByRole("button", { name: "Retry" }).click();

    await expect(page.getByTestId("no-collections-places-available")).toHaveText(
      "Collection places: 1 of 2 used, 1 free."
    );
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeEnabled();
  });

  test("does not invent a limit when the subscription has none", async ({ page }) => {
    await mockHostedEmpty(page, { usage: usage(5, null, false) });
    await page.goto("/no-collections");

    await expect(page.getByTestId("no-collections-places-available")).toHaveCount(0);
    await expect(page.getByTestId("no-collections-places-exhausted")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Create a new collection" })).toBeEnabled();
  });

  test("fits the exhausted notice at the required viewports", async ({ page }) => {
    await mockHostedEmpty(page, {
      cabinetHomeUrl: "https://cabinet.example.test/account/plans?source=collection-limit",
      usage: usage(3, 3),
    });

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/no-collections");

      const link = page.getByTestId("no-collections-cabinet-link");
      await expect(link).toBeVisible();
      await link.focus();
      await expect(link).toBeFocused();

      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth
      );
      expect(overflow, `no horizontal scroll at ${viewport.width}px`).toBeLessThanOrEqual(1);
    }
  });
});
