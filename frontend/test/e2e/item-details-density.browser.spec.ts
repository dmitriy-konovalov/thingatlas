import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";

const itemId = "11111111-1111-4111-8111-111111111111";
const locationId = "44444444-4444-4444-8444-444444444444";

const labels = {
  quantity: "Количество",
  serialNumber: "Серийный номер",
  modelNumber: "Номер модели",
  manufacturer: "Производитель",
  notes: "Заметки",
  assetId: "Инвентарный номер",
  kit: "Комплектация",
  condition: "Состояние",
  attachment: "Документация",
  purchasedFrom: "Продавец",
  lifetimeWarranty: "Пожизненная гарантия",
  soldTo: "Покупатель",
  userName: "Имя",
};

const longFieldValue =
  "Полный комплект: камера, объектив, две батареи, зарядное устройство, ремень и жёсткий кейс для транспортировки. " +
  "Все элементы проверены и работают исправно.";

const notes = [
  "Корпус без сколов и царапин.",
  "Объектив обслуживался в сервисном центре.",
  "Кейс хранится отдельно на верхней полке.",
].join("\n\n");

type MockItem = {
  id: string;
  name: string;
  quantity: number;
  [key: string]: unknown;
};

function makeItem(): MockItem {
  return {
    id: itemId,
    name: "Фотоаппарат",
    quantity: 1,
    archived: false,
    assetId: "000-001",
    attachments: [
      {
        id: "attachment-manual",
        type: "manual",
        title: "Инструкция",
        path: "manuals/manual.pdf",
        mimeType: "application/pdf",
        primary: false,
        createdAt: "2026-01-01T00:00:00Z",
        updatedAt: "2026-01-01T00:00:00Z",
      },
    ],
    children: [],
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    description: "",
    entityType: { id: "type-item", name: "Item", isLocation: false },
    fields: [
      {
        id: "field-kit",
        name: "Комплектация",
        textValue: longFieldValue,
        numberValue: 0,
        booleanValue: false,
        type: "text",
      },
      {
        id: "field-condition",
        name: "Состояние",
        textValue: "Отличное",
        numberValue: 0,
        booleanValue: false,
        type: "text",
      },
    ],
    imageId: null,
    insured: false,
    itemCount: 0,
    lifetimeWarranty: false,
    location: null,
    locationId: null,
    manufacturer: "Canon",
    modelNumber: "EOS 5D",
    notes,
    parent: null,
    purchaseDate: "2026-01-01T00:00:00Z",
    purchaseFrom: "Фотомагазин",
    purchasePrice: 120000,
    serialNumber: "SN-123456",
    soldDate: null,
    soldNotes: "",
    soldPrice: 0,
    soldTo: "",
    syncChildEntityLocations: false,
    tags: [],
    thumbnailId: null,
    totalPrice: 120000,
    warrantyDetails: "",
    warrantyExpires: null,
  };
}

function makeLocation() {
  return {
    id: locationId,
    name: "Шкаф",
    description: "",
    notes,
    attachments: [],
    children: [],
    tags: [],
    itemCount: 0,
    entityType: { id: "type-location", name: "Location", isLocation: true },
    fields: [
      {
        id: "field-shelf",
        name: "Полки",
        textValue: "Пять",
        numberValue: 0,
        booleanValue: false,
        type: "text",
      },
    ],
  };
}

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

async function mockItemApp(page: Page) {
  const state = { item: makeItem() };

  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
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
    if (path === "/api/v1/groups") {
      return route.fulfill({
        json: {
          id: "00000000-0000-4000-8000-000000000002",
          name: "Моя коллекция",
          currency: "RUB",
          commercialStatus: "active",
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [{ id: "00000000-0000-4000-8000-000000000002", name: "Моя коллекция", commercialStatus: "active" }],
      });
    }
    if (path === `/api/v1/entities/${locationId}`) {
      return route.fulfill({ json: makeLocation() });
    }
    if (path === `/api/v1/entities/${itemId}`) {
      if (request.method() === "PATCH") {
        const body = (request.postDataJSON() ?? {}) as Partial<MockItem>;
        state.item = { ...state.item, ...body };
        return route.fulfill({ json: state.item });
      }
      return route.fulfill({ json: state.item });
    }
    if (path === `/api/v1/entities/${itemId}/path`) {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities/tree") {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items: [], total: 0 } });
    }

    return route.fulfill({ json: [] });
  });

  return state;
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

