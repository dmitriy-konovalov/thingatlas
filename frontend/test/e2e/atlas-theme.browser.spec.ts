import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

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

const items = [
  {
    id: "11111111-1111-4111-8111-111111111111",
    name: "Фотоаппарат",
    quantity: 1,
    imageId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    entityType: { id: "type-item", name: "Item", isLocation: false },
    parent: { id: "loc-cabinet", name: "Контейнер с фототехникой" },
    tags: [],
    description: "Зеркальный фотоаппарат",
  },
  {
    id: "22222222-2222-4222-8222-222222222222",
    name: "Фотоаппарат без фото",
    quantity: 2,
    entityType: { id: "type-item", name: "Item", isLocation: false },
    tags: [],
    description: "",
  },
  {
    id: "33333333-3333-4333-8333-333333333333",
    name: "Фотоаппарат с длинным адресом",
    quantity: 1,
    entityType: { id: "type-item", name: "Item", isLocation: false },
    parent: {
      id: "loc-shelf",
      name: "Дом › Шкаф › Верхняя полка › Контейнер с фототехникой",
    },
    tags: [],
    description: "",
  },
];

async function mockApp(page: Page, options: { commercialStatus?: string } = {}) {
  const commercialStatus = options.commercialStatus ?? "active";

  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      return route.fulfill({ json: status });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: {
            id: "00000000-0000-4000-8000-000000000001",
            name: "Demo",
            email: "demo@example.com",
            defaultGroupId: "00000000-0000-4000-8000-000000000002",
          },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      return route.fulfill({ json: { item: { language: "ru" } } });
    }
    if (path === "/api/v1/entities" && url.searchParams.get("isLocation") === "true") {
      return route.fulfill({ json: { items: [] } });
    }
    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items, total: items.length } });
    }
    if (path === "/api/v1/entities/tree") {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({
        json: {
          id: "00000000-0000-4000-8000-000000000002",
          name: "Моя коллекция",
          currency: "RUB",
          commercialStatus,
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [
          {
            id: "00000000-0000-4000-8000-000000000002",
            name: "Моя коллекция",
            commercialStatus,
          },
        ],
      });
    }

    return route.fulfill({ json: [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

test.describe("Atlas theme", () => {
  test.use({ serviceWorkers: "block", viewport: { width: 1280, height: 800 } });

  test("is offered in the picker and survives a reload", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page);

    await page.goto("/profile");

    const atlas = page.locator("[data-set-theme='atlas']");
    await expect(atlas).toBeVisible({ timeout: 15000 });
    await atlas.click();

    await expect(page.locator("html")).toHaveAttribute("data-theme", "atlas");
    await expect(page.locator("html")).toHaveClass(/theme-atlas/);
    await expect
      .poll(async () => page.evaluate(key => JSON.parse(localStorage.getItem(key) ?? "{}").theme, preferencesKey))
      .toBe("atlas");

    await page.reload();

    await expect(page.locator("html")).toHaveAttribute("data-theme", "atlas");
    await expect(page.locator("html")).toHaveClass(/theme-atlas/);
  });

  test("renders the Atlas palette on search cards at phone and desktop widths", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await page.addInitScript(key => {
      localStorage.setItem(key, JSON.stringify({ theme: "atlas" }));
    }, preferencesKey);
    await mockApp(page);

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/search?q=фотоаппарат");
      await expect(page.getByText("Фотоаппарат с длинным адресом")).toBeVisible({ timeout: 15000 });
      await expect(page.getByText("Дом › Шкаф › Верхняя полка › Контейнер с фототехникой")).toBeVisible({
        timeout: 15000,
      });

      const palette = await page.evaluate(() => {
        const card = document.querySelector(".item-card");
        const address = document.querySelector(".item-location-badge");
        const header = document.querySelector(".app-header");
        const workspace = document.querySelector("main");
        return {
          pageBackground: getComputedStyle(document.body).backgroundColor,
          workspaceBackground: workspace ? getComputedStyle(workspace).backgroundColor : null,
          cardBackground: card ? getComputedStyle(card).backgroundColor : null,
          cardBorder: card ? getComputedStyle(card).borderTopColor : null,
          addressBackground: address ? getComputedStyle(address).backgroundColor : null,
          headerBackground: header ? getComputedStyle(header).backgroundColor : null,
        };
      });

      expect(palette.pageBackground).toBe("rgb(244, 248, 253)");
      expect(palette.workspaceBackground).toBe("rgb(220, 233, 247)");
      expect(palette.cardBackground).toBe("rgb(244, 248, 253)");
      expect(palette.cardBorder).toBe("rgb(199, 215, 231)");
      expect(palette.addressBackground).toBe("rgb(244, 248, 253)");
      expect(palette.headerBackground).toBe("rgb(48, 79, 115)");

      const noHorizontalOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= document.documentElement.clientWidth
      );
      expect(noHorizontalOverflow).toBe(true);

      const addressInsideCard = await page.evaluate(() => {
        const addressElement = document.querySelector(".item-location-badge");
        const address = addressElement?.getBoundingClientRect();
        const card = addressElement?.closest(".item-card")?.getBoundingClientRect();
        if (!address || !card) return false;
        return (
          address.left >= card.left &&
          address.right <= card.right + 1 &&
          address.top >= card.top &&
          address.bottom <= card.bottom
        );
      });
      expect(addressInsideCard).toBe(true);
    }
  });

  test("keeps action, field, focus, error, disabled, and selected states on the Atlas palette", async ({
    page,
    baseURL,
  }) => {
    await signIn(page, baseURL);
    await page.addInitScript(key => {
      localStorage.setItem(key, JSON.stringify({ theme: "atlas" }));
    }, preferencesKey);
    await mockApp(page);

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/search?q=фотоаппарат");

      const searchButton = page.locator("main button.h-12");
      await expect(searchButton).toBeVisible({ timeout: 15000 });

      await expect
        .poll(async () => searchButton.evaluate(el => getComputedStyle(el).backgroundColor))
        .toBe("rgb(40, 91, 149)");

      await searchButton.hover();
      await expect
        .poll(async () => searchButton.evaluate(el => getComputedStyle(el).backgroundColor))
        .toBe("rgb(31, 76, 125)");

      await page.mouse.down();
      await expect
        .poll(async () => searchButton.evaluate(el => getComputedStyle(el).backgroundColor))
        .toBe("rgb(23, 61, 102)");
      await page.mouse.up();

      const searchInput = page.locator("main input.h-12");
      await expect
        .poll(async () => searchInput.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(95, 130, 171)");
      await expect.poll(async () => searchInput.evaluate(el => getComputedStyle(el).color)).toBe("rgb(32, 55, 82)");

      await searchInput.hover();
      await expect
        .poll(async () => searchInput.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(74, 107, 145)");

      await searchInput.focus();
      await expect
        .poll(async () => searchInput.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(40, 91, 149)");

      await searchInput.evaluate(el => el.setAttribute("aria-invalid", "true"));
      await expect
        .poll(async () => searchInput.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(163, 36, 36)");
      await searchInput.evaluate(el => el.removeAttribute("aria-invalid"));

      await searchButton.evaluate(el => el.setAttribute("disabled", ""));
      await expect
        .poll(async () => searchButton.evaluate(el => getComputedStyle(el).backgroundColor))
        .toBe("rgb(231, 238, 246)");
      await expect.poll(async () => searchButton.evaluate(el => getComputedStyle(el).color)).toBe("rgb(90, 111, 135)");
      await searchButton.evaluate(el => el.removeAttribute("disabled"));

      const firstCard = page.locator(".item-card").first();
      await firstCard.hover();
      await expect
        .poll(async () => firstCard.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(95, 130, 171)");

      await expect
        .poll(async () => page.locator(".app-header").evaluate(el => getComputedStyle(el).color))
        .toBe("rgb(194, 220, 247)");

      if (viewport.width >= 768) {
        const navLink = page.locator('[data-sidebar="menu-button"]:not(.nav-active):not(.bg-primary)').first();
        await expect(navLink).toBeVisible({ timeout: 15000 });
        await navLink.hover();
        await expect
          .poll(async () => navLink.evaluate(el => getComputedStyle(el).backgroundColor))
          .toBe("rgb(61, 95, 135)");
      }

      await page.locator(".item-card [role='checkbox']").first().click();
      await expect(firstCard).toHaveClass(/item-card-selected/);
      await expect
        .poll(async () => firstCard.evaluate(el => getComputedStyle(el).borderTopColor))
        .toBe("rgb(40, 91, 149)");
    }
  });

  test("uses the Atlas status text and background pairs", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await page.addInitScript(key => {
      localStorage.setItem(key, JSON.stringify({ theme: "atlas" }));
    }, preferencesKey);
    await mockApp(page, { commercialStatus: "inactive" });

    await page.goto("/profile");

    const badge = page.getByTestId("collection-status-badge");
    await expect(badge).toBeVisible({ timeout: 15000 });
    await expect.poll(async () => badge.evaluate(el => getComputedStyle(el).color)).toBe("rgb(163, 36, 36)");
    await expect
      .poll(async () => badge.evaluate(el => getComputedStyle(el).backgroundColor))
      .toBe("rgb(251, 232, 232)");
  });
});
