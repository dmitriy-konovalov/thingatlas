import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";

const entityId = "11111111-1111-4111-8111-111111111111";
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

const entity = {
  id: entityId,
  name: "Фотоаппарат",
  description: "Зеркальный фотоаппарат",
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

const locationEntity = {
  ...entity,
  id: locationId,
  name: "Шкаф",
  entityType: { ...entityType, name: "Location", isLocation: true },
};

async function mockApp(page: Page) {
  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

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
      [`/api/v1/entities/${entityId}`]: entity,
      [`/api/v1/entities/${locationId}`]: locationEntity,
    };

    if (path === "/api/v1/entities") {
      const query = url.searchParams.get("q");
      return route.fulfill({ json: { items: query ? [entity] : [], total: query ? 1 : 0 } });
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

// The scanner only needs camera permission to resolve; the decoders are not
// exercised by these checks. Replace the whole mediaDevices getter after load:
// patching the browser's MediaDevices object is not reliable across engines,
// and a running permission prompt would leave the dialog closed.
async function stubCamera(page: Page) {
  await page.evaluate(() => {
    const mediaDevices = {
      getUserMedia: async () => ({ getTracks: () => [] }),
      enumerateDevices: async () => [],
    };
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      get: () => mediaDevices,
    });
  });
}

type HeaderControls = {
  menu: Locator;
  brand: Locator;
  field: Locator;
  search: Locator;
  scanner: Locator;
};

type ControlBox = NonNullable<Awaited<ReturnType<Locator["boundingBox"]>>>;

function headerControls(page: Page): HeaderControls {
  const header = page.locator(".app-header");
  return {
    menu: header.locator("[data-sidebar='trigger']"),
    brand: header.locator("[data-testid='brand-logo']:visible"),
    field: header.getByRole("searchbox", { name: "Поиск" }),
    search: header.getByRole("button", { name: "Поиск" }),
    scanner: header.getByRole("button", { name: "Сканер" }),
  };
}

test.use({ locale: "ru-RU", serviceWorkers: "block" });

