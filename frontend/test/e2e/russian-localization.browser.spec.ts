import { Buffer } from "node:buffer";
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
const itemId = "0d6a5c11-4c7b-4f0e-9a2d-3f8b7e6c5a41";
const item = {
  id: itemId,
  name: "Тестовый предмет",
  quantity: 1,
  archived: false,
  assetId: "",
  attachments: [],
  children: [],
  createdAt: "2026-12-10T12:00:00Z",
  updatedAt: "2026-12-10T12:00:00Z",
  description: "",
  entityType: { id: "type-item", name: "Item", isLocation: false },
  fields: [],
  insured: false,
  itemCount: 0,
  lifetimeWarranty: false,
  manufacturer: "",
  modelNumber: "",
  notes: "",
  purchaseDate: "",
  purchaseFrom: "",
  purchasePrice: 0,
  serialNumber: "",
  soldDate: "",
  soldNotes: "",
  soldPrice: 0,
  soldTo: "",
  syncChildEntityLocations: false,
  tags: [],
  totalPrice: 0,
  warrantyDetails: "",
  warrantyExpires: "",
};

const defaultUsage = {
  limitsActive: true,
  collectionPlaces: { used: 0, limit: 2 },
  items: { used: 0, limit: 100 },
  attachmentBytes: { used: 0, limit: 1048576 },
};

type ItemOverrides = Partial<{
  archived: boolean;
  insured: boolean;
  lifetimeWarranty: boolean;
  warrantyExpires: string;
  fields: Array<Record<string, unknown>>;
}>;

