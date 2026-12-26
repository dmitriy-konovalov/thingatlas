import { expect, test } from "@playwright/test";
import type { Page, Route } from "@playwright/test";
import { COLLECTION_A, ENTITY_ID, TAG_ID, USER_A, USER_B, makeSnapshot } from "../support/offline-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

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
  groupIds: [COLLECTION_A],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

const entityType = { id: "type-item", name: "Item", description: "", isLocation: false, icon: "" };

const entity = {
  id: ENTITY_ID,
  name: "Cordless drill",
  description: "",
  quantity: 1,
  archived: false,
  insured: false,
  assetId: "000-001",
  attachments: [],
  children: [],
  createdAt: "2026-12-01T10:00:00Z",
  updatedAt: "2026-12-01T10:00:00Z",
  entityType,
  fields: [],
  itemCount: 0,
  lifetimeWarranty: false,
  manufacturer: "",
  modelNumber: "",
  notes: "",
  purchaseDate: null,
  purchaseFrom: "",
  purchasePrice: 0,
  serialNumber: "",
  soldDate: null,
  soldNotes: "",
  soldPrice: 0,
  soldTo: "",
  syncChildEntityLocations: false,
  tags: [],
  totalPrice: 0,
  warrantyDetails: "",
  warrantyExpires: null,
  parent: null,
  location: null,
};

function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>(res => {
    resolve = res;
  });
  return { promise, resolve };
}

async function seedOfflineCopy(
  page: Page,
  collectionId: string,
  principalId: string,
  snapshot: OfflineSnapshotV1,
  options: { cachedUser?: boolean; cachedUserName?: string } = {}
) {
  const instanceId = new URL(page.url()).origin;
  const cachedUser = options.cachedUser ?? true;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      collectionId,
      snapshot,
      cachedUser,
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
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
      db.close();

      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId, language: "ru" }));
      if (cachedUser) {
        localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
      }
    },
    {
      databaseName: "thingatlas-offline",
      instanceId,
      principalId,
      collectionId,
      snapshot,
      cachedUser,
      preferencesKey,
      sessionCacheKey,
      user: { ...user, id: principalId, name: options.cachedUserName ?? user.name },
    }
  );
}

type MockOptions = {
  snapshot: OfflineSnapshotV1;
  holdFirstSnapshot?: boolean;
  holdUserSelf?: boolean;
  holdStatus?: boolean;
  staleTenantUser?: typeof user;
};

async function mockOfflineApi(page: Page, options: MockOptions) {
  const writes: Array<{ method: string; path: string }> = [];
  const userSelfCalls: Array<string | undefined> = [];
  let offline = false;
  let snapshotCalls = 0;
  let releaseFirstSnapshot: (() => void) | null = null;
  const firstSnapshotRequested = deferred();

  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (method !== "GET") {
      writes.push({ method, path });
    }
    if (offline) {
      await route.abort("internetdisconnected");
      return;
    }

    if (path === `/api/v1/offline/collections/${COLLECTION_A}/snapshot`) {
      snapshotCalls += 1;
      if (options.holdFirstSnapshot && snapshotCalls === 1) {
        await new Promise<void>(resolve => {
          releaseFirstSnapshot = resolve;
          firstSnapshotRequested.resolve();
        });
      }
      await route.fulfill({
        json: options.snapshot,
        headers: { "Cache-Control": "no-store" },
      });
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

    if (path === "/api/v1/status") {
      if (options.holdStatus) {
        await new Promise<void>(() => {});
        return;
      }
      await route.fulfill({ json: status });
      return;
    }
    if (path === "/api/v1/users/self") {
      const tenant = request.headers()["x-tenant"];
      userSelfCalls.push(tenant);
      if (options.holdUserSelf) {
        await new Promise<void>(() => {});
        return;
      }
      if (options.staleTenantUser && tenant === COLLECTION_A) {
        await route.fulfill({
          status: 403,
          json: { error: "user does not have access to the requested tenant" },
        });
        return;
      }
      await route.fulfill({ json: { item: options.staleTenantUser ?? user } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [{ id: COLLECTION_A, name: "Home", role: "owner", commercialStatus: "active" }],
      });
      return;
    }
    if (path === "/api/v1/groups") {
      await route.fulfill({
        json: { id: COLLECTION_A, name: "Home", currency: "RUB", commercialStatus: "active" },
      });
      return;
    }
    if (path === "/api/v1/entity-types") {
      await route.fulfill({ json: [entityType] });
      return;
    }
    if (path === "/api/v1/tags") {
      await route.fulfill({
        json: [
          {
            id: TAG_ID,
            parentId: "00000000-0000-0000-0000-000000000000",
            name: "Tools",
            description: "",
            color: "",
            icon: "",
          },
        ],
      });
      return;
    }
    if (path === "/api/v1/entities/tree") {
      await route.fulfill({ json: [] });
      return;
    }
    if (path === `/api/v1/entities/${ENTITY_ID}/path`) {
      await route.fulfill({ json: [] });
      return;
    }
    if (path === `/api/v1/entities/${ENTITY_ID}`) {
      await route.fulfill({ json: entity });
      return;
    }
    if (path === "/api/v1/entities") {
      if (url.searchParams.has("parentIds")) {
        await route.fulfill({ json: { items: [], total: 0 } });
      } else {
        await route.fulfill({ json: { items: [entity], total: 1 } });
      }
      return;
    }

    await route.fulfill({ json: [] });
  });

  return {
    writes,
    userSelfCalls,
    setOffline(value: boolean) {
      offline = value;
    },
    async releaseSnapshot() {
      releaseFirstSnapshot?.();
      releaseFirstSnapshot = null;
    },
    firstSnapshotRequested: firstSnapshotRequested.promise,
  };
}

