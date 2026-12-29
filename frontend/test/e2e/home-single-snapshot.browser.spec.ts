import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "../../lib/offline/types";

const COLLECTION_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const USER_ID = "11111111-1111-4111-8111-111111111111";
const ITEM_TYPE = "22222222-2222-4222-8222-222222222222";
const LOCATION_TYPE = "33333333-3333-4333-8333-333333333333";
const TAG_TOOLS = "44444444-4444-4444-8444-444444444444";
const ATTIC_A = "50000000-0000-4000-8000-000000000001";
const DOCK_B = "50000000-0000-4000-8000-000000000002";
const DRILL_A = "60000000-0000-4000-8000-000000000001";
const KAYAK_B = "60000000-0000-4000-8000-000000000002";
const NIL_UUID = "00000000-0000-0000-0000-000000000000";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

const user = {
  id: USER_ID,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A, COLLECTION_B],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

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

const collections = [
  { id: COLLECTION_A, name: "Дом", role: "owner", commercialStatus: "active" },
  { id: COLLECTION_B, name: "Дача", role: "owner", commercialStatus: "active" },
];

const entityTypeItem = { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" };
const entityTypeLocation = { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" };

const tagTools = {
  id: TAG_TOOLS,
  parentId: NIL_UUID,
  name: "Инструменты",
  description: "",
  color: "",
  icon: "",
};

const locationA = {
  id: ATTIC_A,
  name: "Чердак",
  quantity: 1,
  assetId: "000-001",
  description: "",
  archived: false,
  insured: false,
  itemCount: 1,
  purchasePrice: 0,
  soldDate: "",
  tags: [],
  createdAt: "2026-01-01T10:00:00Z",
  updatedAt: "2026-01-02T10:00:00Z",
  entityType: entityTypeLocation,
};

const itemA = {
  ...locationA,
  id: DRILL_A,
  name: "Cordless drill",
  assetId: "000-042",
  itemCount: 0,
  parent: { ...locationA },
  tags: [tagTools],
  purchasePrice: 1234.5,
  entityType: entityTypeItem,
};

const locationB = {
  ...locationA,
  id: DOCK_B,
  name: "Причал",
  assetId: "000-010",
};

const itemB = {
  ...itemA,
  id: KAYAK_B,
  name: "Cabin kayak",
  assetId: "000-100",
  parent: { ...locationB },
  tags: [],
  purchasePrice: 5000,
};

type Deferred = { promise: Promise<void>; resolve: () => void };

function deferred(): Deferred {
  let resolve!: () => void;
  const promise = new Promise<void>(r => {
    resolve = r;
  });
  return { promise, resolve };
}

type ApiKey =
  | "status"
  | "self"
  | "settings"
  | "collections"
  | "group"
  | "stats"
  | "recentItems"
  | "locations"
  | "allLocations"
  | "tags"
  | "tree"
  | "entityTypes"
  | "currencies"
  | "other";

interface HomeApi {
  requests: ApiKey[];
  hold: Set<ApiKey>;
  gates: Map<ApiKey, Deferred>;
  revision: number;
  failStatsOnce: boolean;
  releaseAll(): void;
}

function createHomeApi(): HomeApi {
  const api: HomeApi = {
    requests: [],
    hold: new Set<ApiKey>(),
    gates: new Map<ApiKey, Deferred>(),
    revision: 1,
    failStatsOnce: false,
    releaseAll() {
      for (const gate of api.gates.values()) {
        gate.resolve();
      }
      api.gates.clear();
    },
  };
  return api;
}

function classify(url: URL): ApiKey {
  const path = url.pathname;
  if (path === "/api/v1/status") return "status";
  if (path === "/api/v1/users/self") return "self";
  if (path === "/api/v1/users/self/settings") return "settings";
  if (path === "/api/v1/groups/all") return "collections";
  if (path === "/api/v1/groups/statistics") return "stats";
  if (path === "/api/v1/groups/currencies") return "currencies";
  if (path === "/api/v1/groups") return "group";
  if (path === "/api/v1/tags") return "tags";
  if (path === "/api/v1/entity-types") return "entityTypes";
  if (path === "/api/v1/entities/tree") return "tree";
  if (path === "/api/v1/entities") {
    if (url.searchParams.get("isLocation") === "true") {
      return url.searchParams.get("filterChildren") === "true" ? "locations" : "allLocations";
    }
    return "recentItems";
  }
  return "other";
}

function collectionData(tenant: string) {
  if (tenant === COLLECTION_B) {
    return {
      id: COLLECTION_B,
      name: "Дача",
      items: [itemB],
      locations: [locationB],
      tags: [] as (typeof tagTools)[],
      stats: {
        totalItemPrice: 5000,
        totalItems: 1,
        totalLocations: 1,
        totalTags: 0,
        totalUsers: 1,
        totalWithWarranty: 0,
      },
    };
  }
  return {
    id: COLLECTION_A,
    name: "Дом",
    items: [itemA],
    locations: [locationA],
    tags: [tagTools],
    stats: {
      totalItemPrice: 1234.5,
      totalItems: 2,
      totalLocations: 1,
      totalTags: 1,
      totalUsers: 1,
      totalWithWarranty: 0,
    },
  };
}

async function installHomeApi(page: Page, api: HomeApi) {
  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const key = classify(url);
    const tenant = request.headers()["x-tenant"] ?? COLLECTION_A;
    api.requests.push(key);

    if (api.hold.has(key)) {
      let gate = api.gates.get(key);
      if (!gate) {
        gate = deferred();
        api.gates.set(key, gate);
      }
      await gate.promise;
    }

    if (key === "status") {
      await route.fulfill({ json: status });
      return;
    }
    if (key === "self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (key === "settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (key === "collections") {
      await route.fulfill({ json: collections });
      return;
    }
    if (key === "group") {
      const data = collectionData(tenant);
      await route.fulfill({
        json: {
          id: data.id,
          name: data.name,
          currency: "RUB",
          role: "owner",
          commercialStatus: "active",
          legacyLabelOrigins: [],
          labelSettings: { showDescription: false, showLocation: true, showTags: false },
          createdAt: "2026-01-01T00:00:00Z",
          updatedAt: "2026-01-01T00:00:00Z",
        },
      });
      return;
    }
    if (key === "stats") {
      if (api.failStatsOnce) {
        api.failStatsOnce = false;
        await route.fulfill({ status: 500, json: { error: "stats unavailable" } });
        return;
      }
      const stats = { ...collectionData(tenant).stats };
      if (tenant === COLLECTION_A && api.revision > 1) {
        stats.totalItemPrice += 1000;
        stats.totalItems += 1;
      }
      await route.fulfill({ json: stats });
      return;
    }
    if (key === "recentItems") {
      const items = collectionData(tenant).items.map(item =>
        tenant === COLLECTION_A && api.revision > 1 ? { ...item, name: `${item.name} updated` } : item
      );
      await route.fulfill({ json: { items, page: 1, pageSize: 5, total: items.length, totalPrice: 1234.5 } });
      return;
    }
    if (key === "locations" || key === "allLocations") {
      await route.fulfill({ json: { items: collectionData(tenant).locations } });
      return;
    }
    if (key === "tags") {
      await route.fulfill({ json: collectionData(tenant).tags });
      return;
    }
    if (key === "tree") {
      await route.fulfill({ json: [] });
      return;
    }
    if (key === "entityTypes") {
      await route.fulfill({ json: [entityTypeItem, entityTypeLocation] });
      return;
    }
    if (key === "currencies") {
      await route.fulfill({ json: [{ code: "RUB", decimals: 2 }] });
      return;
    }
    await route.fulfill({ json: [] });
  });
}

async function installFrameRecorder(page: Page) {
  await page.addInitScript(() => {
    const target = window as unknown as { __mainFrames: string[] };
    target.__mainFrames = [];
    const capture = () => {
      const main = document.querySelector("main");
      if (!main) return;
      const text = main.innerText ?? "";
      const frames = target.__mainFrames;
      if (frames[frames.length - 1] !== text) {
        frames.push(text);
      }
    };
    new MutationObserver(capture).observe(document, { childList: true, subtree: true, characterData: true });
    document.addEventListener("DOMContentLoaded", capture);
  });
}

async function installWebSocketStub(page: Page) {
  await page.addInitScript(() => {
    interface StubSocket {
      url: string;
      onopen: ((event: Event) => void) | null;
      onclose: ((event: Event) => void) | null;
      onerror: ((event: Event) => void) | null;
      onmessage: ((event: { data: string }) => void) | null;
      close(): void;
    }
    const sockets: StubSocket[] = [];
    class MockWebSocket implements StubSocket {
      url: string;
      onopen: ((event: Event) => void) | null = null;
      onclose: ((event: Event) => void) | null = null;
      onerror: ((event: Event) => void) | null = null;
      onmessage: ((event: { data: string }) => void) | null = null;
      constructor(url: string) {
        this.url = url;
        sockets.push(this);
        setTimeout(() => this.onopen?.(new Event("open")), 0);
      }
      close() {
        this.onclose?.(new Event("close"));
      }
    }
    const target = window as unknown as { __sockets: StubSocket[]; WebSocket: unknown };
    target.__sockets = sockets;
    target.WebSocket = MockWebSocket;
  });
}

async function prepareOnlinePage(page: Page, baseURL: string) {
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    if (!localStorage.getItem("homebox/preferences/location")) {
      localStorage.setItem("homebox/preferences/location", JSON.stringify({ language: "ru" }));
    }
  });
  await page.context().addCookies([
    { url: baseURL, name: "hb.auth.session", value: "true" },
    { url: baseURL, name: "hb.auth.attachment_token", value: "test-token" },
  ]);
}