function buildItem(id: string, overrides: ItemOverrides = {}) {
  return {
    id,
    name: "Пылесос",
    description: "",
    assetId: "000-001",
    quantity: 1,
    archived: false,
    insured: true,
    lifetimeWarranty: true,
    warrantyExpires: "",
    warrantyDetails: "",
    purchaseFrom: "",
    purchasePrice: 0,
    purchaseDate: "",
    soldTo: "",
    soldPrice: 0,
    soldDate: "",
    soldNotes: "",
    notes: "",
    manufacturer: "",
    modelNumber: "",
    serialNumber: "",
    attachments: [],
    children: [],
    fields: [],
    tags: [],
    entityType: null,
    syncChildEntityLocations: false,
    totalPrice: 0,
    itemCount: 0,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

const allTrueItemId = "3c2f3a5e-4b1d-4c6a-9e8f-0a1b2c3d4e5f";
const allFalseItemId = "7d4e5f60-1a2b-4c3d-8e9f-1b2c3d4e5f60";

const allTrueItem = buildItem(allTrueItemId, {
  fields: [
    {
      id: "1e2f3a4b-5c6d-4e7f-8a9b-0c1d2e3f4a5b",
      name: "Комментарий",
      type: "text",
      textValue: "Yes",
      numberValue: 0,
      booleanValue: false,
    },
  ],
});

// A valid expiry keeps the warranty section visible while lifetimeWarranty is false.
const allFalseItem = buildItem(allFalseItemId, {
  archived: true,
  insured: false,
  lifetimeWarranty: false,
  warrantyExpires: "2027-05-01T00:00:00Z",
});

async function mockHostedApp(
  page: Page,
  options: {
    withCollection?: boolean;
    secondCollection?: boolean;
    buttonText?: string;
    language?: string;
    currency?: string;
    usage?: unknown;
    cabinetHomeUrl?: string;
    apiResponses?: Record<string, unknown>;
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
    const url = new URL(route.request().url());
    const path = url.pathname;
    const tenant = route.request().headers()["x-tenant"];
    const group = options.secondCollection && tenant === secondCollectionId ? secondCollection : collection;

    if (path === "/api/v1/entities" && url.searchParams.has("parentIds")) {
      await route.fulfill({ json: { items: [], total: 0 } });
      return;
    }
    const responses: Record<string, unknown> = {
      "/api/v1/status": {
        cloud: true,
        allowRegistration: false,
        build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
        cabinet: options.cabinetHomeUrl
          ? { homeUrl: options.cabinetHomeUrl, passwordUrl: `${options.cabinetHomeUrl}/password` }
          : undefined,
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
      "/api/v1/users/self/commercial-usage": { item: options.usage ?? defaultUsage },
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
      [`/api/v1/entities/${itemId}`]: item,
      [`/api/v1/entities/${itemId}/path`]: [],
      "/api/v1/group/exports": {
        items: [
          { id: "1", status: "pending", createdAt: "2026-12-10T12:00:00Z" },
          { id: "2", status: "completed", createdAt: "2026-12-10T12:00:00Z", sizeBytes: 2048 },
        ],
      },
    };

    if (options.apiResponses) {
      Object.assign(responses, options.apiResponses);
    }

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
    await expect(page.getByText("Места коллекций: занято 0 из 2, свободно 2.")).toBeVisible();
    await expect(page.getByRole("button", { name: "Создать новую коллекцию" })).toBeEnabled();
    await expect(page.getByRole("button", { name: "Присоединиться к существующей коллекции" })).toHaveCount(0);
  });

  test("explains the exhausted collection limit in Russian", async ({ page }) => {
    await mockHostedApp(page, {
      cabinetHomeUrl: "https://cabinet.example.test/account",
      usage: {
        limitsActive: true,
        collectionPlaces: { used: 2, limit: 2 },
        items: { used: 4, limit: 10 },
        attachmentBytes: { used: 512, limit: 1024 },
      },
    });
    await page.goto("/no-collections");

    const notice = page.getByTestId("no-collections-places-exhausted");
    await expect(notice).toContainText("Свободных мест для коллекций нет: занято 2 из 2.");
    await expect(notice).toContainText("проверьте тариф в личном кабинете");
    await expect(page.getByTestId("no-collections-cabinet-link")).toHaveAttribute(
      "href",
      "https://cabinet.example.test/account"
    );
    await expect(page.getByRole("button", { name: "Создать новую коллекцию" })).toBeDisabled();
  });

  test("shows localized hosted import, exports and owner restore", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true });
    await page.goto("/collection/tools");

    await expect(page.getByText("Импорт и экспорт CSV", { exact: true })).toBeVisible();
    await expect(page.getByText("Архивы коллекции", { exact: true })).toBeVisible();
    await expect(page.getByRole("cell", { name: "В очереди" })).toBeVisible();
    await expect(page.getByRole("cell", { name: "Готов к скачиванию" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Импортировать инвентарь" }).first()).toBeVisible();
    await expect(page.getByText("Восстановить из резервной копии", { exact: true })).toBeVisible();
    await expect(page.getByTestId("restore-upload")).toContainText("Выбрать ZIP-архив");
    await page.getByTestId("restore-file-input").setInputFiles({
      name: "backup.zip",
      mimeType: "application/zip",
      buffer: Buffer.from("PK-restore"),
    });
    await expect(page.getByText("Сохранять исходные идентификаторы", { exact: true })).toBeVisible();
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

test.describe("maintenance section naming", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("shows «Обслуживание» in the sidebar, heading, title and mobile navigation", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true });
    await page.goto("/maintenance");

    await expect(page.locator('a[href="/maintenance"]:visible').first()).toContainText("Обслуживание");
    await expect(page.getByRole("heading", { name: "Обслуживание", exact: true })).toBeVisible();
    await expect(page).toHaveTitle("Атлас вещей | Обслуживание");

    await page.setViewportSize({ width: 390, height: 844 });
    const mobileNav = page.getByTestId("mobile-navigation");
    await expect(mobileNav).toBeVisible();
    await expect(mobileNav.getByRole("link", { name: "Обслуживание", exact: true })).toHaveAttribute(
      "href",
      "/maintenance"
    );
  });

  test("shows «Обслуживание» on the item tab", async ({ page }) => {
    await mockHostedApp(page, { withCollection: true });
    await page.goto(`/item/${itemId}`);

    const tab = page.locator(`a[href="/item/${itemId}/maintenance"]`);
    await expect(tab).toHaveText("Обслуживание");
    await expect(tab).toHaveAttribute("href", `/item/${itemId}/maintenance`);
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

test.describe("item detail boolean values", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  async function setLocationPreferences(page: Page, preferences: Record<string, unknown>) {
    await page.addInitScript(value => {
      localStorage.setItem("homebox/preferences/location", JSON.stringify(value));
    }, preferences);
  }

  async function openItem(page: Page, item: ReturnType<typeof buildItem>, language: string) {
    // Hide empty fields so the checks also prove the values are not mistaken
    // for empty content.
    await setLocationPreferences(page, { showEmpty: false, language, collectionId });
    await mockHostedApp(page, {
      withCollection: true,
      language,
      apiResponses: {
        [`/api/v1/entities/${item.id}`]: item,
        [`/api/v1/entities/${item.id}/path`]: [],
        "/api/v1/entities": { items: [], page: 1, pageSize: 12, total: 0, totalPrice: 0 },
      },
    });
    await page.goto(`/item/${item.id}`);
  }

  function detailRow(page: Page, label: string) {
    return page.locator("dl > div").filter({ hasText: label });
  }

  const cases = [
    {
      language: "ru",
      yes: "Да",
      no: "Нет",
      labels: {
        insured: "Застраховано",
        archived: "В архиве",
        lifetime: "Пожизненная гарантия",
        custom: "Комментарий",
      },
    },
    {
      language: "en",
      yes: "Yes",
      no: "No",
      labels: { insured: "Insured", archived: "Archived", lifetime: "Lifetime Warranty", custom: "Комментарий" },
    },
  ] as const;

  for (const { language, yes, no, labels } of cases) {
    test(`renders true built-in values in ${language}`, async ({ page }) => {
      await openItem(page, allTrueItem, language);

      await expect(detailRow(page, labels.insured).locator("dd")).toHaveText(yes);
      await expect(detailRow(page, labels.archived).locator("dd")).toHaveText(no);
      await expect(detailRow(page, labels.lifetime).locator("dd")).toHaveText(yes);

      // Arbitrary user text is data, not a translated label.
      await expect(detailRow(page, labels.custom).locator("dd")).toHaveText("Yes");

      // showEmpty is off, so an empty built-in field stays hidden.
      await expect(page.getByText(language === "ru" ? "Серийный номер" : "Serial Number", { exact: true })).toHaveCount(
        0
      );
    });

    test(`renders false built-in values and keeps the warranty visible in ${language}`, async ({ page }) => {
      await openItem(page, allFalseItem, language);

      await expect(detailRow(page, labels.insured).locator("dd")).toHaveText(no);
      await expect(detailRow(page, labels.archived).locator("dd")).toHaveText(yes);
      await expect(detailRow(page, labels.lifetime).locator("dd")).toHaveText(no);
      await expect(detailRow(page, language === "ru" ? "Срок гарантии истекает" : "Warranty Expires")).toBeVisible();
    });
  }
});