test.describe("Offline PWA status and write blocking", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("shows syncing, online and offline states and restores online actions", async ({ page, context, baseURL }) => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_v1", { name: "Home", entityName: "Cordless drill" });
    const api = await mockOfflineApi(page, { snapshot, holdFirstSnapshot: true });

    await page.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot);

    await page.goto("/home");
    await api.firstSnapshotRequested;
    const statusBadge = page.getByTestId("offline-status");
    await expect(statusBadge).toContainText("Синхронизация");
    const syncIcon = statusBadge.locator("svg");
    await expect(syncIcon).toHaveClass(/animate-spin/);
    await expect(syncIcon).toHaveCSS("animation-direction", "reverse");
    await page.keyboard.press("Shift+Digit1");
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await api.releaseSnapshot();
    await expect(statusBadge).toContainText("Онлайн");

    // A form opened before disconnecting must not be able to send a write.
    await page.keyboard.press("Shift+Digit3");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Offline tag");

    api.setOffline(true);
    await context.setOffline(true);
    await expect(statusBadge).toContainText("Офлайн");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();

    // The route guard is exercised in the offline state without a service
    // worker while API requests keep failing.
    await context.setOffline(false);
    await page.goto(`/item/${ENTITY_ID}/edit`);
    await expect(page).toHaveURL(new RegExp(`/item/${ENTITY_ID}$`));
    await expect(page.getByRole("button", { name: "Сохранить" })).toHaveCount(0);

    await page.goto("/home");
    await expect(statusBadge).toContainText("Офлайн");
    await page.keyboard.press("Shift+Digit1");
    await expect(page.getByRole("dialog")).toHaveCount(0);

    api.setOffline(false);
    await page.evaluate(() => window.dispatchEvent(new Event("online")));
    await expect(statusBadge).toContainText("Онлайн");
    await page.keyboard.press("Shift+Digit1");
    await expect(page.getByRole("dialog")).toBeVisible();
    expect(api.writes).toEqual([]);
  });

  test("keeps the status indicator visible and non-overlapping on a phone", async ({ page, context, baseURL }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const snapshot = makeSnapshot(COLLECTION_A, "snap_mobile", { name: "Home" });
    await mockOfflineApi(page, { snapshot });
    await page.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot);

    await page.goto("/home");
    const statusBadge = page.getByTestId("offline-status");
    await expect(statusBadge).toContainText("Онлайн");

    const header = page.locator(".app-header");
    const statusBox = await statusBadge.boundingBox();
    const headerBox = await header.boundingBox();
    expect(statusBox).not.toBeNull();
    expect(headerBox).not.toBeNull();
    expect(statusBox!.y).toBeGreaterThanOrEqual(headerBox!.y + headerBox!.height - 1);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

test.describe("Offline PWA cold start identity", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("uses the cached identity without waiting for the auth request when the browser is offline", async ({
    page,
    context,
    baseURL,
  }) => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_offline_identity", { name: "Home" });
    const api = await mockOfflineApi(page, { snapshot, holdUserSelf: true });

    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot);
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
    });

    await page.goto("/home", { waitUntil: "domcontentloaded" });
    await expect(page.getByText("Cordless drill").first()).toBeVisible();
    expect(api.userSelfCalls).toEqual([]);
  });

  test("opens the saved copy offline after the session cookie has expired", async ({ page }) => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_offline_expired_session", { name: "Home" });
    const api = await mockOfflineApi(page, { snapshot, holdUserSelf: true });

    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot);
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
    });

    await page.goto("/home", { waitUntil: "domcontentloaded" });
    await expect(page.getByText("Cordless drill").first()).toBeVisible();
    expect(api.userSelfCalls).toEqual([]);
  });

  test("opens immediately from the cached identity when iOS reports online but requests hang", async ({
    page,
    context,
    baseURL,
  }) => {
    const cachedUserName = "Cached offline user";
    const snapshot = makeSnapshot(COLLECTION_A, "snap_offline_identity_timeout", { name: "Home" });
    const api = await mockOfflineApi(page, { snapshot, holdUserSelf: true, holdStatus: true });

    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot, { cachedUserName });

    await page.goto("/home", { waitUntil: "domcontentloaded" });
    // The blocked routes stay pending, so the rendered name must come from the cached identity.
    await expect(page.getByText(`Добро пожаловать, ${cachedUserName}`, { exact: true })).toBeVisible({
      timeout: 12_000,
    });
    await expect(page.getByRole("link", { name: "Cordless drill", exact: true }).first()).toBeVisible({
      timeout: 12_000,
    });
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Home", {
      timeout: 2_500,
    });
    expect(api.userSelfCalls.length).toBeGreaterThan(0);
  });

  test("replaces the cached identity when the server rejects the previous collection", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(60_000);
    const snapshot = makeSnapshot(COLLECTION_A, "snap_offline_identity_tenant", { name: "Home" });
    const switchedUser = {
      ...user,
      id: USER_B,
      name: "Switch",
      email: "switched@example.com",
    };
    const api = await mockOfflineApi(page, { snapshot, staleTenantUser: switchedUser });

    await page.goto("/");
    await expect(page.locator("#login-form")).toBeVisible();
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
    await seedOfflineCopy(page, COLLECTION_A, USER_A, snapshot);

    await page.goto("/home", { waitUntil: "domcontentloaded" });
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() => {
          const raw = localStorage.getItem("homebox/offline/session");
          return raw ? (JSON.parse(raw) as { user?: { email?: string } }).user?.email : null;
        })
      )
      .toBe(switchedUser.email);
    await expect
      .poll(
        () => {
          const rejected = api.userSelfCalls.indexOf(COLLECTION_A);
          return rejected !== -1 && api.userSelfCalls.slice(rejected + 1).includes(undefined);
        },
        { timeout: 12_000, message: "A rejected collection triggers an unscoped identity request" }
      )
      .toBe(true);
  });
});