test.describe("mobile header", () => {
  test("keeps the menu, sign, search field, search, and scanner in one row", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page);

    for (const scenario of [
      { theme: "atlas", displayLegacyHeader: false },
      { theme: "homebox", displayLegacyHeader: true },
    ]) {
      await seedPreferences(page, scenario);
      await page.goto("/search?q=фотоаппарат");
      await expect(page.locator(".app-header")).toBeVisible({ timeout: 15000 });
      await expect(page.locator("html")).toHaveClass(new RegExp(`theme-${scenario.theme}`));

      // The legacy navigation mode is the only one that adds the scanner to
      // the sidebar; assert the preference actually reached the layout.
      if (scenario.displayLegacyHeader) {
        await headerControls(page).menu.click();
        await expect(page.locator("[data-sidebar='sidebar']").getByRole("button", { name: "Сканер" })).toBeVisible();
        await page.keyboard.press("Escape");
        await expect(page.locator("[data-sidebar='sidebar']")).toBeHidden();
      }

      for (const width of [320, 390, 430]) {
        await page.setViewportSize({ width, height: 844 });

        const controls = headerControls(page);
        const boxes: Partial<Record<keyof HeaderControls, ControlBox>> = {};
        for (const name of Object.keys(controls) as (keyof HeaderControls)[]) {
          await expect(controls[name]).toBeVisible();
          const box = await controls[name].boundingBox();
          expect(box, `${name} at ${width}px`).not.toBeNull();
          boxes[name] = box!;
        }
        const headerBox = (await page.locator(".app-header").boundingBox())!;

        // All five controls share the header band.
        for (const [name, box] of Object.entries(boxes)) {
          expect(box.y, `${name} top at ${width}px`).toBeGreaterThanOrEqual(headerBox.y - 0.5);
          expect(box.y + box.height, `${name} bottom at ${width}px`).toBeLessThanOrEqual(
            headerBox.y + headerBox.height + 0.5
          );
          expect(box.x, `${name} left at ${width}px`).toBeGreaterThanOrEqual(headerBox.x - 0.5);
          expect(box.x + box.width, `${name} right at ${width}px`).toBeLessThanOrEqual(
            headerBox.x + headerBox.width + 0.5
          );
        }

        // The controls do not overlap and the field keeps a usable width.
        const ordered = Object.values(boxes).sort((a, b) => a.x - b.x);
        for (let index = 1; index < ordered.length; index += 1) {
          expect(ordered[index]!.x, `gap before control ${index} at ${width}px`).toBeGreaterThanOrEqual(
            ordered[index - 1]!.x + ordered[index - 1]!.width - 1
          );
        }
        expect(boxes.field!.width, `search field width at ${width}px`).toBeGreaterThanOrEqual(80);

        // Touch targets stay at the iOS minimum on phones.
        for (const name of ["menu", "search", "scanner"] as const) {
          expect(boxes[name]!.width, `${name} tap width at ${width}px`).toBeGreaterThanOrEqual(44);
          expect(boxes[name]!.height, `${name} tap height at ${width}px`).toBeGreaterThanOrEqual(44);
        }

        expect(
          await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
          `no horizontal scroll at ${width}px`
        ).toBe(true);

        // Pinned edit panels offset from this variable, so it must match the
        // rendered header height.
        const height = await page.evaluate(() => {
          const root = getComputedStyle(document.documentElement);
          const rem = parseFloat(root.fontSize);
          return {
            header: document.querySelector(".app-header")!.getBoundingClientRect().height,
            variable: parseFloat(root.getPropertyValue("--header-height-mobile")) * rem,
          };
        });
        expect(height.header, `header height at ${width}px`).toBeCloseTo(height.variable, 0);
      }
    }
  });

  test("keeps the location header actions in one row", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    await page.goto(`/location/${locationId}`);
    const actions = page.getByTestId("location-header-actions");
    await expect(actions).toBeVisible({ timeout: 15000 });
    const buttons = actions.locator("button");
    await expect(buttons).toHaveCount(6);
    for (const name of [
      "Скачать этикетку",
      "Печать из браузера",
      "Показать QR-код",
      "Создать предмет",
      "Редактировать",
      "Удалить",
    ]) {
      await expect(actions.getByRole("button", { name, exact: true })).toBeVisible();
    }

    for (const width of [320, 390, 430]) {
      await page.setViewportSize({ width, height: 844 });

      const boxes: ControlBox[] = [];
      for (let index = 0; index < 6; index += 1) {
        const button = buttons.nth(index);
        await expect(button).toBeVisible();
        const box = await button.boundingBox();
        expect(box, `action ${index} at ${width}px`).not.toBeNull();
        boxes.push(box!);
      }

      const actionsBox = (await actions.boundingBox())!;
      expect(actionsBox.height, `action row height at ${width}px`).toBeLessThanOrEqual(40);

      for (const [index, box] of boxes.entries()) {
        expect(Math.abs(box.y - boxes[0]!.y), `action ${index} top at ${width}px`).toBeLessThanOrEqual(1);
        expect(box.y + box.height, `action ${index} bottom at ${width}px`).toBeCloseTo(
          boxes[0]!.y + boxes[0]!.height,
          0
        );
        expect(box.x, `action ${index} left at ${width}px`).toBeGreaterThanOrEqual(actionsBox.x - 0.5);
        expect(box.x + box.width, `action ${index} right at ${width}px`).toBeLessThanOrEqual(
          actionsBox.x + actionsBox.width + 0.5
        );
      }

      const ordered = [...boxes].sort((a, b) => a.x - b.x);
      for (let index = 1; index < ordered.length; index += 1) {
        expect(ordered[index]!.x, `gap before action ${index} at ${width}px`).toBeGreaterThanOrEqual(
          ordered[index - 1]!.x + ordered[index - 1]!.width - 1
        );
      }

      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
        `no horizontal scroll at ${width}px`
      ).toBe(true);
    }

    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(buttons).toHaveCount(7);
    await expect(actions.getByRole("button", { name: "Этикетки" })).toBeVisible();
  });

  test("opens the menu, searches from the keyboard and the button, and opens the scanner", async ({
    page,
    baseURL,
  }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    await page.goto("/search?q=фотоаппарат");
    await expect(page.locator(".app-header")).toBeVisible({ timeout: 15000 });

    await headerControls(page).menu.click();
    await expect(page.locator("[data-sidebar='sidebar']")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator("[data-sidebar='sidebar']")).toBeHidden();

    await stubCamera(page);
    await headerControls(page).scanner.click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(page.getByRole("dialog").getByText("Сканер", { exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();

    const field = headerControls(page).field;
    await field.fill("молоток");
    await field.press("Enter");
    await expect(page).toHaveURL(/\/search\?q=/u);
    await expect.poll(async () => new URL(page.url()).searchParams.get("q")).toBe("молоток");
    await expect(page.locator(".item-card").first()).toBeVisible({ timeout: 15000 });

    await field.fill("отвёртка");
    await expect(field).toHaveValue("отвёртка");
    await headerControls(page).search.click();
    await expect(page).toHaveURL(/\/search\?q=/u);
    await expect.poll(async () => new URL(page.url()).searchParams.get("q")).toBe("отвёртка");
  });

  test("keeps the sticky edit toolbar below the header while scrolling", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    for (const scenario of [
      { theme: "atlas", displayLegacyHeader: false },
      { theme: "homebox", displayLegacyHeader: true },
    ]) {
      await seedPreferences(page, scenario);

      for (const editPath of [`/item/${entityId}/edit`, `/location/${locationId}/edit`]) {
        await page.goto(editPath);
        const header = page.locator(".app-header");
        await expect(header).toBeVisible({ timeout: 15000 });
        await expect(page.locator("html")).toHaveClass(new RegExp(`theme-${scenario.theme}`));
        await expect(page.getByRole("textbox", { name: /Название/ }).first()).toBeVisible();

        const toolbar = page.locator("section.relative > div.sticky").first();
        await expect(toolbar.getByRole("button", { name: "Сохранить" })).toBeVisible();
        await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
        await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);

        const headerBox = (await header.boundingBox())!;
        const toolbarBox = (await toolbar.boundingBox())!;
        expect(toolbarBox.y, `toolbar below header on ${editPath}`).toBeGreaterThanOrEqual(
          headerBox.y + headerBox.height - 1
        );
      }
    }
  });
});
