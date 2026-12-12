import { expect, test } from "@playwright/test";
import type { Page, Request } from "@playwright/test";
import type { CorrespondingSource } from "~~/lib/api/types/data-contracts";
import { expectCorrespondingSourceLast } from "./profile-source";

const ownCollectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const foreignCollectionId = "3ac16a4e-75a6-4b4f-8d8e-8d8fc9fbc5fa";

const ownCollection = {
  id: ownCollectionId,
  name: "My collection",
  role: "owner",
  commercialStatus: "active",
};
const foreignCollection = {
  id: foreignCollectionId,
  name: "Shared collection",
  role: "user",
  commercialStatus: "active",
};

// Distinct from the mocked build values so a mix-up with build.version or
// build.commit cannot pass.
const correspondingSource: CorrespondingSource = {
  url: "https://example.test/thingatlas/v9.9.9-abcdef0.tar.gz",
  version: "v9.9.9",
  commit: "abcdef0",
};

type MockOptions = {
  cloud: boolean;
  usage?: unknown;
  emptyGroups?: boolean;
  failUsageOnce?: boolean;
  correspondingSource?: CorrespondingSource;
};

async function mockApp(page: Page, options: MockOptions) {
  const usageRequests: Request[] = [];
  let usageCalls = 0;

  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: options.cloud,
          allowRegistration: false,
          build: {
            version: "v0.0.0",
            commit: "test",
            buildTime: "2026-12-10T00:00:00Z",
          },
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: {
            enabled: options.cloud,
            allowLocal: !options.cloud,
            autoRedirect: false,
          },
          title: "ThingAtlas",
          versions: [],
          correspondingSource: options.correspondingSource,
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
      await route.fulfill({ json: { item: { language: "en" } } });
      return;
    }

    if (path === "/api/v1/users/self/commercial-usage") {
      usageRequests.push(route.request());
      usageCalls++;
      if (options.failUsageOnce && usageCalls === 1) {
        await route.fulfill({ status: 500, json: { error: "usage unavailable" } });
        return;
      }
      await route.fulfill({ json: { item: options.usage } });
      return;
    }

    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: options.emptyGroups ? [] : [foreignCollection, ownCollection] });
      return;
    }

    await route.fulfill({ json: [] });
  });

  return usageRequests;
}

async function selectCollection(page: Page, collectionId: string | null) {
  await page.addInitScript(id => {
    localStorage.setItem("homebox/preferences/location", JSON.stringify({ collectionId: id }));
  }, collectionId);
}

// The production build registers a PWA service worker. WebKit routes requests
// from it past page.route, which lets mocked API calls reach the real backend.
test.use({ serviceWorkers: "block" });

