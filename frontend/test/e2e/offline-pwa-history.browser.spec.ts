import { expect, test } from "@playwright/test";
import type { BrowserContext, Locator, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotHistoryEvent, OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ITEM_ID = examples.ids.itemDrill!;
const LOCATION_ID = examples.ids.locationAttic!;

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";
const onlineFlagKey = "test:offline-history-online";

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
  snapshot.snapshotVersion = "snap_history_e2e_1";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  return snapshot;
}

function event(
  id: string,
  occurredAt: string,
  overrides: Partial<OfflineSnapshotHistoryEvent> = {}
): OfflineSnapshotHistoryEvent {
  return {
    entityId: ITEM_ID,
    id,
    revisionId: `revision-${id}`,
    occurredAt,
    kind: "updated",
    source: "web",
    actor: { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Алиса", kind: "user" },
    payload: { changes: [{ key: "name", old: "Старое имя", new: "Cordless drill" }] },
    ...overrides,
  };
}

function historySnapshot(truncated = true): OfflineSnapshotV1 {
  const snapshot = preparedSnapshot();
  snapshot.history = [
    event("event-move", "2026-12-20T12:00:00Z", {
      kind: "moved",
      source: "web",
      payload: {
        from: { location: null, parent: null },
        to: {
          location: { id: LOCATION_ID, name: "Чердак" },
          parent: { id: LOCATION_ID, name: "Чердак" },
        },
      },
    }),
    event("event-update", "2026-12-19T12:00:00Z", {
      kind: "updated",
      source: "api",
      payload: { changes: [{ key: "name", old: "Old drill", new: "Cordless drill" }] },
    }),
    event("event-created", "2026-12-18T12:00:00Z", {
      kind: "created",
      source: "system",
      actor: { name: "Система", kind: "system" },
      payload: {
        location: { id: LOCATION_ID, name: "Чердак" },
        parent: { id: LOCATION_ID, name: "Чердак" },
      },
    }),
    event("event-location", "2026-12-17T12:00:00Z", {
      entityId: LOCATION_ID,
      kind: "updated",
      source: "web",
      payload: { changes: [{ key: "description", old: null, new: "Верхний этаж" }] },
    }),
  ];
  snapshot.historyWindow = { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated };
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

async function prepareSession(page: Page, context: BrowserContext, baseURL: string | undefined): Promise<void> {
  await page.addInitScript(key => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    if (!window.localStorage.getItem(key)) {
      window.localStorage.setItem(key, "false");
    }
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get() {
        return window.localStorage.getItem(key) === "true";
      },
    });
  }, onlineFlagKey);
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function fulfillCommon(route: Route, path: string, snapshot: OfflineSnapshotV1): Promise<boolean> {
  if (path === "/api/v1/status") {
    await route.fulfill({ json: baseStatus });
    return true;
  }
  if (path === "/api/v1/users/self") {
    await route.fulfill({ json: { item: { ...user, id: USER_A } } });
    return true;
  }
  if (path === "/api/v1/users/self/settings") {
    await route.fulfill({ json: { item: { language: "ru" } } });
    return true;
  }
  if (path === "/api/v1/users/logout" || path === "/api/v1/users/logout/all") {
    await route.fulfill({ status: 200, json: {} });
    return true;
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
        },
      ],
    });
    return true;
  }
  if (path === "/api/v1/groups") {
    await route.fulfill({
      json: {
        id: COLLECTION_A,
        name: snapshot.collection.name,
        currency: snapshot.collection.currency,
        commercialStatus: "active",
        role: "owner",
      },
    });
    return true;
  }
  if (path.includes("/api/v1/offline/collections/") && path.includes("/files/")) {
    await route.fulfill({
      status: 404,
      json: { error: "file is unavailable", code: "file_unavailable" },
      headers: { "Cache-Control": "no-store" },
    });
    return true;
  }
  return false;
}

