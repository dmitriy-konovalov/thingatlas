import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ENTITY_ID = examples.ids.itemDrill!;
const MISSING_ENTITY_ID = "99999999-9999-4999-8999-999999999999";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

const user = {
  id: USER_A,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

const baseStatus = {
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

function preparedSnapshot(): OfflineSnapshotV1 {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.collectionId = COLLECTION_A;
  snapshot.collection.id = COLLECTION_A;
  snapshot.collection.name = "Home";
  snapshot.snapshotVersion = "snap_maintenance_e2e";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  return snapshot;
}

async function seedOffline(page: Page, snapshot: OfflineSnapshotV1): Promise<void> {
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      user,
      snapshot,
      selectedCollectionId,
      preferencesKey,
      sessionCacheKey,
    }) => {
      const request = indexedDB.open(databaseName, 2);
      request.onupgradeneeded = () => {
        const database = request.result;
        const stores: Array<[string, IDBObjectStoreParameters]> = [
          ["principals", { keyPath: "instanceId" }],
          ["versions", { keyPath: ["instanceId", "principalId", "collectionId"] }],
          ["copies", { keyPath: ["instanceId", "principalId", "collectionId"] }],
          ["files", { keyPath: ["instanceId", "principalId", "collectionId", "fileId"] }],
          ["staging", { keyPath: ["instanceId", "principalId", "collectionId", "stagingId"] }],
          ["queue", { keyPath: ["instanceId", "principalId", "collectionId", "commandId"] }],
          ["overlays", { keyPath: ["instanceId", "principalId", "collectionId", "commandId"] }],
          ["confirmedResults", { keyPath: ["instanceId", "principalId", "collectionId", "commandId"] }],
          ["outgoingFiles", { keyPath: ["instanceId", "principalId", "collectionId", "commandId", "fileId"] }],
          ["leases", { keyPath: ["instanceId", "principalId", "collectionId", "key"] }],
        ];
        for (const [name, options] of stores) {
          if (!database.objectStoreNames.contains(name)) {
            database.createObjectStore(name, options);
          }
        }
      };
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      await new Promise<void>((resolve, reject) => {
        const tx = db.transaction(["principals", "versions", "copies", "files"], "readwrite");
        tx.objectStore("principals").put({ instanceId, principalId, generation: 1 });
        const collectionId = snapshot.collectionId;
        tx.objectStore("copies").put({
          instanceId,
          principalId,
          collectionId,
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
        tx.objectStore("versions").put({
          instanceId,
          principalId,
          collectionId,
          revision: 1,
          sequence: 1,
          operationSequence: 0,
        });
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
      db.close();
      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId: selectedCollectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId: new URL(page.url()).origin,
      principalId: USER_A,
      user: { ...user, id: USER_A },
      snapshot,
      selectedCollectionId: COLLECTION_A,
      preferencesKey,
      sessionCacheKey,
    }
  );
}

async function mockApi(page: Page, snapshot: OfflineSnapshotV1): Promise<void> {
  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (path === "/api/v1/status") {
      await route.fulfill({ json: baseStatus });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({ json: { item: { ...user, id: USER_A } } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (path === "/api/v1/users/logout" || path === "/api/v1/users/logout/all") {
      await route.fulfill({ status: 200, json: {} });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [
          {
            id: snapshot.collectionId,
            name: snapshot.collection.name,
            role: "owner",
            commercialStatus: "active",
            currency: snapshot.collection.currency,
          },
        ],
      });
      return;
    }
    if (path === "/api/v1/groups") {
      await route.fulfill({
        json: {
          id: snapshot.collectionId,
          name: snapshot.collection.name,
          currency: snapshot.collection.currency,
          commercialStatus: "active",
          role: "owner",
        },
      });
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && method === "POST") {
      await route.fulfill({
        status: 503,
        json: { error: "collection writes are closed", code: "write_paused" },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    if (path.includes("/api/v1/offline/collections/") && path.includes("/files/")) {
      await route.fulfill({
        status: 404,
        json: { error: "file is unavailable", code: "file_unavailable" },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    if (method === "GET") {
      await route.fulfill({ json: [] });
    } else {
      await route.fulfill({ json: {} });
    }
  });
}

async function prepareSession(page: Page, context: BrowserContext, baseURL: string | undefined): Promise<void> {
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function openOfflinePage(page: Page, path: string): Promise<void> {
  await page.addInitScript(() => {
    Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
  });
  await page.goto(path);
}

function maintenanceCard(page: Page, name: string) {
  return page.locator("[data-card]").filter({ hasText: name });
}

test.describe("Offline PWA maintenance UI", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("creates, edits, completes and deletes maintenance entries offline and keeps them after reload", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = preparedSnapshot();
    await mockApi(page, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);
    await openOfflinePage(page, `/item/${ENTITY_ID}/maintenance`);

    await expect(maintenanceCard(page, "Check battery")).toBeVisible({ timeout: 15_000 });
    await page.getByRole("button", { name: "Новая запись" }).click();
    let dialog = page.getByRole("dialog");
    await expect(dialog.getByText("Новая запись")).toBeVisible();
    await dialog.getByLabel("Название записи").fill("Offline lubrication");
    await dialog.locator('input[data-test-id="dp-input"]').nth(1).click();
    const todayCell = page.locator(".dp__menu .dp__today").last();
    await expect(todayCell).toBeVisible();
    await todayCell.click();
    const selectDate = page.locator(".dp__menu .dp__action_select");
    if (await selectDate.isVisible().catch(() => false)) {
      await selectDate.click();
    }
    await expect(dialog.locator('input[data-test-id="dp-input"]').nth(1)).not.toHaveValue("");
    await dialog.getByRole("button", { name: "Создать" }).click();

    const createdCard = maintenanceCard(page, "Offline lubrication");
    await expect(createdCard).toBeVisible();
    await expect(createdCard.getByTestId("maintenance-local-status")).toHaveText("Сохранено на устройстве");

    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(maintenanceCard(page, "Offline lubrication")).toBeVisible({ timeout: 15_000 });

    let card = maintenanceCard(page, "Offline lubrication");
    await card.getByRole("button", { name: "Изменить" }).click();
    dialog = page.getByRole("dialog");
    await dialog.getByLabel("Название записи").fill("Offline lubrication updated");
    await dialog.getByRole("button", { name: "Обновить" }).click();
    card = maintenanceCard(page, "Offline lubrication updated");
    await expect(card).toBeVisible();
    await expect(card.getByTestId("maintenance-local-status")).toBeVisible();

    await card.getByRole("button", { name: "Завершить" }).click();
    await expect(maintenanceCard(page, "Offline lubrication updated")).toHaveCount(0);
    await page.getByRole("button", { name: "Завершено" }).click();
    card = maintenanceCard(page, "Offline lubrication updated");
    await expect(card).toBeVisible();
    await expect(card.getByTestId("maintenance-local-status")).toBeVisible();

    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(maintenanceCard(page, "Check battery")).toBeVisible({ timeout: 15_000 });
    await page.getByRole("button", { name: "Завершено" }).click();
    card = maintenanceCard(page, "Offline lubrication updated");
    await expect(card).toBeVisible();

    await card.getByRole("button", { name: "Удалить" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Подтвердить" }).click();
    await expect(maintenanceCard(page, "Offline lubrication updated")).toHaveCount(0);
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(maintenanceCard(page, "Check battery")).toBeVisible({ timeout: 15_000 });
    await page.getByRole("button", { name: "Завершено" }).click();
    await expect(maintenanceCard(page, "Offline lubrication updated")).toHaveCount(0);
  });

  test("shows an unavailable linked item explicitly and disables its maintenance actions", async ({
    page,
    context,
    baseURL,
  }) => {
    const snapshot = preparedSnapshot();
    snapshot.maintenanceEntries!.push({
      id: "25252525-2525-4252-8252-252525252525",
      version: "ver_orphan_maintenance",
      entityId: MISSING_ENTITY_ID,
      completedDate: null,
      scheduledDate: "2027-02-01",
      name: "Orphan service",
      description: "",
      cost: "0",
    });
    await mockApi(page, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);
    await openOfflinePage(page, "/maintenance");

    const orphanCard = maintenanceCard(page, "Orphan service");
    await expect(orphanCard).toBeVisible();
    await expect(orphanCard.getByTestId("maintenance-item-unavailable")).toHaveText("Предмет недоступен");
    await expect(page.locator(`a[href="/item/${MISSING_ENTITY_ID}/maintenance"]`)).toHaveCount(0);
    await expect(orphanCard.getByRole("button", { name: "Изменить" })).toBeDisabled();
    await expect(orphanCard.getByRole("button", { name: "Создать копию" })).toBeDisabled();
    await expect(orphanCard.getByRole("button", { name: "Удалить" })).toBeEnabled();
  });

  test("refuses notification settings changes offline while the collection copy exists", async ({
    page,
    context,
    baseURL,
  }) => {
    const snapshot = preparedSnapshot();
    await mockApi(page, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);
    await openOfflinePage(page, "/collection/notifiers");

    await expect(page.getByTestId("notifications-online-only")).toBeVisible();
    await expect(page.getByTestId("create-notifier")).toBeDisabled();
  });
});
