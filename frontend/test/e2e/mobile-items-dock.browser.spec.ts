import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const locationId = "22222222-2222-4222-8222-222222222222";
const preferencesKey = "homebox/preferences/location";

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

const entityType = { id: "type-item", name: "Item", isLocation: false };

function buildItem(index: number) {
  return {
    id: `33333333-3333-4333-8333-${String(index).padStart(12, "0")}`,
    name: `Предмет ${index}`,
    description: "",
    quantity: 1,
    archived: false,
    assetId: "",
    attachments: [],
    children: [],
    createdAt: "2026-12-10T00:00:00Z",
    updatedAt: "2026-12-10T00:00:00Z",
    entityType,
    fields: [],
    insured: false,
    itemCount: 0,
    lifetimeWarranty: false,
    manufacturer: "",
    modelNumber: "",
    notes: "",
    purchaseDate: "0001-01-01T00:00:00Z",
    purchaseFrom: "",
    purchasePrice: 0,
    serialNumber: "",
    soldDate: "0001-01-01T00:00:00Z",
    soldNotes: "",
    soldPrice: 0,
    soldTo: "",
    syncChildEntityLocations: false,
    tags: [],
    totalPrice: 0,
    warrantyDetails: "",
    warrantyExpires: "0001-01-01T00:00:00Z",
    parent: null,
    location: null,
  };
}

const locationEntity = {
  ...buildItem(0),
  id: locationId,
  name: "Кладовая",
  entityType: { ...entityType, name: "Location", isLocation: true },
};