test.describe("hosted profile usage", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("shows owner-wide usage while a collection the profile only belongs to is selected", async ({ page }) => {
    await selectCollection(page, foreignCollectionId);
    await mockApp(page, {
      cloud: true,
      usage: {
        limitsActive: true,
        collectionPlaces: { used: 2, limit: 3 },
        items: { used: 0, limit: 0 },
        attachmentBytes: { used: 1024, limit: 2048 },
      },
    });
    await page.goto("/profile");

    await expect(page.getByText("Plan usage", { exact: true })).toBeVisible();
    await expect(page.getByText("Collection places", { exact: true })).toBeVisible();
    await expect(page.getByText("2 of 3", { exact: true })).toBeVisible();
    await expect(page.getByText("0 of 0", { exact: true })).toBeVisible();
    await expect(page.getByText("1 KB of 2 KB", { exact: true })).toBeVisible();
    await expect(page.getByText("Looking for notifiers, invites, or currency settings?")).toHaveCount(0);
  });

  test("shows usage when no collection is selected", async ({ page }) => {
    await selectCollection(page, null);
    const usageRequests = await mockApp(page, {
      cloud: true,
      emptyGroups: true,
      usage: {
        limitsActive: true,
        collectionPlaces: { used: 1, limit: 2 },
        items: { used: 4, limit: 10 },
        attachmentBytes: { used: 512, limit: 1024 },
      },
    });
    await page.goto("/profile");

    await expect(page.getByText("Plan usage", { exact: true })).toBeVisible();
    await expect(page.getByText("4 of 10", { exact: true })).toBeVisible();
    await expect(page.getByText("512 B of 1 KB", { exact: true })).toBeVisible();

    expect(usageRequests.length).toBeGreaterThan(0);
    expect(usageRequests[0]?.headers()["x-tenant"]).toBeUndefined();
  });

  test("shows actual usage and no limits when rights are inactive", async ({ page }) => {
    await selectCollection(page, ownCollectionId);
    await mockApp(page, {
      cloud: true,
      correspondingSource,
      usage: {
        limitsActive: false,
        collectionPlaces: { used: 4 },
        items: { used: 12 },
        attachmentBytes: { used: 3072 },
      },
    });
    await page.goto("/profile");

    await expect(page.getByText("No active limits. Usage is shown for information only.")).toBeVisible();
    await expect(page.getByText("4", { exact: true })).toBeVisible();
    await expect(page.getByText("3 KB", { exact: true })).toBeVisible();
    await expect(page.getByText("Over the limit")).toHaveCount(0);
    await expectCorrespondingSourceLast(page);
  });

  test("flags usage above a lowered limit", async ({ page }) => {
    await selectCollection(page, ownCollectionId);
    await mockApp(page, {
      cloud: true,
      usage: {
        limitsActive: true,
        collectionPlaces: { used: 3, limit: 2 },
        items: { used: 2, limit: 10 },
        attachmentBytes: { used: 4097, limit: 4096 },
      },
    });
    await page.goto("/profile");

    await expect(page.getByText("3 of 2", { exact: true })).toBeVisible();
    await expect(page.getByText("Over the limit", { exact: true })).toHaveCount(2);
    // Byte values stay exact when over the limit: both sides would otherwise
    // round to "4 KB" and hide the overage.
    await expect(page.getByText("4,097 B of 4,096 B", { exact: true })).toBeVisible();
  });

  test("distinguishes a failed load from no active limits and recovers on retry", async ({ page }) => {
    await selectCollection(page, ownCollectionId);
    await mockApp(page, {
      cloud: true,
      failUsageOnce: true,
      usage: {
        limitsActive: true,
        collectionPlaces: { used: 1, limit: 2 },
        items: { used: 3, limit: 10 },
        attachmentBytes: { used: 512, limit: 1024 },
      },
    });
    await page.goto("/profile");

    await expect(page.getByText("Could not load plan usage. Check the connection and try again.")).toBeVisible();
    await expect(page.getByText("No active limits. Usage is shown for information only.")).toHaveCount(0);
    await expect(page.getByText("1 of 2", { exact: true })).toHaveCount(0);

    await page.getByRole("button", { name: "Retry" }).click();
    await expect(page.getByText("1 of 2", { exact: true })).toBeVisible();
    await expect(page.getByText("Could not load plan usage. Check the connection and try again.")).toHaveCount(0);
  });

  test("keeps the self-host profile unchanged and never requests hosted usage", async ({ page }) => {
    await selectCollection(page, ownCollectionId);
    const usageRequests = await mockApp(page, {
      cloud: false,
      usage: {},
    });
    await page.goto("/profile");

    await expect(page.getByText("Looking for notifiers, invites, or currency settings?")).toBeVisible();
    await expect(page.getByText("Plan usage", { exact: true })).toHaveCount(0);
    await expect(page.getByTestId("corresponding-source")).toHaveCount(0);
    expect(usageRequests).toHaveLength(0);
  });

  test("places the Corresponding Source offer last, after profile deletion", async ({ page }) => {
    await selectCollection(page, null);
    await mockApp(page, {
      cloud: true,
      emptyGroups: true,
      correspondingSource,
      usage: {
        limitsActive: false,
        collectionPlaces: { used: 0 },
        items: { used: 0 },
        attachmentBytes: { used: 0 },
      },
    });
    await page.goto("/profile");

    const offer = page.getByTestId("corresponding-source");
    await expect(offer).toContainText(correspondingSource.version);
    await expect(offer).toContainText(correspondingSource.commit);
    await expect(page.getByTestId("corresponding-source-link")).toHaveAttribute("href", correspondingSource.url);
    await expectCorrespondingSourceLast(page);
  });
});
