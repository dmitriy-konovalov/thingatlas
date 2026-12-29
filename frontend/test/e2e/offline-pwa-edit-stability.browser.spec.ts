import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ITEM_ID = examples.ids.itemDrill!;
const LOCATION_ID = examples.ids.locationAttic!;

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";
const onlineFlagKey = "test:offline-edit-online";
const PNG_BYTES = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII=",
  "base64"
);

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

function snapshotFixture(): OfflineSnapshotV1 {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.snapshotVersion = "snap_edit_stability";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  snapshot.write = {
    contractVersion: 1,
    stateRevision: 42,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
  };
  return snapshot;
}

interface MockApi {
  snapshotRequests: string[];
  mutations: string[];
  updateEntity(entityId: string, patch: Record<string, unknown>): void;
}

async function mockEditApi(context: BrowserContext, initialSnapshot: OfflineSnapshotV1): Promise<MockApi> {
  const snapshot = structuredClone(initialSnapshot);
  let snapshotGeneration = 0;
  const api: MockApi = {
    snapshotRequests: [],
    mutations: [],
    updateEntity(entityId, patch) {
      const entity = snapshot.entities.find(entry => entry.id === entityId);
      if (entity) {
        Object.assign(entity, patch);
      }
    },
  };
  await context.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (method !== "GET" && method !== "HEAD" && method !== "OPTIONS") {
      api.mutations.push(`${method} ${path}`);
    }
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
            id: COLLECTION_A,
            name: snapshot.collection.name,
            role: "owner",
            commercialStatus: "active",
            currency: snapshot.collection.currency,
            legacyLabelOrigins: snapshot.collection.legacyLabelOrigins,
            labelSettings: snapshot.collection.labelSettings,
          },
        ],
      });
      return;
    }
    if (path === "/api/v1/groups") {
      await route.fulfill({
        json: {
          id: COLLECTION_A,
          name: snapshot.collection.name,
          currency: snapshot.collection.currency,
          commercialStatus: "active",
          role: "owner",
          legacyLabelOrigins: snapshot.collection.legacyLabelOrigins,
          labelSettings: snapshot.collection.labelSettings,
          createdAt: snapshot.capturedAt,
          updatedAt: snapshot.capturedAt,
        },
      });
      return;
    }
    if (path === "/api/v1/tags") {
      await route.fulfill({ json: snapshot.tags });
      return;
    }
    if (path === "/api/v1/entity-types") {
      await route.fulfill({ json: snapshot.entityTypes });
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      api.snapshotRequests.push(path);
      snapshotGeneration += 1;
      const response = structuredClone(snapshot);
      response.snapshotVersion = `${initialSnapshot.snapshotVersion}_${snapshotGeneration}`;
      await route.fulfill({ json: response, headers: { "Cache-Control": "no-store" } });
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
      return;
    }
    await route.fulfill({ json: {} });
  });
  return api;
}

async function prepareSession(page: Page, context: BrowserContext, baseURL: string | undefined): Promise<void> {
  await context.addInitScript(onlineFlagKey => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get() {
        return window.localStorage.getItem(onlineFlagKey) === "true";
      },
    });
  }, onlineFlagKey);
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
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
        if (!database.objectStoreNames.contains("queue")) {
          database.createObjectStore("queue", { keyPath: ["instanceId", "principalId", "collectionId", "commandId"] });
        }
        if (!database.objectStoreNames.contains("overlays")) {
          database.createObjectStore("overlays", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
          });
        }
        if (!database.objectStoreNames.contains("confirmedResults")) {
          database.createObjectStore("confirmedResults", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
          });
        }
        if (!database.objectStoreNames.contains("outgoingFiles")) {
          database.createObjectStore("outgoingFiles", {
            keyPath: ["instanceId", "principalId", "collectionId", "commandId", "fileId"],
          });
        }
        if (!database.objectStoreNames.contains("leases")) {
          database.createObjectStore("leases", { keyPath: ["instanceId", "principalId", "collectionId", "key"] });
        }
      };
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      await new Promise<void>((resolve, reject) => {
        const tx = db.transaction(["principals", "versions", "copies"], "readwrite");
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

async function readQueue(page: Page): Promise<Array<Record<string, unknown>>> {
  return page.evaluate(async () => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open("thingatlas-offline");
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    try {
      return await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
        const tx = db.transaction("queue", "readonly");
        const request = tx.objectStore("queue").getAll();
        request.onsuccess = () => resolve(request.result as Array<Record<string, unknown>>);
        request.onerror = () => reject(request.error);
      });
    } finally {
      db.close();
    }
  });
}

async function installFormRemovalObserver(page: Page, saveTestId: string): Promise<void> {
  await page.evaluate(testId => {
    const saveButton = document.querySelector(`[data-testid="${testId}"]`);
    const container = saveButton?.closest(".space-y-6") ?? saveButton?.closest("section") ?? null;
    const state = window as unknown as {
      __editFormRemoved: number;
      __editFormContainer: Element | null;
    };
    state.__editFormRemoved = 0;
    state.__editFormContainer = container;
    const observer = new MutationObserver(mutations => {
      for (const mutation of mutations) {
        for (const node of mutation.removedNodes) {
          if (
            state.__editFormContainer &&
            (node === state.__editFormContainer ||
              (node instanceof Element && node.contains(state.__editFormContainer)))
          ) {
            state.__editFormRemoved += 1;
          }
        }
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });
  }, saveTestId);
}

async function formRemovalCount(page: Page): Promise<number> {
  return page.evaluate(() => {
    const state = window as unknown as { __editFormRemoved?: number };
    return state.__editFormRemoved ?? -1;
  });
}

async function triggerForegroundReturn(page: Page): Promise<void> {
  await page.evaluate(
    ({ onlineFlagKey }) => {
      window.localStorage.setItem(onlineFlagKey, "true");
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new PageTransitionEvent("pageshow"));
    },
    { onlineFlagKey }
  );
}

