import { expect, test } from "@playwright/test";
import type { Locator, Page, Route } from "@playwright/test";

// This spec mocks every API request with page.route; a production PWA service
// worker would otherwise intercept later history requests and bypass the mock.
test.use({ serviceWorkers: "block" });

const itemId = "11111111-1111-4111-8111-111111111111";
const emptyItemId = "22222222-2222-4222-8222-222222222222";
const errorItemId = "33333333-3333-4333-8333-333333333333";
const locationId = "44444444-4444-4444-8444-444444444444";

const collectionId = "00000000-0000-4000-8000-000000000002";
const userId = "00000000-0000-4000-8000-000000000001";

const attic = { id: "88888888-8888-4888-8888-888888888888", name: "Чердак" };
const basement = { id: "99999999-9999-4999-8999-999999999999", name: "Подвал" };
const shelf = { id: "77777777-7777-4777-8777-777777777777", name: "Полка" };
const garage = { id: "66666666-6666-4666-8666-666666666666", name: "Гараж" };

const longDescription =
  "Очень длинное описание предмета для проверки переноса строк в ленте истории " + "БезПробелов".repeat(18);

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

function makeItem(id = itemId, name = "Кресло") {
  return {
    id,
    name,
    quantity: 2,
    archived: false,
    assetId: "000-001",
    attachments: [],
    children: [],
    createdAt: "2026-12-01T10:00:00Z",
    updatedAt: "2026-12-31T12:00:00Z",
    description: "Описание предмета",
    entityType: { id: "type-item", name: "Item", isLocation: false },
    fields: [],
    insured: false,
    itemCount: 0,
    lifetimeWarranty: false,
    location: null,
    locationId: null,
    manufacturer: "",
    modelNumber: "",
    notes: "",
    parent: null,
    purchaseDate: "2026-12-20T00:00:00Z",
    purchaseFrom: "",
    purchasePrice: 1250.5,
    serialNumber: "",
    soldDate: null,
    soldNotes: "",
    soldPrice: 0,
    soldTo: "",
    syncChildEntityLocations: false,
    tags: [],
    totalPrice: 1250.5,
    warrantyDetails: "",
    warrantyExpires: null,
  };
}

function makeLocation() {
  return {
    ...makeItem(locationId, "Шкаф"),
    description: "",
    entityType: { id: "type-location", name: "Location", isLocation: true },
    fields: [],
    itemCount: 0,
  };
}

type MockHistoryEvent = {
  id: string;
  revisionId: string;
  occurredAt: string;
  kind: "created" | "moved" | "updated" | "imported" | "duplicated";
  source: "web" | "api" | "mcp" | "offline" | "import" | "system";
  actor: { id?: string; name: string; kind: "user" | "system" };
  payload: Record<string, unknown>;
};

