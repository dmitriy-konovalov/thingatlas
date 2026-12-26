import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";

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

type MockOptions = {
  closure?: { state: string } | null;
  commercialStatus?: string;
  cloud?: boolean;
  settings?: Record<string, unknown>;
  onSettingsPut?: (body: Record<string, unknown>) => void;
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
    insured: true,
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

async function mockApp(page: Page, options: MockOptions = {}) {
  const commercialStatus = options.commercialStatus ?? "active";

  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      return route.fulfill({ json: { ...status, cloud: options.cloud ?? false } });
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
      if (route.request().method() === "PUT") {
        const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>;
        options.onSettingsPut?.(body);
        return route.fulfill({ json: { item: body } });
      }
      return route.fulfill({ json: { item: { language: "ru", ...options.settings } } });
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
          closure: options.closure ?? undefined,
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
            closure: options.closure ?? undefined,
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

/**
 * The deployment mode normally arrives in the SPA response cookie. The local
 * backend serves this suite in self-hosted mode, so a hosted scenario overrides
 * only the hint the pre-render bootstrap reads.
 */
async function hintHostedDeployment(page: Page, recordThemeClasses = false) {
  await page.addInitScript(
    ({ record }) => {
      const descriptor = Object.getOwnPropertyDescriptor(Document.prototype, "cookie");
      if (descriptor?.get && descriptor.set) {
        Object.defineProperty(document, "cookie", {
          configurable: true,
          get: () => "thingatlas-deployment=hosted; " + descriptor.get!.call(document),
          set: (value: string) => descriptor.set!.call(document, value),
        });
      }

      if (record) {
        const applied: string[] = [];
        (window as unknown as { __appliedThemeClasses: string[] }).__appliedThemeClasses = applied;
        const capture = () => {
          const classes = document.documentElement?.className ?? "";
          if (classes) applied.push(classes);
        };
        capture();
        const root = document.documentElement;
        if (root) {
          new MutationObserver(capture).observe(root, { attributes: true, attributeFilter: ["class"] });
        }
      }
    },
    { record: recordThemeClasses }
  );
}

async function seedPreferences(page: Page, preferences: Record<string, unknown>) {
  // Do not reset the seed on reloads: the scenario itself may save a new pick.
  await page.addInitScript(
    ({ key, value }) => {
      if (!localStorage.getItem(key)) {
        localStorage.setItem(key, JSON.stringify(value));
      }
    },
    {
      key: preferencesKey,
      value: preferences,
    }
  );
}

async function storedTheme(page: Page) {
  return page.evaluate(key => JSON.parse(localStorage.getItem(key) ?? "{}").theme ?? null, preferencesKey);
}

/** The brand sign belongs to the app header, so no sidebar variant may carry it. */
async function expectUnbrandedSidebar(sidebar: Locator) {
  await expect(sidebar.locator("[data-testid='brand-logo']")).toHaveCount(0);
  await expect(sidebar.getByRole("link", { name: "Главная" })).toHaveAttribute("href", "/home");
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

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/search?q=фотоаппарат", { waitUntil: "domcontentloaded" });
    await expect(
      page.locator(".item-card").filter({ hasText: "Фотоаппарат с длинным адресом" }).locator(".item-location-badge")
    ).toBeVisible({ timeout: 15000 });

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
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

  test("puts the quantity once on the search card cover", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/search?q=фотоаппарат");

      const photoCard = page
        .locator(".item-card")
        .filter({ has: page.getByRole("heading", { name: "Фотоаппарат", exact: true }) });
      const placeholderCard = page
        .locator(".item-card")
        .filter({ has: page.getByRole("heading", { name: "Фотоаппарат без фото", exact: true }) });
      const addressCard = page
        .locator(".item-card")
        .filter({ has: page.getByRole("heading", { name: "Фотоаппарат с длинным адресом", exact: true }) });

      await expect(photoCard.getByTestId("item-quantity-badge")).toHaveText("1", { timeout: 15000 });
      await expect(photoCard.getByTestId("card-placeholder")).toHaveCount(0);
      await expect(placeholderCard.getByTestId("item-quantity-badge")).toHaveText("2");
      await expect(placeholderCard.getByTestId("card-placeholder")).toBeVisible();
      await expect(addressCard.getByTestId("item-quantity-badge")).toHaveText("1");

      for (const card of [photoCard, placeholderCard, addressCard]) {
        const placement = await card.evaluate(element => {
          const box = (selector: string) => element.querySelector(selector)?.getBoundingClientRect() ?? null;
          const overlaps = (a: DOMRect | null, b: DOMRect | null) =>
            !!a && !!b && a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
          const cover = box("[data-testid='item-card-cover']");
          const badge = box("[data-testid='item-quantity-badge']");
          return {
            badgeCount: element.querySelectorAll("[data-testid='item-quantity-badge']").length,
            badgeInsideCover:
              !!cover &&
              !!badge &&
              badge.left >= cover.left &&
              badge.right <= cover.right + 1 &&
              badge.top >= cover.top &&
              badge.bottom <= cover.bottom + 1,
            badgeInTopRight: !!cover && !!badge && cover.right - badge.right <= 12 && badge.top - cover.top <= 12,
            badgeCoversCheckbox: overlaps(badge, box("[role='checkbox']")),
            badgeCoversAddress: overlaps(badge, box(".item-location-badge")),
          };
        });

        expect(placement.badgeCount).toBe(1);
        expect(placement.badgeInsideCover).toBe(true);
        expect(placement.badgeInTopRight).toBe(true);
        expect(placement.badgeCoversCheckbox).toBe(false);
        expect(placement.badgeCoversAddress).toBe(false);
      }

      // The status icons stay, and a card without statuses renders no empty row.
      await expect(placeholderCard.getByTestId("item-card-status")).toBeVisible();
      await expect(photoCard.getByTestId("item-card-status")).toHaveCount(0);
      await expect(addressCard.getByTestId("item-card-status")).toHaveCount(0);

      // The badge sits inside the card link, so the card still opens the item.
      await expect
        .poll(() =>
          photoCard
            .getByTestId("item-quantity-badge")
            .evaluate(element => element.closest("a")?.getAttribute("href") ?? null)
        )
        .toBe("/item/11111111-1111-4111-8111-111111111111");
    }

    // The table keeps showing the quantity in its own column.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/search?q=фотоаппарат");
    await page.getByTestId("item-view-toggle").getByRole("button", { name: "Таблица" }).click();

    const table = page.locator("table");
    await expect(table).toBeVisible({ timeout: 15000 });
    const quantityRow = table.getByRole("row").filter({ hasText: "Фотоаппарат без фото" });
    await expect(quantityRow.getByRole("cell", { name: "2", exact: true })).toBeVisible();

    // The badge sits inside the card link, so clicking it still opens the item.
    await page.getByTestId("item-view-toggle").getByRole("button", { name: "Карточка" }).click();
    const photoCard = page
      .locator(".item-card")
      .filter({ has: page.getByRole("heading", { name: "Фотоаппарат", exact: true }) });
    await photoCard.getByTestId("item-quantity-badge").click();
    await expect(page).toHaveURL(/\/item\/11111111-1111-4111-8111-111111111111$/);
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

  test("uses the Atlas info color for collection notices", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await page.addInitScript(key => {
      localStorage.setItem(key, JSON.stringify({ theme: "atlas" }));
    }, preferencesKey);
    await mockApp(page, { commercialStatus: "inactive" });

    await page.goto("/profile");

    const notice = page.getByTestId("collection-access-notice");
    await expect(notice).toBeVisible({ timeout: 15000 });
    const info = notice.getByTestId("collection-status-indicator");
    await expect(info).toContainText("Доступ приостановлен");
    await expect.poll(async () => info.evaluate(el => getComputedStyle(el).color)).toBe("rgb(40, 91, 149)");
    await expect
      .poll(async () => notice.evaluate(el => getComputedStyle(el).backgroundColor))
      .toBe("rgb(228, 239, 251)");
  });

  test("uses the Atlas danger color for a closed collection", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await page.addInitScript(key => {
      localStorage.setItem(key, JSON.stringify({ theme: "atlas" }));
    }, preferencesKey);
    await mockApp(page, { commercialStatus: "active", closure: { state: "expired" } });

    await page.goto("/profile");

    const notice = page.getByTestId("collection-access-notice");
    await expect(notice).toBeVisible({ timeout: 15000 });
    const danger = notice.getByTestId("collection-status-indicator");
    await expect(danger).toContainText("Коллекция закрыта");
    await expect.poll(async () => danger.evaluate(el => getComputedStyle(el).color)).toBe("rgb(163, 36, 36)");
  });

  test("starts a hosted deployment in Atlas from the first paint", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await hintHostedDeployment(page, true);
    await mockApp(page, { cloud: true });

    await page.goto("/search?q=фотоаппарат");

    await expect(page.locator(".item-card").first()).toBeVisible({ timeout: 15000 });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "atlas");
    await expect(page.locator("html")).toHaveClass(/theme-atlas/);

    const applied = await page.evaluate(
      () => (window as unknown as { __appliedThemeClasses: string[] }).__appliedThemeClasses
    );
    expect(applied.some(classes => classes.split(/\s+/).includes("theme-homebox"))).toBe(false);
    expect(await storedTheme(page)).toBeNull();
  });

  test("keeps a saved theme in a hosted deployment and persists a new pick", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await hintHostedDeployment(page, true);
    await seedPreferences(page, { theme: "homebox" });
    await mockApp(page, { cloud: true });

    await page.goto("/profile");
    await expect(page.locator("html")).toHaveClass(/theme-homebox/);
    const applied = await page.evaluate(
      () => (window as unknown as { __appliedThemeClasses: string[] }).__appliedThemeClasses
    );
    expect(applied.some(classes => classes.split(/\s+/).includes("theme-atlas"))).toBe(false);

    await page.locator("[data-set-theme='night']").click();
    await expect(page.locator("html")).toHaveClass(/theme-night/);
    expect(await storedTheme(page)).toBe("night");

    await page.reload();
    await expect(page.locator("html")).toHaveClass(/theme-night/);
    expect(await storedTheme(page)).toBe("night");
  });

  test("keeps a theme saved in synchronized settings ahead of the deployment default", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await hintHostedDeployment(page);
    await mockApp(page, { cloud: true, settings: { theme: "night" } });

    await page.goto("/profile");

    await expect(page.locator("html")).toHaveClass(/theme-night/, { timeout: 15000 });
    expect(await storedTheme(page)).toBe("night");
  });

  test("keeps HomeBox as the self-hosted default", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page, { cloud: false });

    await page.goto("/search?q=фотоаппарат");

    await expect(page.locator(".item-card").first()).toBeVisible({ timeout: 15000 });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "homebox");
    await expect(page.locator("html")).toHaveClass(/theme-homebox/);

    const deployment = (await page.context().cookies()).find(cookie => cookie.name === "thingatlas-deployment");
    expect(deployment?.value).toBe("self-hosted");
  });

  test("keeps the branded header artwork and favicon while the sidebar stays unbranded", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    await page.goto("/search?q=фотоаппарат");
    await expect(page.locator(".app-header")).toBeVisible({ timeout: 15000 });

    const headerLogo = page.locator(".app-header [data-testid='brand-logo']:visible");
    await expect(headerLogo).toHaveAttribute("src", /\/logo-full-inverse\.svg$/);
    await expect(headerLogo).toHaveAttribute("alt", "Атлас вещей");

    const sidebar = page.locator("[data-sidebar='sidebar']");
    await expect(sidebar).toBeVisible();
    await expectUnbrandedSidebar(sidebar);

    await page.getByRole("main").getByRole("button", { name: "Toggle Sidebar" }).click();
    await expect(page.locator("[data-state='collapsed'] [data-sidebar='sidebar']")).toBeVisible();
    await expectUnbrandedSidebar(page.locator("[data-sidebar='sidebar']"));

    await expect(page.locator("link[rel='icon']")).toHaveAttribute("href", "/favicon-address.svg");

    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.locator(".app-header [data-testid='brand-logo']:visible")).toHaveAttribute(
      "src",
      /\/mark-inverse\.svg$/
    );

    await page.locator(".app-header").getByRole("button", { name: "Toggle Sidebar" }).click();
    const mobileSidebar = page.locator("[data-sidebar='sidebar'][data-mobile='true']");
    await expect(mobileSidebar).toBeVisible();
    await expectUnbrandedSidebar(mobileSidebar);

    // The sheet must not keep the gap left by the removed logo block.
    const mobileSidebarHeader = mobileSidebar.locator("[data-sidebar='header']");
    await expect(mobileSidebarHeader).toBeVisible();
    const headerGaps = await mobileSidebarHeader.evaluate(element => {
      const children = [...element.children] as HTMLElement[];
      const gaps: number[] = [];
      for (let index = 1; index < children.length; index += 1) {
        const previous = children[index - 1]!.getBoundingClientRect();
        const current = children[index]!.getBoundingClientRect();
        gaps.push(current.top - previous.bottom);
      }
      return gaps;
    });
    expect(Math.max(...headerGaps)).toBeLessThanOrEqual(8);
    // No direct child may re-create the removed size-24 (96px) logo block.
    const tallestChild = await mobileSidebarHeader.evaluate(element =>
      Math.max(...[...element.children].map(child => child.getBoundingClientRect().height))
    );
    expect(tallestChild).toBeLessThan(96);

    for (const asset of [
      "/favicon-address.svg",
      "/logo-full.svg",
      "/logo-full-inverse.svg",
      "/mark-color.svg",
      "/mark-inverse.svg",
      "/card-placeholder.svg",
      "/card-placeholder-inverse.svg",
    ]) {
      const response = await page.request.get(asset);
      expect(response.status(), asset).toBe(200);
      expect(response.headers()["content-type"], asset).toContain("image/svg+xml");
    }
  });

  test("shows the colour artwork on a light header surface", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "wireframe" });
    await mockApp(page);

    await page.goto("/search?q=фотоаппарат");
    await expect(page.locator(".app-header")).toBeVisible({ timeout: 15000 });
    await expect(page.locator(".app-header [data-testid='brand-logo']:visible")).toHaveAttribute(
      "src",
      /\/logo-full\.svg$/
    );
  });

  test("uses the branded cover placeholder and keeps the address readable", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/search?q=фотоаппарат");
      await expect(page.locator(".item-card").first()).toBeVisible({ timeout: 15000 });

      const photoCard = page
        .locator(".item-card")
        .filter({ has: page.getByRole("heading", { name: "Фотоаппарат", exact: true }) });
      await expect(photoCard.locator("img[src*='/attachments/']").first()).toBeVisible();
      await expect(photoCard.getByTestId("card-placeholder")).toHaveCount(0);

      const emptyCard = page
        .locator(".item-card")
        .filter({ has: page.getByRole("heading", { name: "Фотоаппарат с длинным адресом", exact: true }) });
      const placeholder = emptyCard.getByTestId("card-placeholder");
      await expect(placeholder).toBeVisible();
      await expect(placeholder).toHaveAttribute("src", /\/card-placeholder\.svg$/);
      await expect(placeholder).toHaveAttribute("alt", "");
      await expect(placeholder).toHaveAttribute("aria-hidden", "true");

      const address = emptyCard.locator(".item-location-badge");
      await expect(address).toBeVisible();
      await expect(address).toContainText("Дом › Шкаф › Верхняя полка › Контейнер с фототехникой");

      const addressInsideCard = await address.evaluate(element => {
        const addressBox = element.getBoundingClientRect();
        const cardBox = element.closest(".item-card")?.getBoundingClientRect();
        if (!cardBox) return false;
        return (
          addressBox.left >= cardBox.left &&
          addressBox.right <= cardBox.right + 1 &&
          addressBox.top >= cardBox.top &&
          addressBox.bottom <= cardBox.bottom
        );
      });
      expect(addressInsideCard).toBe(true);

      const noHorizontalOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= document.documentElement.clientWidth
      );
      expect(noHorizontalOverflow).toBe(true);
    }
  });

  test("uses the inverse cover placeholder on a dark theme", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "night" });
    await mockApp(page);

    await page.goto("/search?q=фотоаппарат");
    const emptyCard = page
      .locator(".item-card")
      .filter({ has: page.getByRole("heading", { name: "Фотоаппарат с длинным адресом", exact: true }) });

    await expect(emptyCard.getByTestId("card-placeholder")).toHaveAttribute("src", /\/card-placeholder-inverse\.svg$/);
  });

  test("replaces the sidebar with a horizontal navigation on the phone", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/search?q=фотоаппарат");
    const mobileNav = page.getByTestId("mobile-navigation");
    await expect(mobileNav).toBeVisible({ timeout: 15000 });
    await expect(mobileNav.getByRole("link", { name: "Главная" })).toBeVisible();
    await expect(mobileNav.getByRole("link", { name: "Места хранения" })).toBeVisible();
    await expect(mobileNav.getByRole("link", { name: "Поиск" })).toBeVisible();

    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(mobileNav).toBeHidden();
  });

  test("keeps the item view toggle inside the phone width", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await seedPreferences(page, { theme: "atlas" });
    await mockApp(page);

    for (const viewport of [
      { width: 390, height: 844 },
      { width: 1280, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await page.goto("/search?q=фотоаппарат");
      const toggle = page.getByTestId("item-view-toggle");
      await expect(toggle).toBeVisible({ timeout: 15000 });

      const fits = await toggle.evaluate((element, width) => {
        const box = element.getBoundingClientRect();
        const group = element.querySelector("[role='group'], .inline-flex") ?? element;
        const groupBox = group.getBoundingClientRect();
        return box.left >= 0 && box.right <= width + 1 && groupBox.right <= width + 1;
      }, viewport.width);
      expect(fits).toBe(true);

      const noHorizontalOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= document.documentElement.clientWidth
      );
      expect(noHorizontalOverflow).toBe(true);
    }
  });
});
