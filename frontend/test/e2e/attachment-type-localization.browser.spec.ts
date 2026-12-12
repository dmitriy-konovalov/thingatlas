import { expect, test } from "@playwright/test";
import type { Page, Route } from "@playwright/test";

const itemId = "11111111-1111-4111-8111-111111111111";
const locationId = "22222222-2222-4222-8222-222222222222";
const attachmentId = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const groupId = "00000000-0000-4000-8000-000000000002";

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

const itemType = {
  id: "type-item",
  name: "Item",
  description: "",
  icon: "mdi:package-variant",
  isLocation: false,
  createdAt: "2026-12-10T00:00:00Z",
  updatedAt: "2026-12-10T00:00:00Z",
  defaultTemplateId: "template-item",
  defaultTemplate: { id: "template-item", name: "Item", fields: [] },
};

const locationType = {
  ...itemType,
  id: "type-location",
  name: "Location",
  icon: "mdi:home",
  isLocation: true,
  defaultTemplateId: "template-location",
  defaultTemplate: { id: "template-location", name: "Location", fields: [] },
};

type EditorTarget = {
  id: string;
  path: string;
  isLocation: boolean;
};

const itemTarget: EditorTarget = { id: itemId, path: `/item/${itemId}/edit`, isLocation: false };
const locationTarget: EditorTarget = { id: locationId, path: `/location/${locationId}/edit`, isLocation: true };

const attachmentTitle = "Чек за покупку";