async function readMainFrames(page: Page): Promise<string[]> {
  return page.evaluate(() => (window as unknown as { __mainFrames: string[] }).__mainFrames);
}

function expectNoLoadingOrEmptyFrames(frames: string[]) {
  for (const frame of frames) {
    expect(frame).not.toContain("Загрузка…");
    expect(frame).not.toContain("Ничего не найдено");
    expect(frame).not.toContain("Элементы не найдены");
  }
}

async function expectHomeA(page: Page, expectedItems = "2") {
  await expect(page.getByText("Сводка")).toBeVisible();
  await expect(page.locator("[data-card]").filter({ hasText: "Общая стоимость" })).toContainText(/1\s*234,50\s*₽/u);
  await expect(page.locator("[data-card]").filter({ hasText: "Всего предметов" })).toContainText(expectedItems);
  await expect(page.locator("[data-card]").filter({ hasText: "Всего меток" })).toContainText("1");
  await expect(page.getByText("Cordless drill").first()).toBeVisible();
  await expect(page.getByText("Чердак").first()).toBeVisible();
  await expect(page.getByText("Инструменты").first()).toBeVisible();
}

test.describe("Home single snapshot", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU", viewport: { width: 1280, height: 800 } });

  test("renders home once with complete data after delayed API responses", async ({ page, baseURL }) => {
    const api = createHomeApi();
    for (const key of ["group", "stats", "recentItems", "locations", "tags"] as const) {
      api.hold.add(key);
    }
    await prepareOnlinePage(page, baseURL!);
    await installFrameRecorder(page);
    await installWebSocketStub(page);
    await installHomeApi(page, api);

    await page.goto("/home");
    await expect
      .poll(() =>
        (["group", "stats", "recentItems", "locations", "tags"] as const).filter(key => !api.requests.includes(key))
      )
      .toEqual([]);

    await expect(page.getByRole("link", { name: "Главная", exact: true })).toBeVisible();
    await expect(page.getByText("Сводка")).toHaveCount(0);
    await expect(page.getByText("Загрузка…")).toHaveCount(0);
    await expect(page.getByText("Ничего не найдено")).toHaveCount(0);
    await expect(page.getByText("Элементы не найдены")).toHaveCount(0);
    expect(await page.locator("main").innerText()).not.toContain("0");

    api.releaseAll();
    await expectHomeA(page);

    const frames = await readMainFrames(page);
    expectNoLoadingOrEmptyFrames(frames);
    const loadedFrames = frames.filter(frame => frame.includes("Сводка"));
    expect(loadedFrames.length).toBeGreaterThan(0);
    for (const frame of loadedFrames) {
      expect(frame).toMatch(/1\s*234,50\s*₽/u);
      expect(frame).toContain("Cordless drill");
      expect(frame).toContain("Чердак");
      expect(frame).toContain("Инструменты");
    }

    const count = (key: ApiKey) => api.requests.filter(item => item === key).length;
    expect(count("collections")).toBe(1);
    expect(count("group")).toBe(1);
    expect(count("stats")).toBe(1);
    expect(count("recentItems")).toBe(1);
    expect(count("locations")).toBe(1);
    expect(count("tags")).toBe(1);
    expect(count("currencies")).toBe(0);

    const firstSection = page.locator("main section").first();
    await firstSection.evaluate(element => {
      (element as HTMLElement & { __mountToken?: string }).__mountToken = "stable";
    });
    await page.waitForTimeout(250);
    expect(
      await firstSection.evaluate(element => (element as HTMLElement & { __mountToken?: string }).__mountToken)
    ).toBe("stable");
  });

  test("shows one explicit error screen and retries without placeholder values", async ({ page, baseURL }) => {
    const api = createHomeApi();
    api.failStatsOnce = true;
    await prepareOnlinePage(page, baseURL!);
    await installHomeApi(page, api);

    await page.goto("/home");
    const errorScreen = page.getByTestId("home-load-error");
    await expect(errorScreen).toBeVisible();
    await expect(errorScreen).toContainText("Не удалось загрузить главную");
    await expect(page.getByText("Сводка")).toHaveCount(0);
    await expect(page.getByText("Загрузка…")).toHaveCount(0);
    await expect(page.getByText("Ничего не найдено")).toHaveCount(0);
    expect(await page.locator("main").innerText()).not.toContain("0");

    await page.getByTestId("home-retry").click();
    await expectHomeA(page);
    await expect(errorScreen).toHaveCount(0);
    expect(api.requests.filter(key => key === "stats")).toHaveLength(2);
  });

  test("keeps the previous snapshot mounted during a background mutation refresh and swaps atomically", async ({
    page,
    baseURL,
  }) => {
    const api = createHomeApi();
    await prepareOnlinePage(page, baseURL!);
    await installFrameRecorder(page);
    await installWebSocketStub(page);
    await installHomeApi(page, api);

    await page.goto("/home");
    await expectHomeA(page);
    const firstSection = page.locator("main section").first();
    await firstSection.evaluate(element => {
      (element as HTMLElement & { __mountToken?: string }).__mountToken = "stable";
    });

    api.revision = 2;
    for (const key of ["group", "stats", "recentItems", "locations", "tags"] as const) {
      api.hold.add(key);
    }
    const statsBefore = api.requests.filter(key => key === "stats").length;
    await page.evaluate(() => {
      const sockets = (
        window as unknown as {
          __sockets: Array<{ url: string; onmessage: ((event: { data: string }) => void) | null }>;
        }
      ).__sockets;
      const socket = [...sockets].reverse().find(item => item.url.includes("/ws/events"));
      socket?.onmessage?.({ data: JSON.stringify({ event: "entity.mutation" }) });
    });

    await expect.poll(() => api.requests.filter(key => key === "stats").length).toBeGreaterThan(statsBefore);
    await expect(page.getByText("Cordless drill").first()).toBeVisible();
    await expect(page.getByText("Cordless drill updated")).toHaveCount(0);
    await expect(page.locator("[data-card]").filter({ hasText: "Общая стоимость" })).toContainText(/1\s*234,50\s*₽/u);
    await expect(page.getByText("Загрузка…")).toHaveCount(0);
    await expect(page.getByTestId("home-load-error")).toHaveCount(0);
    expect(
      await firstSection.evaluate(element => (element as HTMLElement & { __mountToken?: string }).__mountToken)
    ).toBe("stable");

    api.releaseAll();
    await expect(page.getByText("Cordless drill updated").first()).toBeVisible();
    await expect(page.locator("[data-card]").filter({ hasText: "Общая стоимость" })).toContainText(/2\s*234,50\s*₽/u);
    await expect(page.locator("[data-card]").filter({ hasText: "Всего предметов" })).toContainText("3");
    expect(
      await firstSection.evaluate(element => (element as HTMLElement & { __mountToken?: string }).__mountToken)
    ).toBe("stable");

    const frames = await readMainFrames(page);
    expectNoLoadingOrEmptyFrames(frames);
    for (const frame of frames) {
      if (frame.includes("Cordless drill updated")) {
        expect(frame).toMatch(/2\s*234,50\s*₽/u);
      }
    }

    // A failed background refresh keeps the last complete snapshot on screen.
    const statsBeforeFailure = api.requests.filter(key => key === "stats").length;
    api.failStatsOnce = true;
    await page.evaluate(() => {
      const sockets = (
        window as unknown as {
          __sockets: Array<{ url: string; onmessage: ((event: { data: string }) => void) | null }>;
        }
      ).__sockets;
      const socket = [...sockets].reverse().find(item => item.url.includes("/ws/events"));
      socket?.onmessage?.({ data: JSON.stringify({ event: "tag.mutation" }) });
    });
    await expect.poll(() => api.requests.filter(key => key === "stats").length).toBeGreaterThan(statsBeforeFailure);
    await expect(page.getByTestId("home-load-error")).toHaveCount(0);
    await expect(page.getByText("Cordless drill updated").first()).toBeVisible();
    await expect(page.locator("[data-card]").filter({ hasText: "Общая стоимость" })).toContainText(/2\s*234,50\s*₽/u);
    expect(
      await firstSection.evaluate(element => (element as HTMLElement & { __mountToken?: string }).__mountToken)
    ).toBe("stable");
  });
});

