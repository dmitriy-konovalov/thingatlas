import { expect, test } from "@playwright/test";
import type { BrowserContext, Page } from "@playwright/test";
import { COLLECTION_A, USER_A, makeSnapshot } from "../support/offline-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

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

const collections = [
  { id: COLLECTION_A, name: "Дом", role: "owner", commercialStatus: "active" },
  { id: COLLECTION_B, name: "Дача", role: "owner", commercialStatus: "active" },
];

async function mockOnlineApi(page: Page, snapshot: OfflineSnapshotV1) {
  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({ json: status });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: collections });
      return;
    }
    if (path === "/api/v1/groups") {
      const tenant = request.headers()["x-tenant"] ?? COLLECTION_A;
      const collection = collections.find(item => item.id === tenant) ?? collections[0]!;
      await route.fulfill({ json: { ...collection, currency: "RUB", legacyLabelOrigins: [] } });
      return;
    }
    if (path === `/api/v1/offline/collections/${COLLECTION_A}/snapshot`) {
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    if (path.startsWith(`/api/v1/offline/collections/${COLLECTION_A}/files/`)) {
      await route.fulfill({
        status: 404,
        json: { error: "file is unavailable", code: "file_unavailable" },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    await route.fulfill({ json: [] });
  });
}

async function seedSavedCollection(page: Page, snapshot: OfflineSnapshotV1, preferredCollectionId: string) {
  const instanceId = new URL(page.url()).origin;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      snapshot,
      preferredCollectionId,
      preferencesKey,
      sessionCacheKey,
      user,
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
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
      db.close();

      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId: preferredCollectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId,
      principalId: USER_A,
      snapshot,
      preferredCollectionId,
      preferencesKey,
      sessionCacheKey,
      user,
    }
  );
}

async function prepareOnlineApp(
  page: Page,
  context: BrowserContext,
  baseURL: string,
  preferredCollectionId = COLLECTION_A
) {
  const snapshot = makeSnapshot(COLLECTION_A, "snap_home", { name: "Дом" });
  await mockOnlineApi(page, snapshot);
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });
  await page.goto("/");
  await expect(page.locator("#login-form")).toBeVisible();
  await context.addCookies([{ url: baseURL, name: "hb.auth.session", value: "true" }]);
  await seedSavedCollection(page, snapshot, preferredCollectionId);
}

async function selectedCollectionId(page: Page): Promise<string | null> {
  return page.evaluate(key => {
    const raw = localStorage.getItem(key);
    return raw ? ((JSON.parse(raw) as { collectionId?: string | null }).collectionId ?? null) : null;
  }, preferencesKey);
}

test.describe("Online collection switching with a saved offline copy", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("keeps an online collection without an offline copy selected after reload", async ({
    page,
    context,
    baseURL,
  }) => {
    await prepareOnlineApp(page, context, baseURL!);

    await page.goto("/profile");
    const selector = page.getByRole("combobox", { name: "Выбрать коллекцию" });
    await expect(selector).toContainText("Дом");
    await expect(page.getByTestId("offline-status")).toContainText("Онлайн");

    await selector.click();
    await Promise.all([page.waitForEvent("load"), page.getByRole("option", { name: "Дача" }).click()]);

    await expect(selector).toContainText("Дача");
    expect(await selectedCollectionId(page)).toBe(COLLECTION_B);
    await page.waitForTimeout(1_000);
    await expect(selector).toContainText("Дача");
    expect(await selectedCollectionId(page)).toBe(COLLECTION_B);
  });

  test("shows a saved copy offline without overwriting an unsaved preference", async ({ page, context, baseURL }) => {
    await prepareOnlineApp(page, context, baseURL!, COLLECTION_B);
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
    });

    await page.goto("/profile");

    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дом");
    expect(await selectedCollectionId(page)).toBe(COLLECTION_B);
  });
});