const alice = { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Алиса", kind: "user" as const };
const boris = { id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", name: "Борис", kind: "user" as const };
const mcpClient = { id: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", name: "MCP-клиент", kind: "user" as const };
const systemActor = { name: "Система", kind: "system" as const };

const events: MockHistoryEvent[] = [
  {
    id: "event-a2",
    revisionId: "revision-a",
    occurredAt: "2026-12-31T12:00:00Z",
    kind: "moved",
    source: "web",
    actor: alice,
    payload: {
      from: { location: null, parent: null },
      to: { location: attic, parent: attic },
    },
  },
  {
    id: "event-a1",
    revisionId: "revision-a",
    occurredAt: "2026-12-31T12:00:00Z",
    kind: "updated",
    source: "web",
    actor: alice,
    payload: {
      changes: [
        { key: "name", old: "Стул", new: "Кресло" },
        { key: "description", old: null, new: longDescription },
        { key: "quantity", old: 1, new: 2 },
        { key: "archived", old: false, new: true },
        { key: "purchaseDate", old: null, new: "2026-12-20" },
        { key: "purchasePrice", old: 10, new: 1250.5 },
        {
          key: "entityTypeId",
          old: { id: "type-item", name: "Предмет" },
          new: { id: "type-furniture", name: "Мебель" },
        },
        { key: "tags", old: [], new: [{ id: "tag-1", name: "Хрупкое" }] },
        { key: "customField:field-1", label: "Серийный номер", old: null, new: "SN-001" },
        {
          key: "attachment:att-1",
          label: "Фото",
          old: null,
          new: { title: "Фото", type: "photo", primary: true, externalLink: false },
        },
        {
          key: "maintenance:main-1",
          label: "Замена масла",
          old: { name: "Замена масла", completedDate: "2026-12-30", scheduledDate: null, cost: 10 },
          new: null,
        },
      ],
    },
  },
  {
    id: "event-b",
    revisionId: "revision-b",
    occurredAt: "2026-12-30T11:00:00Z",
    kind: "moved",
    source: "offline",
    actor: boris,
    payload: {
      from: { location: attic, parent: attic },
      to: { location: basement, parent: shelf },
    },
  },
  {
    id: "event-c",
    revisionId: "revision-c",
    occurredAt: "2026-12-29T10:00:00Z",
    kind: "moved",
    source: "api",
    actor: alice,
    payload: {
      from: { location: basement, parent: shelf },
      to: { location: basement, parent: basement },
      implicit: true,
      causeEventId: "event-b",
      causeEntity: garage,
    },
  },
  {
    id: "event-d",
    revisionId: "revision-d",
    occurredAt: "2026-12-28T09:00:00Z",
    kind: "updated",
    source: "mcp",
    actor: mcpClient,
    payload: {
      changes: [{ key: "notes", old: "Старые заметки", new: "Новые заметки" }],
    },
  },
  {
    id: "event-e",
    revisionId: "revision-e",
    occurredAt: "2026-12-27T08:00:00Z",
    kind: "imported",
    source: "import",
    actor: alice,
    payload: {
      location: basement,
      parent: basement,
      sourceEntity: { id: "item-source", name: "Старый стул" },
    },
  },
  {
    id: "event-f",
    revisionId: "revision-f",
    occurredAt: "2026-12-26T07:00:00Z",
    kind: "created",
    source: "system",
    actor: systemActor,
    payload: { location: attic, parent: attic },
  },
];

function eventsFor(kind: string): MockHistoryEvent[] {
  if (kind === "movement") {
    return events.filter(event => event.kind === "moved");
  }
  if (kind === "change") {
    return events.filter(event => event.kind !== "moved");
  }
  return events;
}

function pageSizeFor(kind: string): number {
  return kind === "all" ? 3 : 2;
}

type MockOptions = {
  failHistoryOnceFor?: string;
};

async function mockApp(page: Page, options: MockOptions = {}) {
  let failedOnce = false;

  await page.route("**/api/v1/**", async (route: Route) => {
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
            id: userId,
            name: "Demo",
            email: "demo@example.com",
            defaultGroupId: collectionId,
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
          id: collectionId,
          name: "Моя коллекция",
          currency: "RUB",
          commercialStatus: "active",
        },
      });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [{ id: collectionId, name: "Моя коллекция", commercialStatus: "active" }],
      });
    }
    if (path === "/api/v1/entity-types") {
      return route.fulfill({
        json: [
          { id: "type-item", name: "Item", isLocation: false },
          { id: "type-location", name: "Location", isLocation: true },
        ],
      });
    }

    const historyMatch = path.match(/^\/api\/v1\/entities\/([^/]+)\/history$/);
    if (historyMatch) {
      const id = historyMatch[1]!;
      if (id === options.failHistoryOnceFor && !failedOnce) {
        failedOnce = true;
        return route.fulfill({
          status: 500,
          json: { error: "history failed" },
        });
      }
      if (id === emptyItemId) {
        return route.fulfill({ json: { items: [], nextCursor: null } });
      }
      const kind = url.searchParams.get("kind") ?? "all";
      const cursor = url.searchParams.get("cursor");
      const pageNumber = cursor ? Number(cursor.replace("page-", "")) : 1;
      const filtered = eventsFor(kind);
      const size = pageSizeFor(kind);
      const start = (pageNumber - 1) * size;
      const items = filtered.slice(start, start + size);
      const nextCursor = start + size < filtered.length ? `page-${pageNumber + 1}` : null;
      return route.fulfill({ json: { items, nextCursor } });
    }

    const pathMatch = path.match(/^\/api\/v1\/entities\/([^/]+)\/path$/);
    if (pathMatch) {
      return route.fulfill({ json: [] });
    }

    if (path === "/api/v1/entities/tree") {
      return route.fulfill({ json: [] });
    }

    if (path === "/api/v1/entities") {
      return route.fulfill({ json: { items: [], total: 0, page: 1, pageSize: 50, totalPrice: 0 } });
    }

    const entityMatch = path.match(/^\/api\/v1\/entities\/([^/]+)$/);
    if (entityMatch) {
      const id = entityMatch[1]!;
      if (id === locationId) {
        return route.fulfill({ json: makeLocation() });
      }
      if (id === emptyItemId) {
        return route.fulfill({ json: makeItem(emptyItemId, "Пустой предмет") });
      }
      if (id === errorItemId) {
        return route.fulfill({ json: makeItem(errorItemId, "Предмет с ошибкой") });
      }
      return route.fulfill({ json: makeItem(id) });
    }

    return route.fulfill({ json: [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

async function expectNoHorizontalOverflowIn(page: Page, locator: Locator) {
  const overflow = await locator.evaluate(element => element.scrollWidth - element.clientWidth);
  expect(overflow).toBeLessThanOrEqual(1);
}

test.describe("Entity history", () => {
  test("shows grouped history, filters, pagination and sources on an item", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page);

    await page.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    await page.getByRole("link", { name: "История" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}/history$`));

    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible();
    await expect(history.getByRole("button", { name: /Удалить|Редактировать|Изменить/ })).toHaveCount(0);
    await expect(history.getByTestId("history-offline-window")).toHaveCount(0);
    await expect(history.getByTestId("history-online-only")).toHaveCount(0);

    await expect(history.getByTestId("history-group")).toHaveCount(2);
    await expect(history.getByTestId("history-event")).toHaveCount(3);

    const firstGroup = history.getByTestId("history-group").first();
    await expect(firstGroup).toHaveAttribute("data-revision-id", "revision-a");
    await expect(firstGroup.getByTestId("history-actor")).toContainText("Алиса");
    await expect(firstGroup.getByTestId("history-source")).toContainText("Веб");
    await expect(firstGroup.getByTestId("history-event")).toHaveCount(2);
    await expect(firstGroup.getByTestId("history-event").filter({ hasText: "Перемещение" })).toHaveCount(1);
    await expect(firstGroup.getByTestId("history-event").filter({ hasText: "Изменение" })).toHaveCount(1);
    await expect(firstGroup.getByTestId("history-move")).toContainText("Откуда");
    await expect(firstGroup.getByTestId("history-move")).toContainText("Куда");
    await expect(firstGroup.getByTestId("history-move")).toContainText("Чердак");
    await expect(firstGroup.getByTestId("history-move-from-location")).toContainText("Место хранения");
    await expect(firstGroup.getByTestId("history-move-from-location")).toContainText("Не указано");
    await expect(firstGroup.getByTestId("history-move-from-parent")).toContainText("Родительский контейнер");
    await expect(firstGroup.getByTestId("history-move-from-parent")).toContainText("Не указано");
    await expect(firstGroup.getByTestId("history-move-to-location")).toContainText("Место хранения");
    await expect(firstGroup.getByTestId("history-move-to-location")).toContainText("Чердак");
    await expect(firstGroup.getByTestId("history-move-to-parent")).toHaveCount(0);

    const changes = firstGroup.getByTestId("history-changes");
    await expect(changes).toContainText("Было");
    await expect(changes).toContainText("Стало");
    const nameChange = changes.locator('[data-field-key="name"]');
    await expect(nameChange).toContainText("Стул");
    await expect(nameChange).toContainText("Кресло");
    const descriptionChange = changes.locator('[data-field-key="description"]');
    await expect(descriptionChange).toContainText("Очень длинное описание предмета");
    await expectNoHorizontalOverflowIn(page, descriptionChange);
    const priceChange = changes.locator('[data-field-key="purchasePrice"]');
    await expect(priceChange).toContainText(/1\s*250,50\s*₽/u);
    const dateChange = changes.locator('[data-field-key="purchaseDate"]');
    await expect(dateChange).toContainText("2026");
    await expect(dateChange).not.toContainText("2026-12-20");
    await expect(changes.locator('[data-field-key="tags"]')).toContainText("Хрупкое");
    await expect(changes.locator('[data-field-key="customField:field-1"]')).toContainText("Серийный номер");
    await expect(changes.locator('[data-field-key="customField:field-1"]')).toContainText("SN-001");
    await expect(changes.locator('[data-field-key="attachment:att-1"]')).toContainText("Фото");
    await expect(changes.locator('[data-field-key="maintenance:main-1"]')).toContainText("Замена масла");
    await expect(changes.locator('[data-field-key="maintenance:main-1"]')).toContainText(/10,00\s*₽/u);

    const secondGroup = history.getByTestId("history-group").nth(1);
    await expect(secondGroup.getByTestId("history-source")).toContainText("Офлайн");
    await expect(secondGroup.getByTestId("history-actor")).toContainText("Борис");
    await expect(secondGroup.getByTestId("history-move")).toContainText("Подвал");
    await expect(secondGroup.getByTestId("history-move")).toContainText("Полка");
    await expect(secondGroup.getByTestId("history-move-from-location")).toContainText("Чердак");
    await expect(secondGroup.getByTestId("history-move-from-parent")).toHaveCount(0);
    await expect(secondGroup.getByTestId("history-move-to-location")).toContainText("Подвал");
    await expect(secondGroup.getByTestId("history-move-to-parent")).toContainText("Родительский контейнер");
    await expect(secondGroup.getByTestId("history-move-to-parent")).toContainText("Полка");

    await expectNoHorizontalOverflow(page);

    const loadMore = history.getByTestId("history-load-more");
    await expect(loadMore).toBeVisible();
    const pageTwoRequest = page.waitForRequest(request => {
      const url = new URL(request.url());
      return url.pathname === `/api/v1/entities/${itemId}/history` && url.searchParams.get("cursor") === "page-2";
    });
    await loadMore.click();
    await pageTwoRequest;
    await expect(history.getByTestId("history-group")).toHaveCount(5);
    await expect(history.getByTestId("history-event")).toHaveCount(6);

    const implicitGroup = history.locator('[data-testid="history-group"][data-revision-id="revision-c"]');
    await expect(implicitGroup.getByTestId("history-source")).toContainText("API");
    await expect(implicitGroup.getByTestId("history-implicit-badge")).toContainText("Неявное перемещение");
    await expect(implicitGroup).toContainText("Причина: Гараж");
    await expect(implicitGroup.getByTestId("history-move-from-location")).toContainText("Подвал");
    await expect(implicitGroup.getByTestId("history-move-from-parent")).toContainText("Полка");
    await expect(implicitGroup.getByTestId("history-move-to-location")).toContainText("Подвал");
    await expect(implicitGroup.getByTestId("history-move-to-parent")).toHaveCount(0);
    await expect(
      history.locator('[data-testid="history-group"][data-revision-id="revision-d"]').getByTestId("history-source")
    ).toContainText("MCP");
    const importedGroup = history.locator('[data-testid="history-group"][data-revision-id="revision-e"]');
    await expect(importedGroup.getByTestId("history-source")).toContainText("Импорт");
    await expect(importedGroup).toContainText("Скопировано из");
    await expect(importedGroup).toContainText("Старый стул");
    await expect(importedGroup.getByTestId("history-created-location")).toContainText("Подвал");
    await expect(importedGroup.getByTestId("history-created-parent")).toHaveCount(0);

    const pageThreeRequest = page.waitForRequest(request => {
      const url = new URL(request.url());
      return url.pathname === `/api/v1/entities/${itemId}/history` && url.searchParams.get("cursor") === "page-3";
    });
    await loadMore.click();
    await pageThreeRequest;
    await expect(history.getByTestId("history-group")).toHaveCount(6);
    await expect(history.getByTestId("history-event")).toHaveCount(7);
    const createdGroup = history.locator('[data-testid="history-group"][data-revision-id="revision-f"]');
    await expect(createdGroup.getByTestId("history-source")).toContainText("Система");
    await expect(createdGroup.getByTestId("history-created-location")).toContainText("Чердак");
    await expect(createdGroup.getByTestId("history-created-parent")).toHaveCount(0);
    await expect(loadMore).toHaveCount(0);

    // Movement filter pages by cursor without losing events.
    const movementRequest = page.waitForRequest(request => {
      const url = new URL(request.url());
      return (
        url.pathname === `/api/v1/entities/${itemId}/history` &&
        url.searchParams.get("kind") === "movement" &&
        !url.searchParams.has("cursor")
      );
    });
    await history.getByTestId("history-filter-movement").click();
    await movementRequest;
    await expect(history.getByTestId("history-filter-movement")).toHaveAttribute("aria-pressed", "true");
    await expect(history.getByTestId("history-event")).toHaveCount(2);
    await expect(history.getByTestId("history-event").first()).toHaveAttribute("data-kind", "moved");
    await expect(history.getByTestId("history-changes")).toHaveCount(0);
    await expect(history.getByTestId("history-load-more")).toBeVisible();
    await history.getByTestId("history-load-more").click();
    await expect(history.getByTestId("history-event")).toHaveCount(3);
    await expect(history.getByTestId("history-load-more")).toHaveCount(0);
    for (const event of await history.getByTestId("history-event").all()) {
      await expect(event).toHaveAttribute("data-kind", "moved");
    }

    // Change filter includes updates, imports and creations but no moves.
    const changeRequest = page.waitForRequest(request => {
      const url = new URL(request.url());
      return (
        url.pathname === `/api/v1/entities/${itemId}/history` &&
        url.searchParams.get("kind") === "change" &&
        !url.searchParams.has("cursor")
      );
    });
    await history.getByTestId("history-filter-change").click();
    await changeRequest;
    await expect(history.getByTestId("history-event")).toHaveCount(2);
    await history.getByTestId("history-load-more").click();
    await expect(history.getByTestId("history-event")).toHaveCount(4);
    for (const event of await history.getByTestId("history-event").all()) {
      await expect(event).not.toHaveAttribute("data-kind", "moved");
    }

    await history.getByTestId("history-filter-all").click();
    await expect(history.getByTestId("history-event")).toHaveCount(3);
    await expect(history.getByTestId("history-load-more")).toBeVisible();
  });

  test("shows empty, filtered empty and error states", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page, { failHistoryOnceFor: errorItemId });

    await page.goto(`/item/${emptyItemId}/history`, { waitUntil: "domcontentloaded" });
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15000 });
    await expect(history.getByTestId("history-empty")).toBeVisible();
    await expect(history.getByTestId("history-empty")).toContainText("Истории пока нет");

    await history.getByTestId("history-filter-movement").click();
    await expect(history.getByTestId("history-empty")).toContainText("Нет подходящих событий");
    await history.getByTestId("history-show-all").click();
    await expect(history.getByTestId("history-empty")).toContainText("Истории пока нет");

    await page.goto(`/item/${errorItemId}/history`, { waitUntil: "domcontentloaded" });
    const errorHistory = page.getByTestId("entity-history");
    await expect(errorHistory).toBeVisible({ timeout: 15000 });
    await expect(errorHistory.getByTestId("history-error")).toBeVisible();
    await expect(errorHistory.getByTestId("history-error")).toContainText("Не удалось загрузить историю");
    await errorHistory.getByTestId("history-retry").click();
    await expect(errorHistory.getByTestId("history-error")).toHaveCount(0);
    await expect(errorHistory.getByTestId("history-group")).toHaveCount(2);
  });

  test("opens history from a location page and keeps mobile layout intact", async ({ page, baseURL }) => {
    await signIn(page, baseURL);
    await mockApp(page);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/location/${locationId}`, { waitUntil: "domcontentloaded" });
    await page.getByRole("link", { name: "История" }).click();
    await expect(page).toHaveURL(new RegExp(`/location/${locationId}/history$`));

    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15000 });
    await expect(history.getByTestId("history-group")).toHaveCount(2);
    await expect(page.getByRole("link", { name: /Шкаф/ })).toBeVisible();
    await expect(history.getByTestId("history-load-more")).toBeVisible();

    for (const viewport of [
      { width: 320, height: 800 },
      { width: 390, height: 844 },
    ]) {
      await page.setViewportSize(viewport);
      await expectNoHorizontalOverflow(page);

      const longChange = history.locator('[data-field-key="description"]');
      await expect(longChange).toBeVisible();
      await expectNoHorizontalOverflowIn(page, longChange);
      const changeBox = await longChange.boundingBox();
      expect(changeBox).not.toBeNull();
      expect(changeBox!.x + changeBox!.width).toBeLessThanOrEqual(viewport.width + 1);
    }

    await history.getByTestId("history-load-more").click();
    await expect(history.getByTestId("history-group")).toHaveCount(5);
    await expectNoHorizontalOverflow(page);

    await page.goto(`/item/${itemId}/history`, { waitUntil: "domcontentloaded" });
    const itemHistory = page.getByTestId("entity-history");
    await expect(itemHistory).toBeVisible({ timeout: 15000 });
    await page.setViewportSize({ width: 390, height: 844 });
    await expectNoHorizontalOverflow(page);
    const itemLongChange = itemHistory.locator('[data-field-key="description"]');
    await expect(itemLongChange).toBeVisible();
    await expectNoHorizontalOverflowIn(page, itemLongChange);
  });

  test("fits item and location tabs on mobile widths and keeps history last", async ({ page, baseURL }) => {
    test.setTimeout(90_000);
    await signIn(page, baseURL);
    await mockApp(page);

    type Box = NonNullable<Awaited<ReturnType<Locator["boundingBox"]>>>;

    async function checkTabs(
      labels: string[],
      activeLabel: string,
      viewportWidth: number,
      minHeight: number
    ): Promise<Box[]> {
      const tabs = page.getByTestId("entity-tabs");
      await expect(tabs).toBeVisible({ timeout: 15000 });
      const links = tabs.getByRole("link");
      await expect(links).toHaveCount(labels.length);
      await expectNoHorizontalOverflowIn(page, tabs);
      const boxes: Box[] = [];

      for (let index = 0; index < labels.length; index += 1) {
        const link = links.nth(index);
        const label = labels[index]!;
        await expect(link).toHaveText(label);
        if (label === activeLabel) {
          await expect(link).toHaveAttribute("aria-current", "page");
        } else {
          await expect(link).not.toHaveAttribute("aria-current", "page");
        }
        await expect(link).toBeVisible();
        const box = await link.boundingBox();
        expect(box).not.toBeNull();
        expect(box!.x).toBeGreaterThanOrEqual(0);
        expect(box!.x + box!.width).toBeLessThanOrEqual(viewportWidth + 1);
        expect(box!.height).toBeGreaterThanOrEqual(minHeight);
        await expectNoHorizontalOverflowIn(page, link);
        boxes.push(box!);
      }

      return boxes;
    }

    const itemLabels = ["Подробности", "Обслуживание", "Редактировать", "История"];
    const locationLabels = ["Подробности", "История"];

    for (const viewport of [
      { width: 320, height: 800 },
      { width: 390, height: 844 },
    ]) {
      await page.setViewportSize(viewport);

      await page.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
      const itemBoxes = await checkTabs(itemLabels, "Подробности", viewport.width, 40);
      expect(itemBoxes[0]!.y).toBeCloseTo(itemBoxes[1]!.y, 0);
      expect(itemBoxes[2]!.y).toBeCloseTo(itemBoxes[3]!.y, 0);
      expect(itemBoxes[2]!.y).toBeGreaterThan(itemBoxes[0]!.y);
      expect(Math.abs(itemBoxes[0]!.width - itemBoxes[1]!.width)).toBeLessThanOrEqual(1);
      expect(Math.abs(itemBoxes[2]!.width - itemBoxes[3]!.width)).toBeLessThanOrEqual(1);
      await expectNoHorizontalOverflow(page);

      await page.getByTestId("entity-tabs").getByRole("link", { name: "История" }).click();
      await expect(page).toHaveURL(new RegExp(`/item/${itemId}/history$`));
      await checkTabs(itemLabels, "История", viewport.width, 40);
      await expectNoHorizontalOverflow(page);

      await page.goto(`/location/${locationId}`, { waitUntil: "domcontentloaded" });
      const locationBoxes = await checkTabs(locationLabels, "Подробности", viewport.width, 40);
      expect(locationBoxes[0]!.y).toBeCloseTo(locationBoxes[1]!.y, 0);
      expect(Math.abs(locationBoxes[0]!.width - locationBoxes[1]!.width)).toBeLessThanOrEqual(1);
      await expectNoHorizontalOverflow(page);

      await page.getByTestId("entity-tabs").getByRole("link", { name: "История" }).click();
      await expect(page).toHaveURL(new RegExp(`/location/${locationId}/history$`));
      const locationHistoryBoxes = await checkTabs(locationLabels, "История", viewport.width, 40);
      expect(locationHistoryBoxes[0]!.y).toBeCloseTo(locationHistoryBoxes[1]!.y, 0);
      await expectNoHorizontalOverflow(page);
    }

    await page.setViewportSize({ width: 1024, height: 800 });
    await page.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    const desktopItemBoxes = await checkTabs(itemLabels, "Подробности", 1024, 32);
    for (const box of desktopItemBoxes) {
      expect(box.y).toBeCloseTo(desktopItemBoxes[0]!.y, 0);
      expect(box.height).toBeCloseTo(32, 0);
    }
    await page.goto(`/location/${locationId}`, { waitUntil: "domcontentloaded" });
    const desktopLocationBoxes = await checkTabs(locationLabels, "Подробности", 1024, 32);
    expect(desktopLocationBoxes[0]!.y).toBeCloseTo(desktopLocationBoxes[1]!.y, 0);
  });
});