function offlineEntity(
  overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }
): OfflineSnapshotEntity {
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

function offlineSnapshotA(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_home_a",
    collectionId: COLLECTION_A,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_A, name: "Дом", currency: "RUB", legacyLabelOrigins: [] },
    tags: [tagTools],
    entityTypes: [entityTypeItem, entityTypeLocation],
    entities: [
      offlineEntity({ id: ATTIC_A, name: "Чердак", entityTypeId: LOCATION_TYPE }),
      offlineEntity({
        id: DRILL_A,
        name: "Cordless drill",
        assetId: "000-042",
        parentId: ATTIC_A,
        tagIds: [TAG_TOOLS],
        purchasePrice: 1234.5,
      }),
    ],
  };
}

function offlineSnapshotB(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_home_b",
    collectionId: COLLECTION_B,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_B, name: "Дача", currency: "RUB", legacyLabelOrigins: [] },
    tags: [],
    entityTypes: [entityTypeItem, entityTypeLocation],
    entities: [
      offlineEntity({ id: DOCK_B, name: "Причал", entityTypeId: LOCATION_TYPE }),
      offlineEntity({
        id: KAYAK_B,
        name: "Cabin kayak",
        assetId: "000-100",
        parentId: DOCK_B,
        purchasePrice: 5000,
      }),
    ],
  };
}

