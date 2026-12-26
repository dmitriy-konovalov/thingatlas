import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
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
  archived: false,
  insured: false,
  assetId: "",
  serialNumber: "",
  modelNumber: "",
  manufacturer: "",
  notes: "",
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

type Box = { x: number; y: number; width: number; height: number };

async function boundingBoxOf(locator: Locator): Promise<Box> {
  const box = await locator.boundingBox();
  expect(box, "expected the element to have a layout box").not.toBeNull();
  return box!;
}

function boxesOverlap(a: Box, b: Box) {
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
}

async function firstLineBoxOf(locator: Locator): Promise<Box> {
  const box = await locator.evaluate(element => {
    const range = document.createRange();
    range.selectNodeContents(element);
    const rect = Array.from(range.getClientRects()).find(rect => rect.width > 0 && rect.height > 0);
    return rect ? { x: rect.x, y: rect.y, width: rect.width, height: rect.height } : null;
  });
  expect(box, "expected the element to have a text line").not.toBeNull();
  return box!;
}

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

// Against the pre-fix markup with only these test ids added, this check fails:
// the text column starts below the icon instead of beside its first line.
async function expectHeaderKeepsIconBesideFirstLine(page: Page, firstAncestor?: PathSegment) {
  const header = page.getByTestId("entity-header");
  const icon = header.getByTestId("entity-header-icon");
  await expect(icon).toBeVisible();

  const breadcrumb = header.getByRole("navigation", { name: "breadcrumb" });
  const firstLine = firstAncestor
    ? breadcrumb.getByRole("link", { name: firstAncestor.name, exact: true }).first()
    : header.getByRole("heading", { level: 1 });
  await expect(firstLine).toBeVisible();

  const iconBox = await boundingBoxOf(icon);
  const firstLineBox = await firstLineBoxOf(firstLine);

  expect(iconBox.width, "the icon keeps its size").toBe(48);
  expect(iconBox.x + iconBox.width, "the icon stays left of the text").toBeLessThanOrEqual(firstLineBox.x);
  expect(iconBox.y, "the icon starts no lower than the first text line").toBeLessThanOrEqual(firstLineBox.y + 1);
  expect(iconBox.y + iconBox.height, "the icon covers the first text line").toBeGreaterThanOrEqual(
    firstLineBox.y + firstLineBox.height - 1
  );

  const textBox = await boundingBoxOf(textColumnOf(icon));
  const actionsBox = await boundingBoxOf(header.getByTestId("entity-header-actions"));
  expect(boxesOverlap(textBox, actionsBox), "the text and the actions do not overlap").toBe(false);

  await expectNoHorizontalOverflow(page);
}

function textColumnOf(icon: Locator) {
  return icon.locator("xpath=following-sibling::div[1]");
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

const longRoute: PathSegment[] = [
  { id: "loc-house", name: "Дом", type: EntityPathType.EntityPathTypeLocation },
  { id: "loc-cabinet", name: "Шкаф", type: EntityPathType.EntityPathTypeLocation },
  { id: "loc-shelf", name: "Верхняя полка", type: EntityPathType.EntityPathTypeLocation },
];

const phoneWidths = [320, 390, 430];

test.describe("item header layout", () => {
  test.use({ serviceWorkers: "block" });

  for (const route of [
    { name: "a short route", ancestors: longRoute.slice(0, 1) },
    { name: "a long route", ancestors: longRoute },
    { name: "no route", ancestors: [] },
  ]) {
    test(`keeps the icon beside the first line for ${route.name}`, async ({ page, baseURL }) => {
      await openItem(page, baseURL, [
        ...route.ancestors,
        { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem },
      ]);

      for (const width of phoneWidths) {
        await page.setViewportSize({ width, height: 844 });
        await expectHeaderKeepsIconBesideFirstLine(page, route.ancestors[0]);

        const breadcrumb = page.getByRole("navigation", { name: "breadcrumb" });
        if (route.ancestors.length > 0) {
          const links = breadcrumb.getByRole("link");
          await expect(links).toHaveCount(route.ancestors.length);
          for (const [index, ancestor] of route.ancestors.entries()) {
            await expect(links.nth(index)).toBeVisible();
            await expect(links.nth(index)).toHaveAttribute("href", `/${ancestor.type}/${ancestor.id}`);
          }
        } else {
          await expect(breadcrumb).toHaveCount(0);
        }
      }
    });
  }

  test("keeps the shared header beside the route while editing and maintaining", async ({ page, baseURL }) => {
    await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await mockApp(page, [...longRoute, { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem }]);

    const screens = [
      { path: `/item/${itemId}`, content: page.getByTestId("details-controls") },
      { path: `/item/${itemId}/edit`, content: page.getByText("Изменить данные") },
      { path: `/item/${itemId}/maintenance`, content: page.getByText("Всего записей") },
    ];
    const heading = page.getByRole("heading", { level: 1 });

    for (const screen of screens) {
      await page.setViewportSize({ width: phoneWidths[0]!, height: 844 });
      await page.goto(screen.path, { waitUntil: "domcontentloaded" });

      for (const width of phoneWidths) {
        await page.setViewportSize({ width, height: 844 });
        await expect(heading).toHaveText(itemName);
        await expect(screen.content, `the page content renders at ${width}px`).toBeVisible();
        await expectHeaderKeepsIconBesideFirstLine(page, longRoute[0]);
      }
    }
  });

  test("keeps the desktop header layout", async ({ page, baseURL }) => {
    await openItem(page, baseURL, [
      ...longRoute,
      { id: itemId, name: itemName, type: EntityPathType.EntityPathTypeItem },
    ]);
    await page.setViewportSize({ width: 1280, height: 800 });

    const row = page.getByTestId("entity-header").locator("> div");
    const icon = row.getByTestId("entity-header-icon");
    const iconBox = await boundingBoxOf(icon);
    const rowBox = await boundingBoxOf(row);
    const textBox = await boundingBoxOf(textColumnOf(icon));
    const actionsBox = await boundingBoxOf(row.getByTestId("entity-header-actions"));

    expect(Math.abs(iconBox.y - rowBox.y), "the icon stays at the top of the header").toBeLessThanOrEqual(1);
    expect(
      Math.abs(actionsBox.y + actionsBox.height - (rowBox.y + rowBox.height)),
      "the actions stay aligned with the header bottom"
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(actionsBox.x + actionsBox.width - (rowBox.x + rowBox.width)),
      "the actions stay on the right"
    ).toBeLessThanOrEqual(1);
    expect(boxesOverlap(textBox, actionsBox), "the text and the actions do not overlap").toBe(false);
    await expectNoHorizontalOverflow(page);
  });
});
