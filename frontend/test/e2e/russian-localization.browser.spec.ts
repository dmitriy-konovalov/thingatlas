import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const collection = { id: collectionId, name: "Моя коллекция", commercialStatus: "active", role: "owner" };
const secondCollectionId = "6b9d6c52-1f5e-4a71-9a58-1b6b5f8c2d10";
const secondCollection = {
  id: secondCollectionId,
  name: "Вторая коллекция",
  commercialStatus: "active",
  role: "owner",
};

async function mockHostedApp(
  page: Page,
  options: {
    withCollection?: boolean;
    secondCollection?: boolean;
    buttonText?: string;
    language?: string;
    currency?: string;
  } = {}
) {
  const groupId = options.withCollection ? collectionId : undefined;

  // These checks are about the sign-in screen, not the hosted silent attempt.
  // Suppress the automatic provider round trip so every browser renders the
  // manual sign-in controls consistently.
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });

  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;
    const tenant = route.request().headers()["x-tenant"];
    const group = options.secondCollection && tenant === secondCollectionId ? secondCollection : collection;
    const responses: Record<string, unknown> = {
      "/api/v1/status": {
        cloud: true,
        allowRegistration: false,
        build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
        demo: false,
        health: true,
        labelPrinting: false,
        latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
        message: "",
        oidc: {
          enabled: true,
          allowLocal: false,
          autoRedirect: false,
          buttonText: options.buttonText ?? "Sign in with OIDC",
        },
        title: "ThingAtlas",
        versions: [],
      },
      "/api/v1/users/self": { item: { name: "Тест", email: "test@example.com", defaultGroupId: groupId } },
      "/api/v1/users/self/settings": { item: { language: options.language ?? "ru" } },
      "/api/v1/groups/all": options.withCollection
        ? options.secondCollection
          ? [collection, secondCollection]
          : [collection]
        : [],
      "/api/v1/groups": {
        ...group,
        currency: options.currency ?? "RUB",
      },
      "/api/v1/currencies": [
        { code: "RUB", name: "Russian Ruble", decimals: 2 },
        { code: "USD", name: "US Dollar", decimals: 2 },
      ],
      "/api/v1/group/exports": {
        items: [
          { id: "1", status: "pending", createdAt: "2026-12-10T12:00:00Z" },
          { id: "2", status: "completed", createdAt: "2026-12-10T12:00:00Z", sizeBytes: 2048 },
        ],
      },
    };
    await route.fulfill({ json: responses[path] ?? [] });
  });
}

// The production build registers a PWA service worker. WebKit routes requests
// from it past page.route, which lets mocked API calls reach the real backend.
test.use({ locale: "ru-RU", serviceWorkers: "block" });

test("localizes the default hosted sign-in without claiming registration is disabled", async ({ page }) => {
  await mockHostedApp(page);
  await page.goto("/");

  await expect(page.getByRole("button", { name: "Войти через личный кабинет" })).toBeVisible();
  await expect(page.getByText("Регистрация отключена")).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Атлас вещей", exact: true })).toBeVisible();
  await expect(page).toHaveTitle("Атлас вещей | Домашний инвентарь");
  await page.getByRole("combobox").click();
  await expect(page.getByRole("option", { name: /^Греческий /u })).toBeVisible();
  await expect(page.getByRole("option", { name: /^Английский \(Пиратский\)/u })).toBeVisible();
});

test("keeps an operator-provided sign-in label", async ({ page }) => {
  await mockHostedApp(page, { buttonText: "Войти через Дом ID" });
  await page.goto("/");

  await expect(page.getByRole("button", { name: "Войти через Дом ID" })).toBeVisible();
});

test("shows the Russian product name on the password recovery screens", async ({ page }) => {
  await mockHostedApp(page);

  await page.goto("/forgot-password");
  await expect(page.getByText("Атлас вещей", { exact: true })).toBeVisible();
  await expect(page).toHaveTitle(/^Атлас вещей \| /u);

  await page.goto("/reset-password");
  await expect(page.getByText("Атлас вещей", { exact: true })).toBeVisible();
  await expect(page).toHaveTitle(/^Атлас вещей \| /u);
});