async function seedOfflineCopies(page: Page, preferredCollectionId: string) {
  const instanceId = new URL(page.url()).origin;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      snapshots,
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

      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId: preferredCollectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId,
      principalId: USER_ID,
      snapshots: [offlineSnapshotA(), offlineSnapshotB()],
      preferredCollectionId,
      preferencesKey,
      sessionCacheKey,
      user,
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
      await route.fulfill({ json: status });
      return;
    }
    if (pathname === "/api/v1/users/self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (pathname === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    await route.abort("internetdisconnected");
  });
  await page.goto("/");
  await page.locator("#login-form").waitFor();
  await context.addCookies([{ url: new URL(page.url()).origin, name: "hb.auth.session", value: "true" }]);
  await seedOfflineCopies(page, COLLECTION_A);
}

test.describe("Home single snapshot offline", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU", viewport: { width: 1280, height: 800 } });

  test("opens from an offline copy with complete data on the first frame", async ({ page, context }) => {
    test.setTimeout(90_000);
    await prepareOfflineApp(page, context);
    await installFrameRecorder(page);

    await page.goto("/home");
    await expectHomeA(page, "1");

    const frames = await readMainFrames(page);
    expectNoLoadingOrEmptyFrames(frames);
    const loadedFrames = frames.filter(frame => frame.includes("Сводка"));
    expect(loadedFrames.length).toBeGreaterThan(0);
    for (const frame of loadedFrames) {
      expect(frame).toMatch(/1\s*234,50\s*₽/u);
      expect(frame).toContain("Cordless drill");
      expect(frame).toContain("Чердак");
      expect(frame).not.toMatch(/(^|\s)0(\s|$)/u);
    }
  });

  test("switches collections on home without showing the previous collection snapshot", async ({ page, context }) => {
    test.setTimeout(90_000);
    await prepareOfflineApp(page, context);
    await installFrameRecorder(page);

    await page.goto("/home");
    await expectHomeA(page, "1");
    await page.evaluate(() => {
      (window as unknown as { __mainFrames: string[] }).__mainFrames = [];
    });

    await page.getByRole("combobox", { name: "Выбрать коллекцию" }).click();
    await page.getByRole("option", { name: "Дача" }).click();
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дача");
    await expect(page.getByText("Cabin kayak").first()).toBeVisible();
    await expect(page.getByText("Причал").first()).toBeVisible();
    await expect(page.locator("[data-card]").filter({ hasText: "Общая стоимость" })).toContainText(/5\s*000,00\s*₽/u);

    const frames = await readMainFrames(page);
    expectNoLoadingOrEmptyFrames(frames);
    const switchedAt = frames.findIndex(frame => frame.includes("Cabin kayak"));
    expect(switchedAt).toBeGreaterThanOrEqual(0);
    for (const [index, frame] of frames.entries()) {
      if (!frame.includes("Сводка")) {
        continue;
      }
      if (index < switchedAt) {
        expect(frame).toContain("Cordless drill");
        expect(frame).toContain("Чердак");
        expect(frame).toContain("Инструменты");
      } else {
        expect(frame).toContain("Cabin kayak");
        expect(frame).toContain("Причал");
        expect(frame).not.toContain("Cordless drill");
        expect(frame).not.toContain("Чердак");
      }
    }
  });
});
