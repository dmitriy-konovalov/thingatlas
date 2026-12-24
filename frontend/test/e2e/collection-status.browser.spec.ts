import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

type MockCollection = {
  id: string;
  name: string;
  commercialStatus: "active" | "inactive" | "unconfirmed";
  closure?: { state: "open" | "expired" | "cancelled" };
  role: "owner" | "user";
};

const collections: MockCollection[] = [
  {
    id: "11111111-1111-4111-8111-111111111111",
    name: "Active home",
    commercialStatus: "active",
    role: "owner",
  },
  {
    id: "22222222-2222-4222-8222-222222222222",
    name: "Pending home",
    commercialStatus: "unconfirmed",
    role: "owner",
  },
  {
    id: "33333333-3333-4333-8333-333333333333",
    name: "Paused home",
    commercialStatus: "inactive",
    role: "owner",
  },
  {
    id: "44444444-4444-4444-8444-444444444444",
    name: "Closing home",
    commercialStatus: "active",
    closure: { state: "open" },
    role: "owner",
  },
  {
    id: "55555555-5555-4555-8555-555555555555",
    name: "Closed home",
    commercialStatus: "active",
    closure: { state: "expired" },
    role: "owner",
  },
  {
    id: "66666666-6666-4666-8666-666666666666",
    name: "Cancelled closure home",
    commercialStatus: "active",
    closure: { state: "cancelled" },
    role: "owner",
  },
];

async function mockStatusApp(
  page: Page,
  collectionList: MockCollection[] = collections,
  defaultGroupId = collections[0]!.id
) {
  await page.route("**/api/v1/**", route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      return route.fulfill({
        json: {
          cloud: true,
          allowRegistration: false,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: true, allowLocal: false, autoRedirect: false, buttonText: "Sign in with OIDC" },
          title: "ThingAtlas",
          versions: [],
        },
      });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: {
            id: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10",
            name: "Owner",
            email: "owner@example.test",
            defaultGroupId,
          },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      return route.fulfill({ json: { item: { language: "ru" } } });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({ json: collectionList });
    }
    if (path === "/api/v1/groups/members" || path === "/api/v1/groups/invitations") {
      return route.fulfill({ status: 403, json: { error: "collection unavailable" } });
    }
    if (path === "/api/v1/groups" && request.method() === "GET") {
      const tenant = request.headers()["x-tenant"] ?? defaultGroupId;
      const collection = collectionList.find(item => item.id === tenant) ?? collectionList[0];
      return route.fulfill({
        json: {
          ...collection,
          currency: "USD",
          legacyLabelOrigins: [],
        },
      });
    }
    return route.fulfill({ json: [] });
  });
}

test.use({ serviceWorkers: "block" });

test.beforeEach(async ({ context, baseURL }) => {
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
});

test("shows only non-healthy collections in the switcher", async ({ page }) => {
  await mockStatusApp(page);
  await page.goto("/profile");

  const trigger = page.getByRole("combobox", { name: "Выбрать коллекцию" });
  await expect(trigger).toBeVisible();
  await expect(page.getByTestId("collection-access-notice")).toHaveCount(0);
  await trigger.click();

  const option = (name: string) => page.getByRole("option", { name: new RegExp(name) });
  await expect(option("Active home").getByTestId("collection-status-indicator")).toHaveCount(0);
  await expect(option("Cancelled closure home").getByTestId("collection-status-indicator")).toHaveCount(0);

  for (const [name, label, reason] of [
    ["Pending home", "Коллекция пока недоступна", "unconfirmed"],
    ["Paused home", "Доступ приостановлен", "inactive"],
    ["Closing home", "Коллекция закрывается", "closing"],
    ["Closed home", "Коллекция закрыта", "closed"],
  ] as const) {
    const indicator = option(name).getByTestId("collection-status-indicator");
    await expect(indicator).toContainText(label);
    await expect(indicator).toHaveAttribute("data-status", reason);
    await expect(indicator.locator("svg")).toHaveCount(1);
  }
});

test("hides the status notice for a healthy collection in settings", async ({ page }) => {
  await mockStatusApp(page);
  await page.goto("/collection/settings");

  await expect(page.getByTestId("collection-status-notice")).toHaveCount(0);
  await expect(page.getByText("Доступ приостановлен")).toHaveCount(0);
});

test("shows one status notice for a blocked collection without toasts or duplicates", async ({ page }) => {
  await mockStatusApp(page, collections, collections[1]!.id);
  await page.goto("/collection/settings");

  const notice = page.getByTestId("collection-access-notice");
  await expect(notice).toBeVisible();
  await expect(notice.getByTestId("collection-status-indicator")).toContainText("Коллекция пока недоступна");
  await expect(notice).toContainText("Коллекция откроется, когда доступ подтвердят. Попробуйте позже.");
  await expect(notice).not.toContainText(/снимок|коммерч|подписк|активац/i);
  await expect(page.getByTestId("collection-status-indicator")).toHaveCount(1);
  await expect(page.getByTestId("collection-status-notice")).toHaveCount(0);
  await expect(page.locator("[data-sonner-toast]")).toHaveCount(0);

  for (const route of ["/collection/members", "/collection/invites", "/collection/tools"]) {
    await page.goto(route);
    await expect(page.getByTestId("collection-access-notice")).toBeVisible();
    await expect(page.getByTestId("collection-status-indicator")).toHaveCount(1);
    await expect(page.locator("[data-sonner-toast]")).toHaveCount(0);
  }
});