test.describe("Offline PWA editor stability", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("keeps the item edit form mounted and preserves edits across a background return", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    const api = await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Cordless drill");
    const description = page.locator("textarea").first();
    await expect(description).toHaveValue("18 V");

    await nameInput.fill("Локальное имя предмета");
    await installFormRemovalObserver(page, "item-save-details");
    const requestsBefore = api.snapshotRequests.length;
    api.updateEntity(ITEM_ID, { description: "Обновлено с сервера" });

    await triggerForegroundReturn(page);
    await expect.poll(() => api.snapshotRequests.length, { timeout: 15_000 }).toBeGreaterThan(requestsBefore);
    await expect(description).toHaveValue("Обновлено с сервера", { timeout: 15_000 });

    await expect(nameInput).toHaveValue("Локальное имя предмета");
    expect(await formRemovalCount(page)).toBe(0);
  });

  test("keeps the location edit form mounted and preserves edits across a background return", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    const api = await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/location/${LOCATION_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Attic");
    const description = page.locator("textarea").first();
    await expect(description).toHaveValue("");

    await nameInput.fill("Локальное место");
    await installFormRemovalObserver(page, "location-save");
    const requestsBefore = api.snapshotRequests.length;
    api.updateEntity(LOCATION_ID, { description: "Описание места с сервера" });

    await triggerForegroundReturn(page);
    await expect.poll(() => api.snapshotRequests.length, { timeout: 15_000 }).toBeGreaterThan(requestsBefore);
    await expect(description).toHaveValue("Описание места с сервера", { timeout: 15_000 });

    await expect(nameInput).toHaveValue("Локальное место");
    expect(await formRemovalCount(page)).toBe(0);
  });

  test("refreshes prepared attachments added from the item edit form", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    test.skip(
      browserName === "webkit",
      "Playwright WebKit ephemeral contexts cannot store Blobs in IndexedDB: the local photo upload reports a storage error"
    );
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/edit`, { waitUntil: "domcontentloaded" });
    const attachmentsBlock = page.getByTestId("entity-edit-attachments-slot");
    await expect(attachmentsBlock).toBeVisible();
    await attachmentsBlock.locator('input[type="file"]').setInputFiles({
      name: "offline-photo.png",
      mimeType: "image/png",
      buffer: PNG_BYTES,
    });

    const photoRow = attachmentsBlock.locator("li").filter({ hasText: "offline-photo.png" }).first();
    await expect(photoRow).toBeVisible();
    await expect(photoRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute("data-phase", "local");
    expect(await readQueue(page)).toHaveLength(1);
  });

  test("saving an unchanged item closes editing, shows the success toast and queues nothing", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    const api = await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Cordless drill");

    await page.getByTestId("item-save-details").click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
    await expect(page.locator("[data-sonner-toast]").filter({ hasText: "Предмет сохранён" }).first()).toBeVisible();
    expect(await readQueue(page)).toHaveLength(0);
    expect(api.mutations.filter(entry => entry.startsWith("POST /api/v1/offline/"))).toEqual([]);
  });

  test("saving changed item fields still queues a local update and shows the status", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Cordless drill");
    await nameInput.fill("Изменённый предмет");
    await page.getByTestId("item-save-details").click();

    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
    await expect(
      page.locator("[data-sonner-toast]").filter({ hasText: "Сохранено на устройстве" }).first()
    ).toBeVisible();
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");
    const queue = await readQueue(page);
    expect(queue).toHaveLength(1);
    expect(queue[0]).toMatchObject({
      type: "entity.update",
      intent: {
        entityId: ITEM_ID,
        scalars: { set: { name: "Изменённый предмет" } },
      },
    });
  });

  test("saving an unchanged location closes editing, shows the success toast and queues nothing", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    const api = await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/location/${LOCATION_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Attic");

    await page.getByTestId("location-save").click();
    await expect(page).toHaveURL(new RegExp(`/location/${LOCATION_ID}$`));
    await expect(
      page.locator("[data-sonner-toast]").filter({ hasText: "Место хранения обновлено" }).first()
    ).toBeVisible();
    expect(await readQueue(page)).toHaveLength(0);
    expect(api.mutations.filter(entry => entry.startsWith("POST /api/v1/offline/"))).toEqual([]);
  });

  test("saving changed location fields still queues a local update and shows the status", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = snapshotFixture();
    await mockEditApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/location/${LOCATION_ID}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue("Attic");
    await nameInput.fill("Изменённое место");
    await page.getByTestId("location-save").click();

    await expect(page).toHaveURL(new RegExp(`/location/${LOCATION_ID}$`));
    await expect(
      page.locator("[data-sonner-toast]").filter({ hasText: "Сохранено на устройстве" }).first()
    ).toBeVisible();
    await expect(page.getByTestId("location-write-status")).toHaveAttribute("data-phase", "local");
    const queue = await readQueue(page);
    expect(queue).toHaveLength(1);
    expect(queue[0]).toMatchObject({
      type: "entity.update",
      intent: {
        entityId: LOCATION_ID,
        scalars: { set: { name: "Изменённое место" } },
      },
    });
  });
});
