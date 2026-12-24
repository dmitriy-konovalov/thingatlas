import { expect, test } from "@playwright/test";
import type { Page, Route } from "@playwright/test";

const itemId = "11111111-1111-4111-8111-111111111111";
const groupId = "00000000-0000-4000-8000-000000000002";

const status = {
  health: true,
  versions: [],
  title: "ThingAtlas",
  message: "",
  build: { version: "test", commit: "test", buildTime: "" },
  latest: { version: "test", date: "" },
  demo: false,
  allowRegistration: true,
  cloud: false,
  labelPrinting: false,
  oidc: { enabled: false, allowLocal: true },
  telemetry: { enabled: false },
};

// HomeBox v0.27.1 archives and legacy migrated collections store the system
// types under their translation keys. The oldest type per category is the
// default type, so both imported types must still display localized labels.
const itemType = {
  id: "type-item",
  name: "global.item",
  description: "",
  icon: "",
  isLocation: false,
  createdAt: "2026-07-18T08:05:20.681387Z",
  updatedAt: "2026-07-18T08:05:20.681387Z",
};

const locationType = {
  ...itemType,
  id: "type-location",
  name: "global.location",
  isLocation: true,
};

const item = {
  id: itemId,
  name: "Элемент из архива",
  description: "",
  quantity: 1,
  insured: false,
  archived: false,
  assetId: "",
  manufacturer: "",
  modelNumber: "",
  notes: "",
  purchaseDate: "2026-01-01",
  purchaseFrom: "",
  purchasePrice: 0,
  lifetimeWarranty: false,
  createdAt: "2026-12-10T00:00:00Z",
  updatedAt: "2026-12-10T00:00:00Z",
  syncChildEntityLocations: false,
  entityType: itemType,
  fields: [],
  tags: [],
  children: [],
  itemCount: 0,
  attachments: [],
  parent: null,
  location: null,
  locationId: null,
};

type MockOptions = {
  language: "ru" | "en";
  onEntityTypeUpdate?: (body: Record<string, unknown>) => void;
};

async function mockApp(page: Page, options: MockOptions) {
  await page.route("**/api/v1/**", async (route: Route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const method = route.request().method();

    if (path === "/api/v1/status") return route.fulfill({ json: status });
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: { id: "user-1", name: "Тест", email: "test@example.com", defaultGroupId: groupId },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      if (method === "PUT") return route.fulfill({ json: { item: route.request().postDataJSON() } });
      return route.fulfill({ json: { item: { language: options.language } } });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({
        json: {
          id: groupId,
          name: "Home",
          currency: "RUB",
          commercialStatus: "active",
          role: "owner",
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [{ id: groupId, name: "Home", commercialStatus: "active", role: "owner" }],
      });
    }
    if (path === "/api/v1/entity-types") return route.fulfill({ json: [locationType, itemType] });
    if (path === `/api/v1/entity-types/${itemType.id}` && method === "PUT") {
      const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>;
      options.onEntityTypeUpdate?.(body);
      return route.fulfill({ json: { ...itemType, ...body } });
    }
    if (path === "/api/v1/tags") return route.fulfill({ json: [] });
    if (path === "/api/v1/entities/tree") return route.fulfill({ json: [] });
    if (path === "/api/v1/entities") return route.fulfill({ json: { items: [], total: 0 } });
    if (path === `/api/v1/entities/${itemId}` && method === "GET") return route.fulfill({ json: item });

    return route.fulfill({ json: [] });
  });
}

test.describe("Default entity type labels", () => {
  test.use({ serviceWorkers: "block", viewport: { width: 1280, height: 900 } });

  test("localizes imported HomeBox default types in the Russian item editor", async ({ page, baseURL }) => {
    await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await mockApp(page, { language: "ru" });
    await page.goto(`/item/${itemId}/edit`);

    const label = page.getByText("Тип объекта", { exact: true });
    await expect(label).toBeVisible({ timeout: 15000 });

    const selector = label.locator("..").getByRole("combobox");
    await expect(selector).toHaveText("Предмет");
    await selector.click();
    await expect(page.getByRole("option", { name: "Предмет", exact: true })).toBeVisible();
    await expect(page.getByRole("option", { name: "Место хранения", exact: true })).toBeVisible();
    await expect(page.getByText(/global\.(?:item|location)/u)).toHaveCount(0);
  });

  test("localizes imported HomeBox default types in the English item editor", async ({ page, baseURL }) => {
    await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await mockApp(page, { language: "en" });
    await page.goto(`/item/${itemId}/edit`);

    const label = page.getByText("Entity Type", { exact: true });
    await expect(label).toBeVisible({ timeout: 15000 });

    const selector = label.locator("..").getByRole("combobox");
    await expect(selector).toHaveText("Item");
    await selector.click();
    await expect(page.getByRole("option", { name: "Item", exact: true })).toBeVisible();
    await expect(page.getByRole("option", { name: "Location", exact: true })).toBeVisible();
    await expect(page.getByText(/global\.(?:item|location)/u)).toHaveCount(0);
  });

  test("localizes the entity type settings and preserves the stored name when the label is unchanged", async ({
    page,
    baseURL,
  }) => {
    const updates: Record<string, unknown>[] = [];
    await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await mockApp(page, { language: "ru", onEntityTypeUpdate: body => updates.push(body) });
    await page.goto("/collection/entity-types");

    await expect(page.getByText("Предмет", { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByText("Место хранения", { exact: true })).toBeVisible();
    await expect(page.getByText(/global\.(?:item|location)/u)).toHaveCount(0);

    const card = page
      .getByText("Предмет", { exact: true })
      .locator("xpath=ancestor::div[contains(concat(' ', normalize-space(@class), ' '), ' p-4 ')][1]");
    await card.getByRole("button").first().click();

    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    const nameInput = dialog.getByRole("textbox");
    await expect(nameInput).toHaveValue("Предмет");
    await dialog.getByRole("button", { name: "Обновить", exact: true }).click();

    await expect.poll(() => updates.length).toBe(1);
    expect(updates[0]).toMatchObject({ id: itemType.id, name: "global.item", isLocation: false });
    await expect(dialog).toBeHidden();
  });
});