test.describe("signed in to the hosted app", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("shows the supported options on the empty hosted screen", async ({ page }) => {
    await mockHostedApp(page);
    await page.goto("/no-collections");

    await expect(page.getByText(/попросите владельца коллекции прислать вам приглашение/u)).toBeVisible();
    await expect(page.getByRole("button", { name: "Создать новую коллекцию" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Присоединиться к существующей коллекции" })).toHaveCount(0);
  });

  test("shows localized exports without offering to restore or import", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true });
    await page.goto("/collection/tools");

    await expect(page.getByText("Экспорт в CSV", { exact: true })).toBeVisible();
    await expect(page.getByText("Архивы коллекции", { exact: true })).toBeVisible();
    await expect(page.getByRole("cell", { name: "В очереди" })).toBeVisible();
    await expect(page.getByRole("cell", { name: "Готов к скачиванию" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Импортировать инвентарь" })).toHaveCount(0);
    await expect(page.getByText("Восстановить из резервной копии")).toHaveCount(0);
  });

  test("shows the hosted deletion confirmation without the last-member warning", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true });
    await page.goto("/profile");
    await page.getByRole("button", { name: "Удалить профиль в сервисе «Атлас вещей»" }).click();

    await expect(
      page.getByText("Удалить профиль в сервисе «Атлас вещей»? Это действие нельзя отменить.")
    ).toBeVisible();
    await expect(page.getByText(/последний участник/u)).toHaveCount(0);
  });
});

test.describe("format locale follows the interface language", () => {
  test.use({ locale: "en-US" });

  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("keeps Russian dates and sums in a non-Russian browser", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true, currency: "RUB" });

    await page.goto("/collection/tools");
    await expect(page.getByRole("cell", { name: /^\d{2}\.\d{2}\.\d{4}, \d{2}:\d{2}$/u }).first()).toBeVisible();
    await expect(page.getByRole("cell", { name: "2,0 KB", exact: true })).toBeVisible();

    await page.goto("/collection/settings");
    const example = page.getByText(/^Пример:/u);
    await expect(example).toContainText(/1\s*000,00\s*₽/u);
    await expect(example).not.toContainText("RUB");
  });

  test("keeps the personal format override across a collection switch", async ({ page }) => {
    await page.addInitScript(
      ({ id }) => {
        localStorage.setItem(
          "homebox/preferences/location",
          JSON.stringify({ language: "ru", overrideFormatLocale: "en-US", collectionId: id })
        );
      },
      { id: collectionId }
    );
    await mockHostedApp(page, { withCollection: true, secondCollection: true, currency: "RUB" });

    await page.goto("/collection/settings");
    await expect(page.getByText(/^Пример:/u)).toContainText("RUB 1,000.00");

    await page.getByRole("combobox", { name: "Выбрать коллекцию" }).click();
    await page.getByRole("option", { name: /Вторая коллекция/u }).click();

    await expect(page).toHaveURL(/\/collection\/settings/u);
    await expect(page.getByText(/^Пример:/u)).toContainText("RUB 1,000.00");
  });

  test("lets an explicit personal format override win over the interface language", async ({ page }) => {
    await page.addInitScript(
      ({ id }) => {
        localStorage.setItem(
          "homebox/preferences/location",
          JSON.stringify({ language: "ru", overrideFormatLocale: "en-US", collectionId: id })
        );
      },
      { id: collectionId }
    );
    await mockHostedApp(page, { withCollection: true, currency: "RUB" });

    await page.goto("/collection/tools");
    await expect(
      page.getByRole("cell", { name: /^\d{1,2}\/\d{1,2}\/\d{4}, \d{1,2}:\d{2}\s?[AP]M$/u }).first()
    ).toBeVisible();

    await page.goto("/collection/settings");
    const example = page.getByText(/^Пример:/u);
    await expect(example).toContainText("RUB 1,000.00");
  });
});

test.describe("English interface", () => {
  test.use({ locale: "en-US" });

  test("keeps the English product name", async ({ page }) => {
    await mockHostedApp(page, { language: "en" });
    await page.goto("/");

    await expect(page.getByRole("heading", { name: "ThingAtlas", exact: true })).toBeVisible();
    await expect(page).toHaveTitle("ThingAtlas | Organize and Tag Your Stuff");
  });

  test("keeps English dates and sums", async ({ page, context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await mockHostedApp(page, { withCollection: true, language: "en", currency: "RUB" });

    await page.goto("/collection/tools");
    await expect(
      page.getByRole("cell", { name: /^\d{1,2}\/\d{1,2}\/\d{4}, \d{1,2}:\d{2}\s?[AP]M$/u }).first()
    ).toBeVisible();
    await expect(page.getByRole("cell", { name: "2.0 KB", exact: true })).toBeVisible();

    await page.goto("/collection/settings");
    await expect(page.getByText(/^Example:/u)).toContainText("RUB 1,000.00");
  });
});