function entityPayload(type: string, target: EditorTarget) {
  return {
    id: target.id,
    name: target.isLocation ? "Фототехника" : "Фотоаппарат",
    description: "",
    quantity: 1,
    insured: false,
    archived: false,
    assetId: "",
    manufacturer: "",
    modelNumber: "",
    notes: "",
    purchaseDate: "2026-01-01",
    purchaseFrom: "",
    purchasePrice: 0,
    lifetimeWarranty: false,
    createdAt: "2026-12-10T00:00:00Z",
    updatedAt: "2026-12-10T00:00:00Z",
    syncChildEntityLocations: false,
    entityType: target.isLocation ? locationType : itemType,
    fields: [],
    tags: [],
    children: [],
    itemCount: 0,
    attachments: [
      {
        id: attachmentId,
        title: attachmentTitle,
        type,
        primary: false,
        mimeType: "image/jpeg",
        path: "",
        createdAt: "2026-12-10T00:00:00Z",
        updatedAt: "2026-12-10T00:00:00Z",
        thumbnail: { id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb" },
      },
    ],
  };
}

type MockOptions = {
  language: "ru" | "en";
  target?: EditorTarget;
  onAttachmentUpdate?: (body: Record<string, unknown>) => void;
};

async function mockApp(page: Page, options: MockOptions) {
  const target = options.target ?? itemTarget;

  await page.route("**/api/v1/**", async (route: Route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const method = route.request().method();

    if (path === "/api/v1/status") {
      return route.fulfill({ json: status });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: { id: "user-1", name: "Тест", email: "test@example.com", defaultGroupId: groupId },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      if (method === "PUT") {
        return route.fulfill({ json: { item: route.request().postDataJSON() } });
      }
      return route.fulfill({ json: { item: { language: options.language } } });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({
        json: {
          id: groupId,
          name: "Моя коллекция",
          currency: "RUB",
          commercialStatus: "active",
          role: "owner",
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [{ id: groupId, name: "Моя коллекция", commercialStatus: "active", role: "owner" }],
      });
    }
    if (path === "/api/v1/entity-types") {
      return route.fulfill({ json: [itemType, locationType] });
    }
    if (path === "/api/v1/tags") {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities/tree") {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items: [], total: 0 } });
    }
    if (path === `/api/v1/entities/${target.id}` && method === "GET") {
      return route.fulfill({ json: entityPayload("receipt", target) });
    }
    if (path === `/api/v1/entities/${target.id}/attachments/${attachmentId}` && method === "PUT") {
      const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>;
      options.onAttachmentUpdate?.(body);
      return route.fulfill({ json: entityPayload(String(body.type), target) });
    }

    return route.fulfill({ json: [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function openAttachmentEditor(page: Page, target: EditorTarget, listTypeLabel: string) {
  await page.goto(target.path);

  const row = page.locator('ul[role="list"] li', { hasText: attachmentTitle });
  await expect(row).toBeVisible({ timeout: 15000 });

  // The list uses the same items.* keys as the editor, so it also guards the
  // existing-record display.
  await expect(row).toContainText(listTypeLabel);

  await row.getByRole("button").last().click();

  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  return dialog;
}

test.describe("Attachment type labels", () => {
  test.use({ serviceWorkers: "block", viewport: { width: 1280, height: 900 } });

  for (const target of [itemTarget, locationTarget]) {
    test(`localizes the ${target.isLocation ? "location" : "item"} editor in Russian and saves the machine type`, async ({
      page,
      baseURL,
    }) => {
      const updates: Record<string, unknown>[] = [];
      await signIn(page, baseURL);
      await mockApp(page, { language: "ru", target, onAttachmentUpdate: body => updates.push(body) });

      const dialog = await openAttachmentEditor(page, target, "Квитанция");

      // The closed trigger keeps the existing record's type, now localized.
      await expect(dialog.getByRole("combobox")).toHaveText("Квитанция");

      await dialog.getByRole("combobox").click();
      for (const label of ["Фото", "Руководство по эксплуатации", "Гарантия", "Вложение", "Квитанция"]) {
        await expect(page.getByRole("option", { name: label, exact: true })).toBeVisible();
      }

      await page.getByRole("option", { name: "Руководство по эксплуатации", exact: true }).click();
      await expect(dialog.getByRole("combobox")).toHaveText("Руководство по эксплуатации");

      await dialog.getByRole("button", { name: "Обновить", exact: true }).click();

      await expect.poll(() => updates.length).toBe(1);
      expect(updates[0]).toEqual({ title: attachmentTitle, type: "manual", primary: false });

      const row = page.locator('ul[role="list"] li', { hasText: attachmentTitle });
      await expect(row).toContainText("Руководство по эксплуатации");
      await expect(dialog).toBeHidden();
    });
  }

  test("localizes the editor in English and keeps the enum value", async ({ page, baseURL }) => {
    const updates: Record<string, unknown>[] = [];
    await signIn(page, baseURL);
    await mockApp(page, { language: "en", onAttachmentUpdate: body => updates.push(body) });

    const dialog = await openAttachmentEditor(page, itemTarget, "Receipt");

    await expect(dialog.getByRole("combobox")).toHaveText("Receipt");

    await dialog.getByRole("combobox").click();
    for (const label of ["Photo", "Manual", "Warranty", "Attachment", "Receipt"]) {
      await expect(page.getByRole("option", { name: label, exact: true })).toBeVisible();
    }

    await page.getByRole("option", { name: "Photo", exact: true }).click();
    await dialog.getByRole("button", { name: "Update", exact: true }).click();

    await expect.poll(() => updates.length).toBe(1);
    expect(updates[0]).toEqual({ title: attachmentTitle, type: "photo", primary: false });
  });

  for (const target of [itemTarget, locationTarget]) {
    test(`re-translates the ${target.isLocation ? "location" : "item"} closed option after the interface language changes`, async ({
      page,
      context,
      baseURL,
    }) => {
      await signIn(page, baseURL);
      await mockApp(page, { language: "ru", target });

      const dialog = await openAttachmentEditor(page, target, "Квитанция");
      await expect(dialog.getByRole("combobox")).toHaveText("Квитанция");

      // Change the language from another tab, the way the language selector
      // does, and keep the open editor in this one.
      const settingsPage = await context.newPage();
      await mockApp(settingsPage, { language: "ru" });
      await settingsPage.goto("/profile");
      await settingsPage.getByRole("main").getByRole("combobox").first().click();
      await settingsPage.getByRole("option", { name: /^Английский \(English\)/u }).click();

      await expect(dialog.getByRole("combobox")).toHaveText("Receipt");

      await dialog.getByRole("combobox").click();
      await expect(page.getByRole("option", { name: "Manual", exact: true })).toBeVisible();

      await settingsPage.close();
    });
  }
});