test.describe("Offline PWA cold start", () => {
  test.use({ locale: "ru-RU" });

  test("opens offline from the precached shell and restores access when the server returns", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    test.skip(browserName === "webkit", "Playwright WebKit cannot reload a service-worker shell while offline");
    const login = await context.request.post(`${baseURL}/api/v1/users/login`, {
      data: { username: "demo@example.com", password: "demodemo", stayLoggedIn: true },
    });
    expect(login.status(), await login.text()).toBe(200);

    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await expect
      .poll(
        async () => page.evaluate(async () => (await navigator.serviceWorker.getRegistration())?.active?.state ?? ""),
        { timeout: 15_000 }
      )
      .toBe("activated");

    await page.goto("/offline");
    await expect(page.getByTestId("offline-cold-start-readiness")).toHaveAttribute("data-state", "ready");

    const seeded = await page.evaluate(async collectionId => {
      const user = (await (await fetch("/api/v1/users/self")).json()).item;
      const groups = (await (await fetch("/api/v1/groups/all")).json()) as Array<{ id: string }>;
      const targetGroup =
        groups.find(group => group.id === user.defaultGroupId) ?? groups.find(group => group.id === collectionId);
      const groupId = targetGroup?.id ?? collectionId;
      const snapshot = await (
        await fetch(`/api/v1/offline/collections/${groupId}/snapshot`, { cache: "no-store" })
      ).json();
      return { user, groupId, snapshot };
    }, COLLECTION_A);
    expect(seeded.snapshot.collectionId).toBe(seeded.groupId);
    const snapshot = seeded.snapshot as OfflineSnapshotV1;
    const isLocationType = (entity: OfflineSnapshotV1["entities"][number]) =>
      snapshot.entityTypes.find(entry => entry.id === entity.entityTypeId)?.isLocation === true;
    const entity = snapshot.entities.find(entry => !isLocationType(entry)) ?? snapshot.entities[0]!;
    const isLocation = isLocationType(entity);
    const entityPath = isLocation ? `/location/${entity.id}` : `/item/${entity.id}`;

    await seedOfflineCopy(page, seeded.groupId, seeded.user.id, snapshot, { cachedUser: true });
    await page.goto("/home");
    const statusBadge = page.getByTestId("offline-status");
    await expect(statusBadge).toContainText("Онлайн");

    await context.setOffline(true);
    await expect(statusBadge).toContainText("Офлайн");

    // Cold offline start: reload the app shell from the precached service worker
    // with no API available.
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(statusBadge).toContainText("Офлайн");

    await context.setOffline(false);
    await page.evaluate(() => window.dispatchEvent(new Event("online")));
    await expect(statusBadge).toContainText("Онлайн");

    // Ordinary online actions return after the server confirms access.
    await page.goto(entityPath);
    await expect(statusBadge).toContainText("Онлайн");
    if (isLocation) {
      await page.getByRole("button", { name: "Редактировать" }).click();
    } else {
      await page.locator(`a[href="${entityPath}/edit"]`).click();
    }
    await expect(page).toHaveURL(new RegExp(`${entityPath}/edit$`));
    await expect(page.getByRole("button", { name: "Сохранить" }).first()).toBeVisible();
  });
});
