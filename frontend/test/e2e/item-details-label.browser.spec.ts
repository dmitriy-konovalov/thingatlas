import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const itemId = "11111111-1111-4111-8111-111111111111";
const locationId = "22222222-2222-4222-8222-222222222222";

const collection = {
  id: collectionId,
  name: "Моя коллекция",
  commercialStatus: "active",
  role: "owner",
};

const item = {
  archived: false,
  assetId: "000-000",
  attachments: [],
  children: [],
  createdAt: "2026-01-01T00:00:00Z",
  description: "",
  entityType: { id: "type-item", name: "Item", isLocation: false },
  fields: [],
  id: itemId,
  imageId: null,
  insured: false,
  itemCount: 0,
  lifetimeWarranty: false,
  location: null,
  locationId: null,
  manufacturer: "",
  modelNumber: "",
  name: "Фотоаппарат",
  notes: "",
  parent: null,
  purchaseDate: "2026-01-01T00:00:00Z",
  purchaseFrom: "",
  purchasePrice: 0,
  quantity: 1,
  serialNumber: "",
  soldDate: "0001-01-01T00:00:00Z",
  soldNotes: "",
  soldPrice: 0,
  soldTo: "",
  syncChildEntityLocations: false,
  tags: [],
  thumbnailId: null,
  totalPrice: 0,
  updatedAt: "2026-01-01T00:00:00Z",
  warrantyDetails: "",
  warrantyExpires: "0001-01-01T00:00:00Z",
};

const location = {
  ...item,
  children: [],
  entityType: { id: "type-location", name: "Location", isLocation: true },
  id: locationId,
  name: "Шкаф",
  notes: "Верхняя полка",
};

async function mockApp(page: Page, language: string) {
  // These checks are about the signed-in interface, not the hosted silent
  // attempt, so suppress the automatic provider round trip.
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });

  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      return route.fulfill({
        json: {
          cloud: false,
          allowRegistration: true,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: false, allowLocal: true },
          title: "ThingAtlas",
          versions: [],
        },
      });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: { item: { id: "owner-1", name: "Тест", email: "test@example.com", defaultGroupId: collectionId } },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      return route.fulfill({ json: { item: { language } } });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({ json: [collection] });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({ json: { ...collection, currency: "RUB" } });
    }
    if (path === `/api/v1/entities/${itemId}`) {
      return route.fulfill({ json: item });
    }
    if (path === `/api/v1/entities/${locationId}`) {
      return route.fulfill({ json: location });
    }
    if (path === `/api/v1/entities/${itemId}/path` || path === `/api/v1/entities/${locationId}/path`) {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities") {
      const isLocation = url.searchParams.get("isLocation") === "true";
      return route.fulfill({ json: { items: isLocation ? [location] : [], total: 0 } });
    }

    return route.fulfill({ json: [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

test.use({ locale: "ru-RU", serviceWorkers: "block" });

test("names both «Подробности» labels on the item screen and keeps the location screen unchanged", async ({
  page,
  baseURL,
}) => {
  await signIn(page, baseURL);
  await mockApp(page, "ru");

  await page.goto(`/item/${itemId}`);

  await expect(page.getByRole("heading", { name: "Фотоаппарат", exact: true })).toBeVisible({ timeout: 15000 });
  await expect(page.getByRole("link", { name: "Подробности", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Подробности", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Подробнее", exact: true })).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`/item/${itemId}$`));

  await page.goto(`/location/${locationId}`);

  await expect(page.getByRole("heading", { name: "Шкаф", exact: true })).toBeVisible({ timeout: 15000 });
  await expect(page.getByRole("heading", { name: "Подробнее", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Подробности", exact: true })).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`/location/${locationId}$`));
});

test.describe("English interface", () => {
  test.use({ locale: "en-US" });

  test("keeps the Details label on both screens", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page, "en");

    await page.goto(`/item/${itemId}`);

    await expect(page.getByRole("heading", { name: "Фотоаппарат", exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole("link", { name: "Details", exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Details", exact: true })).toBeVisible();

    await page.goto(`/location/${locationId}`);

    await expect(page.getByRole("heading", { name: "Шкаф", exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole("heading", { name: "Details", exact: true })).toBeVisible();
  });
});