async function mockOfflineApi(
  context: BrowserContext,
  snapshot: OfflineSnapshotV1
): Promise<{ historyRequests: string[]; snapshotRequests: string[] }> {
  const api = { historyRequests: [] as string[], snapshotRequests: [] as string[] };
  await context.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (await fulfillCommon(route, path, snapshot)) {
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && request.method() === "GET") {
      api.snapshotRequests.push(path);
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    if (/^\/api\/v1\/entities\/[^/]+\/history$/.test(path)) {
      api.historyRequests.push(path);
      await route.fulfill({ status: 500, json: { error: "online history must not be requested" } });
      return;
    }
    if (request.method() === "GET") {
      await route.fulfill({ json: [] });
    } else {
      await route.fulfill({ json: {} });
    }
  });
  return api;
}

async function expectOfflineNoticeAfter(history: Locator, precedingTestIds: string[]): Promise<void> {
  const order = await history.evaluate((element, testIds) => {
    const selector = [...testIds, "history-offline-window"].map(testId => `[data-testid="${testId}"]`).join(", ");
    return [...element.querySelectorAll(selector)].map(node => node.getAttribute("data-testid"));
  }, precedingTestIds);
  expect(order).toEqual([...precedingTestIds, "history-offline-window"]);
}

test.describe("Offline PWA entity history", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("shows bounded local history, filters locally and labels the offline window", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const snapshot = historySnapshot(true);
    const api = await mockOfflineApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/history`, { waitUntil: "domcontentloaded" });
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-offline-window")).toContainText(
      "В офлайн-режиме доступна история за последние 12 месяцев"
    );
    await expect(history.getByTestId("history-offline-window")).toHaveAttribute("data-truncated", "true");
    await expect(history.getByTestId("history-online-only")).toHaveCount(0);
    await expect(history.getByTestId("history-group")).toHaveCount(3);
    await expect(history.getByTestId("history-event")).toHaveCount(3);
    await expect(history.getByTestId("history-timeline")).toHaveCount(1);
    await expectOfflineNoticeAfter(history, ["history-timeline"]);

    const timelineBox = await history.getByTestId("history-timeline").boundingBox();
    const noticeBox = await history.getByTestId("history-offline-window").boundingBox();
    expect(timelineBox).not.toBeNull();
    expect(noticeBox).not.toBeNull();
    expect(noticeBox!.y).toBeGreaterThanOrEqual(timelineBox!.y + timelineBox!.height);

    const moveEvent = history.locator('[data-testid="history-event"][data-kind="moved"]');
    await expect(moveEvent.getByTestId("history-move-from-location")).toContainText("Не указано");
    await expect(moveEvent.getByTestId("history-move-from-parent")).toContainText("Не указано");
    await expect(moveEvent.getByTestId("history-move-to-location")).toContainText("Чердак");
    await expect(moveEvent.getByTestId("history-move-to-parent")).toHaveCount(0);
    const createdEvent = history.locator('[data-testid="history-event"][data-kind="created"]');
    await expect(createdEvent.getByTestId("history-created-location")).toContainText("Чердак");
    await expect(createdEvent.getByTestId("history-created-parent")).toHaveCount(0);

    await history.getByTestId("history-filter-movement").click();
    await expect(history.getByTestId("history-event")).toHaveCount(1);
    await expect(history.getByTestId("history-event").first()).toHaveAttribute("data-kind", "moved");
    await expect(history.getByTestId("history-event").first()).toContainText("Чердак");

    await history.getByTestId("history-filter-change").click();
    await expect(history.getByTestId("history-event")).toHaveCount(2);
    for (const item of await history.getByTestId("history-event").all()) {
      await expect(item).not.toHaveAttribute("data-kind", "moved");
    }

    await history.getByTestId("history-filter-all").click();
    await expect(history.getByTestId("history-event")).toHaveCount(3);

    // Storage locations read their own events from the same bounded snapshot window.
    await page.goto(`/location/${LOCATION_ID}/history`, { waitUntil: "domcontentloaded" });
    const locationHistory = page.getByTestId("entity-history");
    await expect(locationHistory).toBeVisible({ timeout: 15_000 });
    await expect(locationHistory.getByTestId("history-offline-window")).toContainText(
      "В офлайн-режиме доступна история за последние 12 месяцев"
    );
    await expect(locationHistory.getByTestId("history-event")).toHaveCount(1);
    await expect(locationHistory.getByTestId("history-event").first()).toContainText("Верхний этаж");
    await expect(locationHistory.getByTestId("history-timeline")).toHaveCount(1);
    await expectOfflineNoticeAfter(locationHistory, ["history-timeline"]);

    expect(api.historyRequests).toEqual([]);
    expect(api.snapshotRequests).toEqual([]);
  });

  test("keeps the offline window notice after load more and the empty state", async ({ page, context, baseURL }) => {
    test.setTimeout(90_000);
    const snapshot = historySnapshot(true);
    snapshot.history = Array.from({ length: 51 }, (_, index) =>
      event(`event-page-${index}`, new Date(Date.UTC(2026, 11, 20, 12, 0, 0) - index * 60_000).toISOString(), {
        kind: "updated",
        source: "api",
        payload: { changes: [{ key: "name", old: `Old ${index}`, new: `New ${index}` }] },
      })
    );
    const api = await mockOfflineApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/history`, { waitUntil: "domcontentloaded" });
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-timeline")).toHaveCount(1);
    await expect(history.getByTestId("history-load-more")).toBeVisible();
    await expect(history.getByTestId("history-offline-window")).toBeVisible();
    await expectOfflineNoticeAfter(history, ["history-timeline", "history-load-more"]);

    await page.goto(`/location/${LOCATION_ID}/history`, { waitUntil: "domcontentloaded" });
    const locationHistory = page.getByTestId("entity-history");
    await expect(locationHistory).toBeVisible({ timeout: 15_000 });
    await expect(locationHistory.getByTestId("history-empty")).toBeVisible();
    await expect(locationHistory.getByTestId("history-offline-window")).toBeVisible();
    await expectOfflineNoticeAfter(locationHistory, ["history-empty"]);

    expect(api.historyRequests).toEqual([]);
    expect(api.snapshotRequests).toEqual([]);
  });

  test("shows the online-only notice for an old copy without history", async ({ page, context, baseURL }) => {
    test.setTimeout(90_000);
    const snapshot = preparedSnapshot();
    delete snapshot.history;
    delete snapshot.historyWindow;
    const api = await mockOfflineApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/history`, { waitUntil: "domcontentloaded" });
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-online-only")).toContainText("История доступна онлайн");
    await expect(history.getByTestId("history-offline-window")).toHaveCount(0);
    await expect(history.getByTestId("history-empty")).toHaveCount(0);
    await expect(history.getByTestId("history-timeline")).toHaveCount(0);
    expect(api.historyRequests).toEqual([]);
    expect(api.snapshotRequests).toEqual([]);
  });

  test("keeps pending changes out of history and refreshes after sync without a reload", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const initial = historySnapshot(false);
    initial.history = [initial.history![0]!];
    initial.snapshotVersion = "snap_history_e2e_1";

    const synced = historySnapshot(false);
    synced.snapshotVersion = "snap_history_e2e_2";
    synced.capturedAt = "2026-12-21T12:05:00Z";
    synced.write = { ...initial.write!, stateRevision: 43 };
    synced.history = [
      event("event-sync", "2026-12-21T12:05:00Z", {
        revisionId: "revision-sync",
        kind: "updated",
        source: "offline",
        payload: { changes: [{ key: "quantity", old: 1, new: 2 }] },
      }),
      ...initial.history,
    ];
    const syncedEntity = structuredClone(synced.entities.find(entity => entity.id === ITEM_ID)!);
    syncedEntity.quantity = 2;
    syncedEntity.version = "ver_synced";
    synced.entities = synced.entities.map(entity => (entity.id === ITEM_ID ? syncedEntity : entity));

    const commands: Array<Record<string, unknown>> = [];
    let snapshotRequests = 0;
    let accepted = false;
    let resolveAccepted!: () => void;
    const acceptedPromise = new Promise<void>(resolve => {
      resolveAccepted = resolve;
    });

    await context.route("**/api/v1/**", async (route: Route) => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (await fulfillCommon(route, path, initial)) {
        return;
      }
      const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
      if (snapshotMatch && request.method() === "GET") {
        snapshotRequests += 1;
        if (!accepted) {
          await Promise.race([acceptedPromise, new Promise(resolve => setTimeout(resolve, 10_000))]);
        }
        await route.fulfill({
          json: accepted ? synced : initial,
          headers: { "Cache-Control": "no-store" },
        });
        return;
      }
      const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
      if (commandMatch && request.method() === "POST") {
        const envelope = request.postDataJSON() as Record<string, unknown>;
        commands.push(envelope);
        accepted = true;
        resolveAccepted();
        await route.fulfill({
          status: 200,
          json: {
            contractVersion: 1,
            commandId: envelope.commandId,
            batchId: envelope.batchId ?? null,
            status: "applied",
            stateRevision: 43,
            instanceEpoch: examples.snapshot.write!.instanceEpoch,
            membershipId: examples.snapshot.write!.membershipId,
            acceptedAt: "2026-12-21T12:05:00Z",
            replayWindowEndsAt: "2027-01-20T12:05:00Z",
            records: {
              entities: [syncedEntity],
              tags: [],
              entityTypes: [],
              templates: [],
              maintenanceEntries: [],
            },
            removed: {
              entities: [],
              tags: [],
              entityTypes: [],
              templates: [],
              maintenanceEntries: [],
              attachments: [],
            },
          },
          headers: { "Cache-Control": "no-store" },
        });
        return;
      }
      if (request.method() === "GET") {
        await route.fulfill({ json: [] });
      } else {
        await route.fulfill({ json: {} });
      }
    });

    await prepareSession(page, context, baseURL);
    await seedOffline(page, initial);

    // Queue a local edit while offline; its overlay changes the card but not history.
    await page.goto(`/item/${ITEM_ID}`, { waitUntil: "domcontentloaded" });
    await expect(page.getByRole("heading", { name: "Cordless drill", level: 1 })).toBeVisible({ timeout: 15_000 });
    await page.getByTestId("item-quantity-increase").click();
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");

    await page.goto(`/item/${ITEM_ID}/history`, { waitUntil: "domcontentloaded" });
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-offline-window")).toContainText(
      "В офлайн-режиме доступна история за последние 12 месяцев"
    );
    await expect(history.getByTestId("history-group")).toHaveCount(1);
    await expect(history.locator('[data-revision-id="revision-sync"]')).toHaveCount(0);
    await expect(history.locator('[data-field-key="quantity"]')).toHaveCount(0);
    expect(commands).toHaveLength(0);

    // Reconnect: the command is accepted and the refreshed snapshot brings the server event.
    await page.evaluate(key => {
      window.localStorage.setItem(key, "true");
      window.dispatchEvent(new Event("online"));
    }, onlineFlagKey);
    await expect.poll(() => commands.length, { timeout: 60_000 }).toBeGreaterThan(0);
    await expect(history.locator('[data-revision-id="revision-sync"]')).toBeVisible({ timeout: 60_000 });
    await expect(history.getByTestId("history-group")).toHaveCount(2);
    const syncedGroup = history.locator('[data-revision-id="revision-sync"]');
    await expect(syncedGroup.getByTestId("history-source")).toContainText("Офлайн");
    await expect(syncedGroup.locator('[data-field-key="quantity"]')).toContainText("2");
    await expect(syncedGroup.locator('[data-field-key="quantity"]')).toContainText("1");
    expect(snapshotRequests).toBeGreaterThan(0);
  });
});
