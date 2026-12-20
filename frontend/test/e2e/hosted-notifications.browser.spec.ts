import { expect, test } from "@playwright/test";
import type { Page, Request } from "@playwright/test";

const firstCollectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const secondCollectionId = "3ac16a4e-75a6-4b4f-8d8e-8d8fc9fbc5fa";

const ownerCollection = {
  id: firstCollectionId,
  name: "Owner collection",
  role: "owner",
  commercialStatus: "active",
};
const foreignCollection = {
  id: secondCollectionId,
  name: "Shared collection",
  role: "user",
  commercialStatus: "active",
};

type MockOptions = {
  collections?: (typeof ownerCollection)[];
  notificationsEnabled?: boolean;
  failSettings?: boolean;
};

async function mockHosted(page: Page, options: MockOptions = {}) {
  const collections = options.collections ?? [foreignCollection, ownerCollection];
  const notificationRequests: Request[] = [];
  const maintenanceTenants: Array<string | undefined> = [];
  let enabled = options.notificationsEnabled ?? false;

  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: true,
          allowRegistration: false,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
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
            defaultGroupId: firstCollectionId,
          },
        },
      });
      return;
    }

    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "en" } } });
      return;
    }

    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: collections });
      return;
    }

    if (path === "/api/v1/groups/notifications") {
      notificationRequests.push(request);
      if (options.failSettings) {
        await route.fulfill({ status: 403, json: { error: "forbidden" } });
        return;
      }
      if (request.method() === "PUT") {
        const body = request.postDataJSON() as { maintenanceRemindersEnabled: boolean };
        enabled = body.maintenanceRemindersEnabled;
      }
      await route.fulfill({ json: { maintenanceRemindersEnabled: enabled } });
      return;
    }

    if (path === "/api/v1/maintenance") {
      maintenanceTenants.push(request.headers()["x-tenant"]);
      await route.fulfill({ json: [] });
      return;
    }

    await route.fulfill({ json: [] });
  });

  return { notificationRequests, maintenanceTenants };
}

async function selectCollection(page: Page, collectionId: string | null) {
  await page.addInitScript(id => {
    localStorage.setItem("homebox/preferences/location", JSON.stringify({ collectionId: id }));
  }, collectionId);
}

test.use({ serviceWorkers: "block" });

test.describe("hosted maintenance notification settings", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("owner toggles the per-collection morning summary from the Notifications screen", async ({ page }) => {
    await selectCollection(page, firstCollectionId);
    const requests = await mockHosted(page);
    await page.goto("/collection/notifiers");

    await expect(page.getByRole("heading", { name: "Morning maintenance reminders" })).toBeVisible();
    const toggle = page.getByRole("checkbox", { name: "Enable morning summary" });
    await expect(toggle).not.toBeChecked();

    await toggle.click();
    await expect(toggle).toBeChecked();
    await expect.poll(() => requests.notificationRequests.length).toBeGreaterThanOrEqual(2);
    const put = requests.notificationRequests.find(request => request.method() === "PUT");
    expect(put?.headers()["x-tenant"]).toBe(firstCollectionId);
    expect(put?.postDataJSON()).toEqual({ maintenanceRemindersEnabled: true });

    await toggle.click();
    await expect(toggle).not.toBeChecked();
    const puts = requests.notificationRequests.filter(request => request.method() === "PUT");
    expect(puts).toHaveLength(2);
    expect(puts[1]?.postDataJSON()).toEqual({ maintenanceRemindersEnabled: false });
  });

  test("a member sees no editable setting and no settings request is made", async ({ page }) => {
    await selectCollection(page, secondCollectionId);
    const requests = await mockHosted(page, { collections: [foreignCollection] });
    await page.goto("/collection/notifiers");

    await expect(
      page.getByText("Only the collection owner with ordinary access can manage collection notifications.")
    ).toBeVisible();
    await expect(page.getByRole("checkbox", { name: "Enable morning summary" })).toHaveCount(0);
    expect(requests.notificationRequests).toHaveLength(0);
  });

  test("keeps the self-host notifiers screen unchanged", async ({ page }) => {
    await selectCollection(page, firstCollectionId);
    const requests = await mockHosted(page, { collections: [ownerCollection] });
    await page.unroute("**/api/v1/**");
    await page.route("**/api/v1/**", async route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/api/v1/status") {
        await route.fulfill({
          json: {
            cloud: false,
            allowRegistration: true,
            build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
            demo: false,
            health: true,
            labelPrinting: false,
            latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
            message: "",
            oidc: { enabled: false, allowLocal: true, autoRedirect: false },
            title: "ThingAtlas",
            versions: [],
          },
        });
        return;
      }
      if (path === "/api/v1/users/self") {
        await route.fulfill({
          json: { item: { id: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10", name: "Owner", email: "owner@example.test" } },
        });
        return;
      }
      if (path === "/api/v1/users/self/settings") {
        await route.fulfill({ json: { item: { language: "en" } } });
        return;
      }
      if (path === "/api/v1/groups/all") {
        await route.fulfill({ json: [ownerCollection] });
        return;
      }
      if (path === "/api/v1/notifiers") {
        await route.fulfill({ json: [] });
        return;
      }
      await route.fulfill({ json: [] });
    });
    await page.goto("/collection/notifiers");

    await expect(page.getByRole("heading", { name: "Notifiers", exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Morning maintenance reminders" })).toHaveCount(0);
    expect(requests.notificationRequests).toHaveLength(0);
  });
});

test.describe("collection link selection", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("self-host ignores a collection link query and keeps existing URL selection", async ({ page }) => {
    await selectCollection(page, secondCollectionId);
    const maintenanceTenants: Array<string | undefined> = [];
    await page.route("**/api/v1/**", async route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/api/v1/status") {
        await route.fulfill({
          json: {
            cloud: false,
            allowRegistration: true,
            build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
            demo: false,
            health: true,
            labelPrinting: false,
            latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
            message: "",
            oidc: { enabled: false, allowLocal: true, autoRedirect: false },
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
              defaultGroupId: firstCollectionId,
            },
          },
        });
        return;
      }
      if (path === "/api/v1/users/self/settings") {
        await route.fulfill({ json: { item: { language: "en" } } });
        return;
      }
      if (path === "/api/v1/groups/all") {
        await route.fulfill({ json: [ownerCollection, foreignCollection] });
        return;
      }
      if (path === "/api/v1/maintenance") {
        maintenanceTenants.push(route.request().headers()["x-tenant"]);
        await route.fulfill({ json: [] });
        return;
      }
      await route.fulfill({ json: [] });
    });

    await page.goto(`/maintenance?collection=${firstCollectionId}`);

    await expect.poll(() => maintenanceTenants.length).toBeGreaterThan(0);
    expect(maintenanceTenants.every(tenant => tenant === secondCollectionId)).toBe(true);
    await expect(page.getByRole("combobox", { name: "Select collection" })).toContainText("Shared collection");
    await expect(page).toHaveURL(new RegExp(`\\?collection=${firstCollectionId}$`));
  });

  test("a maintenance email link opens its collection instead of the previously selected one", async ({ page }) => {
    await selectCollection(page, secondCollectionId);
    const requests = await mockHosted(page);
    await page.goto(`/maintenance?collection=${firstCollectionId}`);

    await expect.poll(() => requests.maintenanceTenants.length).toBeGreaterThan(0);
    expect(requests.maintenanceTenants.every(tenant => tenant === firstCollectionId)).toBe(true);
    await expect(page.getByRole("combobox", { name: "Select collection" })).toContainText("Owner collection");
    await expect(page).toHaveURL(/\/maintenance$/);
  });
});
