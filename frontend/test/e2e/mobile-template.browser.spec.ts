import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const templateId = "a639d8a7-d6d6-417a-9bee-a91e21f0d0ee";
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

const template = {
  id: templateId,
  name: "Батарейки AA",
  description: "",
  notes: "",
  defaultName: "Батарейки AA",
  defaultDescription: "Упаковка из 12 штук.",
  defaultQuantity: 1,
  defaultInsured: false,
  defaultLifetimeWarranty: false,
  defaultWarrantyDetails: "",
  defaultManufacturer: "",
  defaultModelNumber: "",
  defaultLocation: null,
  defaultTags: [],
  includeWarrantyFields: false,
  includePurchaseFields: false,
  includeSoldFields: false,
  fields: [],
  createdAt: "2026-12-29T10:00:00Z",
  updatedAt: "2026-12-29T10:00:00Z",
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
      "/api/v1/entity-types": [],
      "/api/v1/entities/tree": [],
      "/api/v1/tags": [],
      "/api/v1/templates": [template],
      [`/api/v1/templates/${templateId}`]: template,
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
    };

    return route.fulfill({ json: responses[path] ?? [] });
  });
}

test.use({ locale: "ru-RU", serviceWorkers: "block" });

test.describe("mobile template detail", () => {
  test("stacks header actions on narrow screens and restores the row on desktop", async ({ page, baseURL }) => {
    await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await page.addInitScript(
      ({ key, value }) => {
        localStorage.setItem(key, JSON.stringify(value));
      },
      { key: preferencesKey, value: { theme: "atlas" } }
    );
    await mockApp(page);
    await page.goto(`/template/${templateId}`);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Батарейки AA");

    const actions = page.getByTestId("template-header-actions");
    const buttons = actions.getByRole("button");
    await expect(buttons).toHaveCount(3);
    await expect(page.getByTestId("template-create-item")).toBeVisible();

    for (const width of [320, 390, 430]) {
      await page.setViewportSize({ width, height: 844 });

      const boxes = [];
      for (let index = 0; index < 3; index += 1) {
        const box = await buttons.nth(index).boundingBox();
        expect(box, `action ${index} at ${width}px`).not.toBeNull();
        boxes.push(box!);
      }

      for (let index = 1; index < boxes.length; index += 1) {
        expect(boxes[index]!.y, `action ${index} top at ${width}px`).toBeGreaterThanOrEqual(
          boxes[index - 1]!.y + boxes[index - 1]!.height - 0.5
        );
      }
      for (const [index, box] of boxes.entries()) {
        expect(Math.abs(box.x - boxes[0]!.x), `action ${index} left at ${width}px`).toBeLessThanOrEqual(1);
        expect(Math.abs(box.width - boxes[0]!.width), `action ${index} width at ${width}px`).toBeLessThanOrEqual(1);
        expect(box.x + box.width, `action ${index} right at ${width}px`).toBeLessThanOrEqual(width);
      }
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
        `no horizontal overflow at ${width}px`
      ).toBe(true);
    }

    await page.setViewportSize({ width: 1280, height: 800 });
    const desktopBoxes = [];
    for (let index = 0; index < 3; index += 1) {
      const box = await buttons.nth(index).boundingBox();
      expect(box).not.toBeNull();
      desktopBoxes.push(box!);
    }
    for (let index = 1; index < desktopBoxes.length; index += 1) {
      expect(Math.abs(desktopBoxes[index]!.y - desktopBoxes[0]!.y)).toBeLessThanOrEqual(1);
    }
  });
});