async function mockApp(page: Page, items: ReturnType<typeof buildItem>[]) {
  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/entities" && url.searchParams.has("parentIds")) {
      return route.fulfill({ json: { items, total: items.length } });
    }

    const responses: Record<string, unknown> = {
      "/api/v1/status": status,
      "/api/v1/users/self": {
        item: {
          id: "00000000-0000-4000-8000-000000000001",
          name: "Demo",
          email: "demo@example.com",
          defaultGroupId: "00000000-0000-4000-8000-000000000002",
        },
      },
      "/api/v1/users/self/settings": { item: { language: "ru" } },
      "/api/v1/entity-types": [entityType],
      "/api/v1/entities/tree": [],
      "/api/v1/groups": {
        id: "00000000-0000-4000-8000-000000000002",
        name: "Моя коллекция",
        currency: "RUB",
        commercialStatus: "active",
      },
      "/api/v1/groups/all": [
        {
          id: "00000000-0000-4000-8000-000000000002",
          name: "Моя коллекция",
          commercialStatus: "active",
        },
      ],
      [`/api/v1/entities/${locationId}`]: locationEntity,
    };

    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items: [], total: 0 } });
    }

    return route.fulfill({ json: responses[path] ?? [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function seedPreferences(page: Page, preferences: Record<string, unknown>) {
  await page.addInitScript(
    ({ key, value }) => {
      localStorage.setItem(key, JSON.stringify(value));
    },
    { key: preferencesKey, value: preferences }
  );
}

async function openLocation(page: Page, baseURL: string | undefined, items: ReturnType<typeof buildItem>[]) {
  await signIn(page, baseURL);
  await seedPreferences(page, { theme: "atlas" });
  await mockApp(page, items);
  await page.goto(`/location/${locationId}`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Кладовая");
}

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test.use({ locale: "ru-RU", serviceWorkers: "block" });

test.describe("mobile items dock", () => {
  test("empty location shows a clean empty state with an add action", async ({ page, baseURL }) => {
    await openLocation(page, baseURL, []);

    for (const width of [320, 390, 430]) {
      await page.setViewportSize({ width, height: 844 });

      await expect(page.getByText("В этом месте пока нет предметов", { exact: true })).toBeVisible();
      await expect(page.getByTestId("location-empty-add-item")).toHaveText("Создать предмет");
      await expect(page.getByTestId("location-empty-add-item")).toBeVisible();
      await expect(page.getByTestId("mobile-items-dock")).toHaveCount(0);
      await expect(page.getByTestId("mobile-items-menu")).toBeHidden();
      await expect(page.getByTestId("item-view-toggle")).toBeHidden();
      await expect(page.getByText("Выбрано:", { exact: false }).first()).toBeHidden();
      await expect(page.getByText("1 / 1", { exact: true })).toHaveCount(0);
      await expectNoHorizontalOverflow(page);
    }
  });

  test("selects cards into the bottom dock and clears the selection", async ({ page, baseURL }) => {
    await openLocation(page, baseURL, [1, 2, 3, 4, 5].map(buildItem));

    for (const width of [320, 390, 430]) {
      await page.setViewportSize({ width, height: 844 });

      await expect(page.getByTestId("mobile-items-dock")).toHaveCount(0);
      await expect(page.getByTestId("mobile-items-menu")).toBeVisible();
      await expect(page.getByTestId("item-view-toggle").getByRole("button", { name: "Таблица" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
    }

    await page.getByTestId("item-view-toggle").getByRole("button", { name: "Карточка" }).click();
    await page.getByRole("checkbox", { name: "Выбрать карточку" }).first().click();

    const dock = page.getByTestId("mobile-items-dock");
    await expect(dock).toBeVisible();
    await expect(dock.getByTestId("mobile-items-selected-count")).toHaveText("Выбрано: 1");
    await expect(dock.getByTestId("mobile-items-actions")).toBeVisible();
    await expect(page.getByRole("button", { name: "Снять", exact: true })).toBeVisible();

    await page.setViewportSize({ width: 320, height: 844 });
    await expect(dock).toBeVisible();
    await expect
      .poll(() =>
        dock.getByTestId("mobile-items-selected-count").evaluate(element => element.scrollWidth <= element.clientWidth)
      )
      .toBe(true);
    await expectNoHorizontalOverflow(page);

    await page.getByTestId("mobile-items-clear-selection").click();
    await expect(dock).toHaveCount(0);
  });

  test("opens mobile menus without locking the page or overflowing the screen", async ({ page, baseURL }) => {
    await openLocation(page, baseURL, [1, 2, 3].map(buildItem));

    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 844 });

      const menuButton = page.getByTestId("mobile-items-menu");
      const viewToggle = page.getByTestId("item-view-toggle");
      const before = await Promise.all([menuButton.boundingBox(), viewToggle.boundingBox()]);

      await menuButton.click();
      const menu = page.getByRole("menu");
      await expect(menu).toBeVisible();

      expect(await page.evaluate(() => document.body.style.overflow)).not.toBe("hidden");
      expect(await page.evaluate(() => document.body.style.pointerEvents)).not.toBe("none");
      expect(await menuButton.boundingBox()).toEqual(before[0]);
      expect(await viewToggle.boundingBox()).toEqual(before[1]);

      const menuBox = (await menu.boundingBox())!;
      expect(menuBox.x, `top menu left at ${width}px`).toBeGreaterThanOrEqual(0);
      expect(menuBox.x + menuBox.width, `top menu right at ${width}px`).toBeLessThanOrEqual(width + 0.5);

      await page.keyboard.press("Escape");
      await expect(menu).toBeHidden();

      await page.getByRole("checkbox", { name: "Выбрать карточку" }).first().click();
      const actionsButton = page.getByTestId("mobile-items-actions");
      const dock = page.getByTestId("mobile-items-dock");
      await expect(dock).toBeVisible();
      const dockBoxBefore = await dock.boundingBox();
      const actionsBoxBefore = await actionsButton.boundingBox();

      await actionsButton.click();
      const actionsMenu = page.getByRole("menu");
      await expect(actionsMenu).toBeVisible();
      await expect(page.getByRole("menuitem", { name: "Добавить обслуживание выбранным", exact: true })).toBeVisible();

      expect(await page.evaluate(() => document.body.style.overflow)).not.toBe("hidden");
      expect(await page.evaluate(() => document.body.style.pointerEvents)).not.toBe("none");
      expect(await dock.boundingBox()).toEqual(dockBoxBefore);
      expect(await actionsButton.boundingBox()).toEqual(actionsBoxBefore);

      const actionsBox = (await actionsMenu.boundingBox())!;
      expect(actionsBox.x, `actions menu left at ${width}px`).toBeGreaterThanOrEqual(0);
      expect(actionsBox.x + actionsBox.width, `actions menu right at ${width}px`).toBeLessThanOrEqual(width + 0.5);
      const overflowingItems = await actionsMenu
        .getByRole("menuitem")
        .evaluateAll(items =>
          items.filter(item => item.scrollWidth > item.clientWidth + 1).map(item => item.textContent?.trim())
        );
      expect(overflowingItems, `overflowing menu items at ${width}px`).toEqual([]);

      await page.keyboard.press("Escape");
      await expect(actionsMenu).toBeHidden();
      await page.getByTestId("mobile-items-clear-selection").click();
      await expect(dock).toHaveCount(0);
      await expectNoHorizontalOverflow(page);
    }
  });

  test("keeps mobile layout stable while dialogs are open", async ({ page, baseURL }) => {
    await openLocation(page, baseURL, [1, 2, 3].map(buildItem));
    await page.setViewportSize({ width: 390, height: 844 });
    await page.addStyleTag({ content: "::-webkit-scrollbar { width: 12px !important; }" });

    const snapshot = () =>
      page.evaluate(() => {
        const box = (selector: string) => {
          const element = document.querySelector(selector);
          if (!element) {
            return null;
          }
          const rect = element.getBoundingClientRect();
          return { x: rect.x, y: rect.y, width: rect.width, height: rect.height };
        };
        return {
          toggle: box('[data-testid="item-view-toggle"]'),
          dock: box('[data-testid="mobile-items-dock"]'),
          card: box(".item-card"),
        };
      });

    const beforeSettings = await snapshot();
    await page.getByTestId("mobile-items-menu").click();
    await page.getByTestId("mobile-items-settings").click();
    await expect(page.getByRole("heading", { name: "Настройки таблицы", exact: true })).toBeVisible();
    expect(await snapshot()).toEqual(beforeSettings);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("heading", { name: "Настройки таблицы", exact: true })).toBeHidden();

    await page.getByRole("checkbox", { name: "Выбрать карточку" }).first().click();
    await expect(page.getByTestId("mobile-items-dock")).toBeVisible();
    const beforeEdit = await snapshot();
    await page.getByTestId("mobile-items-actions").click();
    await page.getByRole("menuitem", { name: "Изменить метки", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Изменить данные предмета", exact: true })).toBeVisible();
    expect(await snapshot()).toEqual(beforeEdit);
    await page.getByRole("dialog").getByRole("button", { name: "Close" }).click();
    await expect(page.getByRole("heading", { name: "Изменить данные предмета", exact: true })).toBeHidden();
  });

  test("shows pagination only in the bottom dock for multiple pages", async ({ page, baseURL }) => {
    await openLocation(
      page,
      baseURL,
      Array.from({ length: 13 }, (_, index) => buildItem(index + 1))
    );
    await page.setViewportSize({ width: 390, height: 844 });

    const dock = page.getByTestId("mobile-items-dock");
    await expect(dock).toBeVisible();
    await expect(dock.getByTestId("mobile-items-page")).toHaveText("1 / 2");
    await expect(dock.getByTestId("mobile-items-prev")).toBeDisabled();
    await expect(dock.getByTestId("mobile-items-next")).toBeEnabled();

    await dock.getByTestId("mobile-items-next").click();
    await expect(dock.getByTestId("mobile-items-page")).toHaveText("2 / 2");
    await expect(dock.getByTestId("mobile-items-prev")).toBeEnabled();
    await expect(dock.getByTestId("mobile-items-next")).toBeDisabled();
    await expect(page.getByText("Предмет 13", { exact: true })).toBeVisible();

    await page.setViewportSize({ width: 320, height: 844 });
    await expect(dock.getByTestId("mobile-items-page")).toHaveText("2 / 2");
    await expectNoHorizontalOverflow(page);
  });

  test("switches to table view and selects all from the mobile menu", async ({ page, baseURL }) => {
    await openLocation(page, baseURL, [1, 2, 3].map(buildItem));
    await page.setViewportSize({ width: 390, height: 844 });

    await page.getByTestId("item-view-toggle").getByRole("button", { name: "Таблица" }).click();
    await expect(page.getByRole("table")).toBeVisible();

    await page.getByTestId("mobile-items-menu").click();
    await expect(page.getByTestId("mobile-items-settings")).toBeVisible();
    await page.getByTestId("mobile-items-toggle-all").click();

    const dock = page.getByTestId("mobile-items-dock");
    await expect(dock).toBeVisible();
    await expect(dock.getByTestId("mobile-items-selected-count")).toHaveText("Выбрано: 3");

    await page.getByTestId("mobile-items-clear-selection").click();
    await expect(dock).toHaveCount(0);
    await expectNoHorizontalOverflow(page);
  });

  test("keeps desktop controls and hides the mobile dock", async ({ page, baseURL }) => {
    await openLocation(
      page,
      baseURL,
      Array.from({ length: 13 }, (_, index) => buildItem(index + 1))
    );
    await page.setViewportSize({ width: 1280, height: 800 });

    await expect(page.getByTestId("mobile-items-dock")).toBeHidden();
    await expect(page.getByTestId("mobile-items-menu")).toBeHidden();
    await expect(page.getByText("Выбрано: 0 из 13", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("Выбрано: 0 из 13", { exact: true })).toHaveCount(2);
    await expect(page.getByTestId("item-view-toggle").getByRole("button", { name: "Таблица" })).toBeVisible();
    await expectNoHorizontalOverflow(page);
  });
});
