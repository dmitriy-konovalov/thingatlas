import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const collection = { id: collectionId, name: "Моя коллекция", commercialStatus: "active", role: "owner" };

async function mockHostedApp(page: Page, options: { withCollection?: boolean; buttonText?: string } = {}) {
  const groupId = options.withCollection ? collectionId : undefined;

  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;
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
      "/api/v1/users/self/settings": { item: { language: "ru" } },
      "/api/v1/groups/all": options.withCollection ? [collection] : [],
      "/api/v1/group/exports": {
        items: [
          { id: "1", status: "pending", createdAt: "2026-12-10T00:00:00Z" },
          { id: "2", status: "completed", createdAt: "2026-12-10T00:00:00Z", sizeBytes: 2048 },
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
  await expect(page).toHaveTitle("ThingAtlas | Домашний инвентарь");
  await page.getByRole("combobox").click();
  await expect(page.getByRole("option", { name: /^Греческий /u })).toBeVisible();
  await expect(page.getByRole("option", { name: /^Английский \(Пиратский\)/u })).toBeVisible();
});

test("keeps an operator-provided sign-in label", async ({ page }) => {
  await mockHostedApp(page, { buttonText: "Войти через Дом ID" });
  await page.goto("/");

  await expect(page.getByRole("button", { name: "Войти через Дом ID" })).toBeVisible();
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
    await page.getByRole("button", { name: "Удалить профиль ThingAtlas" }).click();

    await expect(page.getByText("Удалить профиль в ThingAtlas? Это действие нельзя отменить.")).toBeVisible();
    await expect(page.getByText(/последний участник/u)).toHaveCount(0);
  });
});
