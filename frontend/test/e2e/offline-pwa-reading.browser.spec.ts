import { expect, test } from "@playwright/test";
import type { BrowserContext, Page } from "@playwright/test";
import { COLLECTION_A, COLLECTION_B, USER_A } from "../support/offline-fixtures";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "../../lib/offline/types";

const NIL_UUID = "00000000-0000-0000-0000-000000000000";
const ITEM_TYPE = "11111111-1111-4111-8111-111111111111";
const LOCATION_TYPE = "22222222-2222-4222-8222-222222222222";
const TAG_TOOLS = "33333333-3333-4333-8333-333333333333";
const TAG_ELECTRONICS = "44444444-4444-4444-8444-444444444444";
const ATTIC_A = "10000000-0000-4000-8000-000000000001";
const SHELF_A = "10000000-0000-4000-8000-000000000002";
const GARAGE_A = "10000000-0000-4000-8000-000000000003";
const DRILL_A = "20000000-0000-4000-8000-000000000001";
const SPARE_A = "20000000-0000-4000-8000-000000000002";
const DOCK_B = "10000000-0000-4000-8000-000000000010";
const KAYAK_B = "20000000-0000-4000-8000-000000000010";
const COLLECTION_C = "dddddddd-dddd-4ddd-8ddd-dddddddddddd";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

const user = {
  id: USER_A,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A, COLLECTION_B],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

function entity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
  return {
    assetId: "",
    description: "",
    notes: "",
    quantity: 1,
    insured: false,
    archived: false,
    createdAt: "2026-01-01T10:00:00Z",
    updatedAt: "2026-02-01T10:00:00Z",
    parentId: null,
    locationId: null,
    entityTypeId: ITEM_TYPE,
    tagIds: [],
    serialNumber: "",
    modelNumber: "",
    manufacturer: "",
    purchaseDate: null,
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: null,
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: false,
    warrantyExpires: null,
    warrantyDetails: "",
    fields: [],
    attachments: [],
    ...overrides,
  };
}

function snapshotA(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_home",
    collectionId: COLLECTION_A,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_A, name: "Дом", currency: "RUB", legacyLabelOrigins: [] },
    tags: [
      {
        id: TAG_TOOLS,
        parentId: NIL_UUID,
        name: "Инструменты",
        description: "",
        color: "",
        icon: "",
      },
      {
        id: TAG_ELECTRONICS,
        parentId: NIL_UUID,
        name: "Электроника",
        description: "",
        color: "",
        icon: "",
      },
    ],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities: [
      entity({
        id: ATTIC_A,
        name: "Чердак",
        entityTypeId: LOCATION_TYPE,
      }),
      entity({
        id: SHELF_A,
        name: "Полка",
        entityTypeId: LOCATION_TYPE,
        parentId: ATTIC_A,
      }),
      entity({
        id: GARAGE_A,
        name: "Гараж",
        entityTypeId: LOCATION_TYPE,
      }),
      entity({
        id: DRILL_A,
        name: "Cordless drill",
        assetId: "000-042",
        description: "18 V drill",
        parentId: ATTIC_A,
        tagIds: [TAG_TOOLS],
        purchasePrice: 1234.5,
        soldPrice: 250.25,
        fields: [
          {
            id: "55555555-5555-4555-8555-555555555555",
            type: "text",
            name: "Voltage",
            textValue: "18 V",
            numberValue: 0,
            booleanValue: false,
            timeValue: null,
          },
        ],
      }),
      entity({
        id: SPARE_A,
        name: "Spare part",
        assetId: "000-055",
        parentId: DRILL_A,
        locationId: SHELF_A,
        tagIds: [TAG_ELECTRONICS],
      }),
    ],
  };
}

function snapshotC(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_empty",
    collectionId: COLLECTION_C,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_C, name: "Пустая", currency: "RUB", legacyLabelOrigins: [] },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities: [],
  };
}

function snapshotB(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_cabin",
    collectionId: COLLECTION_B,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_B, name: "Дача", currency: "RUB", legacyLabelOrigins: [] },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities: [
      entity({
        id: DOCK_B,
        name: "Причал",
        entityTypeId: LOCATION_TYPE,
      }),
      entity({
        id: KAYAK_B,
        name: "Cabin kayak",
        assetId: "000-100",
        parentId: DOCK_B,
      }),
    ],
  };
}