function rowByLabel(page: Page, label: string): Locator {
  return page.getByTestId("details-row").filter({ has: page.locator("dt", { hasText: label }) });
}

async function verticalPadding(row: Locator) {
  return row.evaluate(element => {
    const style = getComputedStyle(element);
    return { top: style.paddingTop, bottom: style.paddingBottom };
  });
}

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test.describe("Item view details density", () => {
  test.use({ serviceWorkers: "block", viewport: { width: 390, height: 844 } });

  test("compacts item detail rows on phones without clipping content", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockItemApp(page);

    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });

    for (const viewport of [
      { width: 320, height: 800 },
      { width: 390, height: 844 },
    ]) {
      await page.setViewportSize(viewport);

      const quantityRow = rowByLabel(page, labels.quantity);
      await expect(quantityRow).toBeVisible({ timeout: 15000 });

      for (const label of [
        labels.quantity,
        labels.serialNumber,
        labels.modelNumber,
        labels.manufacturer,
        labels.purchasedFrom,
        labels.lifetimeWarranty,
        labels.soldTo,
      ]) {
        const row = rowByLabel(page, label);
        await expect(row, label).toHaveCount(1);
        await expect.poll(() => verticalPadding(row), { message: label }).toEqual({ top: "8px", bottom: "8px" });
      }

      const firstField = await rowByLabel(page, labels.serialNumber).boundingBox();
      const secondField = await rowByLabel(page, labels.modelNumber).boundingBox();
      expect(firstField).not.toBeNull();
      expect(secondField).not.toBeNull();
      expect(secondField!.y - (firstField!.y + firstField!.height)).toBeLessThanOrEqual(1);

      const longField = rowByLabel(page, labels.kit);
      await expect(longField).toBeVisible();
      await expect(longField).toContainText("Все элементы проверены и работают исправно.");
      const longValueClipped = await longField
        .locator("dd span.break-all")
        .first()
        .evaluate(element => {
          return element.scrollHeight > element.clientHeight + 1 || element.scrollWidth > element.clientWidth + 1;
        });
      expect(longValueClipped, "the long custom field must not clip").toBe(false);

      const notesRow = rowByLabel(page, labels.notes);
      await expect(notesRow).toContainText("Кейс хранится отдельно на верхней полке.");
      const notesBox = await notesRow.boundingBox();
      const nextRowBox = await rowByLabel(page, labels.assetId).boundingBox();
      expect(notesBox).not.toBeNull();
      expect(nextRowBox).not.toBeNull();
      expect(notesBox!.y + notesBox!.height).toBeLessThanOrEqual(nextRowBox!.y + 1);

      const attachmentRow = rowByLabel(page, labels.attachment);
      await expect(attachmentRow).toBeVisible();
      await expect
        .poll(() => verticalPadding(attachmentRow), { message: "attachments keep the previous density" })
        .toEqual({
          top: "16px",
          bottom: "16px",
        });

      const quantityButtons = quantityRow.getByRole("button");
      await expect(quantityButtons).toHaveCount(2);
      for (const button of await quantityButtons.all()) {
        await expect(button).toBeVisible();
        await expect(button).toBeEnabled();
      }

      const showEmpty = page.getByRole("switch").first();
      await expect(showEmpty).toBeVisible();
      await expect(showEmpty).toBeEnabled();

      await expectNoHorizontalOverflow(page);
    }

    const quantityRow = rowByLabel(page, labels.quantity);
    const patchRequest = page.waitForRequest(
      request => request.method() === "PATCH" && new URL(request.url()).pathname === `/api/v1/entities/${itemId}`
    );
    await quantityRow.getByRole("button").nth(1).click();
    const patched = await patchRequest;
    expect(patched.postDataJSON()).toMatchObject({ quantity: 2 });
    await expect(quantityRow).toContainText("2");

    const showEmpty = page.getByRole("switch").first();
    const initiallyChecked = await showEmpty.getAttribute("aria-checked");
    await showEmpty.click();
    await expect(showEmpty).not.toHaveAttribute("aria-checked", initiallyChecked ?? "true");
  });

  test("keeps the details controls on one row on phones", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockItemApp(page);

    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });

    for (const viewport of [
      { width: 320, height: 800 },
      { width: 390, height: 844 },
      { width: 416, height: 930 },
    ]) {
      await page.setViewportSize(viewport);

      const controls = page.getByTestId("details-controls");
      await expect(controls).toBeVisible({ timeout: 15000 });
      const titleToggle = page.locator('button:has(h3:has-text("Подробности"))');
      const switchControl = controls.getByRole("switch");
      const copyButton = controls.getByRole("button", { name: "Скопировать ссылку" });
      await expect(titleToggle).toBeVisible();
      await expect(switchControl).toBeVisible();
      await expect(copyButton).toBeVisible();

      const boxes = await Promise.all([
        titleToggle.boundingBox(),
        switchControl.boundingBox(),
        copyButton.boundingBox(),
      ]);
      for (const box of boxes) {
        expect(box, `controls must be measurable at ${viewport.width}px`).not.toBeNull();
      }
      const centers = boxes.map(box => box!.y + box!.height / 2);
      expect(Math.max(...centers) - Math.min(...centers), `single row at ${viewport.width}px`).toBeLessThanOrEqual(4);
      const rowTop = Math.min(...boxes.map(box => box!.y));
      const rowBottom = Math.max(...boxes.map(box => box!.y + box!.height));
      expect(rowBottom - rowTop, `no wrapped controls at ${viewport.width}px`).toBeLessThanOrEqual(44);
      await expectNoHorizontalOverflow(page);
    }
  });

  test("keeps the previous detail row padding on desktop", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockItemApp(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/item/${itemId}`);

    const quantityRow = rowByLabel(page, labels.quantity);
    await expect(quantityRow).toBeVisible({ timeout: 15000 });

    for (const label of [
      labels.quantity,
      labels.serialNumber,
      labels.modelNumber,
      labels.kit,
      labels.attachment,
      labels.purchasedFrom,
      labels.lifetimeWarranty,
      labels.soldTo,
    ]) {
      const row = rowByLabel(page, label);
      await expect(row, label).toHaveCount(1);
      await expect.poll(() => verticalPadding(row), { message: label }).toEqual({ top: "16px", bottom: "16px" });
    }

    const display = await quantityRow.evaluate(element => getComputedStyle(element).display);
    expect(display).toBe("grid");
  });

  test("keeps the regular detail row padding on profile and location pages", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockItemApp(page);
    await page.setViewportSize({ width: 390, height: 844 });

    await page.goto("/profile");
    const userNameRow = rowByLabel(page, labels.userName);
    await expect(userNameRow).toBeVisible({ timeout: 15000 });
    // Hydration can replace the prerendered row once after it becomes visible.
    await expect
      .poll(() => verticalPadding(rowByLabel(page, labels.userName)))
      .toEqual({ top: "16px", bottom: "16px" });

    await page.goto(`/location/${locationId}`);
    const locationNotesRow = rowByLabel(page, labels.notes);
    await expect(locationNotesRow).toBeVisible({ timeout: 15000 });
    await expect.poll(() => verticalPadding(rowByLabel(page, labels.notes))).toEqual({ top: "16px", bottom: "16px" });
  });
});
