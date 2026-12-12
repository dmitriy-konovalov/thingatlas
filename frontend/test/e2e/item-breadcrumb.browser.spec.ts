import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { EntityPathType } from "../../lib/api/types/data-contracts";
import type { EntityPath } from "../../lib/api/types/data-contracts";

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

const itemId = "6f1c1a52-4a09-4b7e-9d0b-1f2a3b4c5d6e";
const itemName = "Фигурка Тоторо";

type PathSegment = Pick<EntityPath, "id" | "name" | "type">;

const item = {
  id: itemId,
  name: itemName,
  description: "",
  quantity: 1,
  entityType: { id: "type-item", name: "Item", isLocation: false },
  fields: [],
  attachments: [],
  tags: [],
  children: [],
  createdAt: "2026-12-01T10:00:00Z",
  updatedAt: "2026-12-01T10:00:00Z",
};

async function mockApp(page: Page, fullpath: PathSegment[]) {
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
    if (path === `/api/v1/entities/${itemId}/path`) {
      return route.fulfill({ json: fullpath });
    }
    if (path === `/api/v1/entities/${itemId}`) {
      return route.fulfill({ json: item });
    }
    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items: [], total: 0 } });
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
          commercialStatus: "active",
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [
          {
            id: "00000000-0000-4000-8000-000000000002",
            name: "Моя коллекция",
            commercialStatus: "active",
          },
        ],
      });
    }

    return route.fulfill({ json: [] });
  });
}

async function openItem(page: Page, baseURL: string | undefined, fullpath: PathSegment[]) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  await mockApp(page, fullpath);
  await page.goto(`/item/${itemId}`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(itemName);
}

test.describe("item route above the title", () => {
  test.use({ serviceWorkers: "block" });

  test("keeps ancestors in order as links and leaves out the open item", async ({ page, baseURL }) => {
    const ancestors: PathSegment[] = [
      { id: "loc-house", name: "Дом", type: EntityPathType.EntityPathTypeLocation },
      { id: "loc-cabinet", name: "Шкаф", type: EntityPathType.EntityPathTypeLocation },
      { id: "loc-shelf", name: "Верхняя полка", type: EntityPathType.EntityPathTypeLocation },
    ];

    await openItem(page, baseURL, [
      ...ancestors,
      { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem },
    ]);

    const breadcrumb = page.getByRole("navigation", { name: "breadcrumb" });
    await expect(breadcrumb).toBeVisible();

    const links = breadcrumb.getByRole("link");
    await expect(links).toHaveCount(ancestors.length);
    await expect(links).toHaveText(ancestors.map(ancestor => ancestor.name));

    const segments = breadcrumb.locator("li:not([role='presentation'])");
    await expect(segments).toHaveText(ancestors.map(ancestor => ancestor.name));

    for (const [index, ancestor] of ancestors.entries()) {
      await expect(links.nth(index)).toHaveAttribute("href", `/${ancestor.type}/${ancestor.id}`);
    }

    // One separator between visible segments, none after the last one.
    await expect(breadcrumb.locator("[role='presentation']")).toHaveCount(ancestors.length - 1);
    await expect(breadcrumb).not.toContainText(itemName);
  });

  test("shows a single ancestor as a link without a trailing separator", async ({ page, baseURL }) => {
    const ancestor: PathSegment = { id: "loc-house", name: "Дом", type: EntityPathType.EntityPathTypeLocation };

    await openItem(page, baseURL, [ancestor, { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem }]);

    const breadcrumb = page.getByRole("navigation", { name: "breadcrumb" });
    await expect(breadcrumb).toBeVisible();

    const links = breadcrumb.getByRole("link");
    await expect(links).toHaveCount(1);
    await expect(links).toHaveText([ancestor.name]);
    await expect(links).toHaveAttribute("href", `/${ancestor.type}/${ancestor.id}`);
    await expect(breadcrumb.locator("[role='presentation']")).toHaveCount(0);
    await expect(breadcrumb).not.toContainText(itemName);
  });

  test("shows no route for an item without ancestors", async ({ page, baseURL }) => {
    await openItem(page, baseURL, [{ id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem }]);

    await expect(page.getByRole("navigation", { name: "breadcrumb" })).toHaveCount(0);
  });

  test("keeps an ancestor that shares the open item's name", async ({ page, baseURL }) => {
    const ancestors: PathSegment[] = [
      { id: "loc-house", name: "Дом", type: EntityPathType.EntityPathTypeLocation },
      { id: "loc-other", name: itemName, type: EntityPathType.EntityPathTypeLocation },
    ];

    await openItem(page, baseURL, [
      ...ancestors,
      { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem },
    ]);

    const breadcrumb = page.getByRole("navigation", { name: "breadcrumb" });
    const links = breadcrumb.getByRole("link");
    await expect(links).toHaveText(ancestors.map(ancestor => ancestor.name));
    await expect(links.nth(1)).toHaveAttribute("href", `/location/${ancestors[1]!.id}`);
  });
});