async function seedOfflineCopies(page: Page, snapshots: OfflineSnapshotV1[]) {
  const instanceId = new URL(page.url()).origin;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      snapshots,
      preferencesKey,
      sessionCacheKey,
      user,
      preferredCollectionId,
    }) => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open(databaseName);
        request.onupgradeneeded = () => {
          const database = request.result;
          if (!database.objectStoreNames.contains("principals")) {
            database.createObjectStore("principals", { keyPath: "instanceId" });
          }
          if (!database.objectStoreNames.contains("versions")) {
            database.createObjectStore("versions", { keyPath: ["instanceId", "principalId", "collectionId"] });
          }
          if (!database.objectStoreNames.contains("copies")) {
            database.createObjectStore("copies", { keyPath: ["instanceId", "principalId", "collectionId"] });
          }
          if (!database.objectStoreNames.contains("files")) {
            database.createObjectStore("files", { keyPath: ["instanceId", "principalId", "collectionId", "fileId"] });
          }
          if (!database.objectStoreNames.contains("staging")) {
            database.createObjectStore("staging", {
              keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
            });
          }
        };
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });

      await new Promise<void>((resolve, reject) => {
        const tx = db.transaction(["principals", "copies"], "readwrite");
        tx.objectStore("principals").put({ instanceId, principalId, generation: 1 });
        for (const snapshot of snapshots) {
          tx.objectStore("copies").put({
            instanceId,
            principalId,
            collectionId: snapshot.collectionId,
            schemaVersion: 1,
            snapshot,
            snapshotVersion: snapshot.snapshotVersion,
            capturedAt: snapshot.capturedAt,
            visibility: "visible",
            hiddenReason: null,
            selection: { originalTypes: [], originalIds: [] },
            lastConfirmedAt: "2026-12-21T12:00:00Z",
            updatedAt: "2026-12-21T12:00:00Z",
          });
        }
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
      db.close();

      localStorage.setItem(
        preferencesKey,
        JSON.stringify({
          collectionId: preferredCollectionId,
          language: "ru",
          savedSearches: [
            {
              id: "saved-spare",
              name: "Запчасть",
              query: JSON.stringify({ q: "spare", orderBy: "name" }),
            },
          ],
        })
      );
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId,
      principalId: USER_A,
      snapshots,
      preferencesKey,
      sessionCacheKey,
      user,
      preferredCollectionId: COLLECTION_A,
    }
  );
}

async function prepareOfflineApp(page: Page, context: BrowserContext) {
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });
  await page.route("**/api/v1/**", async route => {
    const pathname = new URL(route.request().url()).pathname;
    if (pathname === "/api/v1/status") {
      await route.fulfill({
        json: {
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
        },
      });
      return;
    }
    if (pathname === "/api/v1/users/self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (pathname === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: {} } });
      return;
    }
    await route.abort("internetdisconnected");
  });
  await page.goto("/");
  await page.locator("#login-form").waitFor();
  await context.addCookies([{ url: new URL(page.url()).origin, name: "hb.auth.session", value: "true" }]);
  await seedOfflineCopies(page, [snapshotA(), snapshotB(), snapshotC()]);
}

test.describe("Offline PWA cards, tree, list and local search", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("opens unviewed cards, location tree, list, saved query and collection switch without API", async ({
    page,
    context,
  }) => {
    test.setTimeout(90_000);
    await prepareOfflineApp(page, context);

    // An unviewed card loads from the local snapshot, including parent,
    // location, tag and custom field details.
    await page.goto(`/item/${DRILL_A}`);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByText("18 V drill")).toBeVisible();
    await expect(page.getByRole("link", { name: "Чердак" })).toBeVisible();
    await expect(page.getByText("Инструменты").first()).toBeVisible();
    await expect(page.getByText("Voltage")).toBeVisible();
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    // The home summary reads recent items, locations and tags from the snapshot.
    await page.getByRole("link", { name: "Главная", exact: true }).click();
    await expect(page).toHaveURL(/\/home$/);
    await expect(page.getByText("Cordless drill").first()).toBeVisible();
    await expect(page.getByText("Чердак").first()).toBeVisible();
    await expect(page.getByText("Инструменты").first()).toBeVisible();

    // The location card lists child locations and items from the snapshot.
    await page.locator(`a[href="/location/${ATTIC_A}"]`).first().click();
    await expect(page.getByRole("heading", { name: "Чердак" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Полка" })).toBeVisible();
    await expect(page.getByText("Cordless drill").first()).toBeVisible();

    // The location tree opens nested locations.
    await page.goto(
      `/locations?locationTree=${encodeURIComponent(JSON.stringify({ "10000000": true }))}&showItems=true`
    );
    await expect(page.getByRole("heading", { name: "Места хранения" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Чердак" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Гараж" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Полка" })).toBeVisible();

    // Search list and full local search work without the server.
    const searchLink = page.getByRole("link", { name: "Поиск", exact: true });
    await searchLink.click();
    await expect(page).toHaveURL(/\/search$/);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Spare part" })).toBeVisible();
    const searchInput = page.getByRole("textbox", { name: "Поиск" }).first();
    await searchInput.fill("drill");
    await page.getByRole("button", { name: "Поиск", exact: true }).last().click();
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Spare part" })).toHaveCount(0);

    // Composite filter through the local query engine: tag + parent location.
    await page.goto(`/search?q=&loc=${SHELF_A}&tag=${TAG_ELECTRONICS}&orderBy=name&orderDirection=asc`);
    await expect(page.getByRole("heading", { name: "Spare part" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toHaveCount(0);

    // Empty result stays an empty list instead of failing.
    await page.goto("/search?q=no-such-local-item");
    await expect(page.getByText("Предметы не найдены").first()).toBeVisible();

    // Applying a saved query works without reloading and without network.
    await page.getByRole("button", { name: "Сохранённые поиски" }).click();
    await page.getByRole("button", { name: "Запчасть" }).click();
    await expect(page.getByRole("heading", { name: "Spare part" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toHaveCount(0);
    await expect(page).toHaveURL(/q=spare/);

    // Old /a/{assetId} labels resolve inside the selected saved collection.
    await page.goto("/a/000-042");
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`));
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    // Switching between saved collections reads only the other snapshot.
    await searchLink.click();
    await expect(page).toHaveURL(/\/search$/);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await page.getByRole("combobox", { name: "Выбрать коллекцию" }).click();
    await page.getByRole("option", { name: "Дача" }).click();
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дача");
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Spare part" })).toHaveCount(0);

    // The location tree follows the selected saved collection as well.
    await page.goto("/locations?showItems=true");
    await expect(page.getByRole("link", { name: "Причал" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Чердак" })).toHaveCount(0);

    // An explicit saved collection query opens that copy; an unsaved or foreign
    // collection shows a generic unavailable state without another copy's data.
    await page.goto(`/search?collection=${COLLECTION_B}`);
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дача");
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
    await page.goto(`/search?collection=${COLLECTION_C}`);
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Пустая");
    await expect(page.getByText("Предметы не найдены").first()).toBeVisible();
    await page.goto("/locations?showItems=true");
    await expect(page.getByText(/Мест хранения пока нет/)).toBeVisible();

    await page.goto(`/search?collection=cccccccc-cccc-4ccc-8ccc-cccccccccccc`);
    await expect(page.getByTestId("offline-collection-unavailable")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toHaveCount(0);
  });

  test("formats saved collection amounts offline without requesting the collection", async ({ page, context }) => {
    test.setTimeout(90_000);
    await prepareOfflineApp(page, context);
    const currencyRequests: string[] = [];
    page.on("request", request => {
      const pathname = new URL(request.url()).pathname;
      if (pathname === "/api/v1/groups" || pathname === "/api/v1/currencies") {
        currencyRequests.push(request.url());
      }
    });

    await page.goto(`/item/${DRILL_A}`);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByTestId("details-row").filter({ hasText: "Стоимость покупки" })).toContainText(
      /1\s*234,50\s*₽/u
    );
    await expect(page.getByTestId("details-row").filter({ hasText: "Цена продажи" })).toContainText(/250,25\s*₽/u);
    await expect(page.getByText("Загрузка…")).toHaveCount(0);

    await page.goto("/home");
    const totalValueCard = page.locator("[data-card]").filter({ hasText: "Общая стоимость" });
    await expect(totalValueCard).toContainText(/1\s*234,50\s*₽/u);
    await expect(totalValueCard).not.toContainText("Загрузка…");
    await expect(page.getByText("Загрузка…")).toHaveCount(0);
    expect(currencyRequests).toEqual([]);
  });
});
