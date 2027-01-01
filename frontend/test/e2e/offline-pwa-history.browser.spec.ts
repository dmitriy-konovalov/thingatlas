import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import {
  loadOfflineWriteExamples,
  offlineWriteResultFixture,
  writePreparedSnapshotFixture,
} from "../support/offline-write-fixtures";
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

interface MockCommandReply {
  status: number;
  json: unknown;
}

interface MockOfflineApiOptions {
  onCommand?: (
    envelope: Record<string, unknown>,
    setSnapshot: (snapshot: OfflineSnapshotV1) => void
  ) => MockCommandReply | Promise<MockCommandReply>;
  onSnapshot?: (snapshot: OfflineSnapshotV1) => void;
}

async function mockOfflineApi(
  context: BrowserContext,
  initialSnapshot: OfflineSnapshotV1,
  options: MockOfflineApiOptions = {}
): Promise<{
  historyRequests: string[];
  snapshotRequests: string[];
  commands: Array<Record<string, unknown>>;
}> {
  let snapshot = initialSnapshot;
  const setSnapshot = (next: OfflineSnapshotV1) => {
    snapshot = next;
  };
  const api = {
    historyRequests: [] as string[],
    snapshotRequests: [] as string[],
    commands: [] as Array<Record<string, unknown>>,
  };
  await context.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (await fulfillCommon(route, path, snapshot)) {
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
    if (snapshotMatch && request.method() === "GET") {
      api.snapshotRequests.push(path);
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      options.onSnapshot?.(snapshot);
      return;
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && request.method() === "POST") {
      const envelope = request.postDataJSON() as Record<string, unknown>;
      api.commands.push(envelope);
      if (options.onCommand) {
        const reply = await options.onCommand(envelope, setSnapshot);
        await route.fulfill({
          status: reply.status,
          json: reply.json,
          headers: { "Cache-Control": "no-store" },
        });
        return;
      }
      await route.fulfill({
        status: 503,
        json: { error: "collection writes are closed", code: "write_paused" },
        headers: { "Cache-Control": "no-store" },
      });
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

  test("refreshes an existing item's history after an accepted online edit without a reload", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const initial = historySnapshot(false);
    initial.history = [event("event-before", "2026-12-20T12:00:00Z")];
    initial.snapshotVersion = "snap_history_online_1";

    const synced = structuredClone(initial);
    synced.snapshotVersion = "snap_history_online_2";
    synced.capturedAt = "2026-12-21T12:05:00Z";
    synced.write = { ...initial.write!, stateRevision: 43 };
    const syncedEntity = structuredClone(synced.entities.find(entity => entity.id === ITEM_ID)!);
    syncedEntity.quantity = 2;
    syncedEntity.version = "ver_synced_online";
    syncedEntity.updatedAt = "2026-12-21T12:05:00Z";
    synced.entities = synced.entities.map(entity => (entity.id === ITEM_ID ? syncedEntity : entity));
    synced.history = [
      event("event-online-edit", "2026-12-21T12:05:00Z", {
        revisionId: "revision-online-edit",
        source: "offline",
        payload: { changes: [{ key: "quantity", old: 1, new: 2 }] },
      }),
      ...(initial.history ?? []),
    ];

    let releaseCommand!: () => void;
    const commandGate = new Promise<void>(resolve => {
      releaseCommand = resolve;
    });
    const api = await mockOfflineApi(context, initial, {
      onCommand: async (envelope, setSnapshot) => {
        await commandGate;
        setSnapshot(synced);
        const result = offlineWriteResultFixture("entityUpdateNameApplied");
        return {
          status: 200,
          json: {
            ...result,
            commandId: envelope.commandId,
            batchId: envelope.batchId ?? null,
            stateRevision: 43,
            instanceEpoch: examples.snapshot.write!.instanceEpoch,
            membershipId: examples.snapshot.write!.membershipId,
            acceptedAt: "2026-12-21T12:05:00Z",
            replayWindowEndsAt: "2027-01-20T12:05:00Z",
            records: { ...result.records, entities: [syncedEntity] },
          },
        };
      },
    });

    await prepareSession(page, context, baseURL);
    await seedOffline(page, initial);
    await page.evaluate(key => window.localStorage.setItem(key, "true"), onlineFlagKey);
    await page.goto(`/item/${ITEM_ID}`, { waitUntil: "domcontentloaded" });
    await expect(page.getByRole("heading", { name: "Cordless drill", level: 1 })).toBeVisible({ timeout: 15_000 });
    // The foreground check has already confirmed the snapshot, the normal PWA online state.
    await expect(page.getByTestId("offline-status")).toHaveAttribute("data-status", "online", { timeout: 15_000 });
    expect(api.snapshotRequests.length).toBeGreaterThan(0);

    // Queue a local edit and hold its command response while the History tab opens.
    await page.getByTestId("item-quantity-increase").click();
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");
    await expect.poll(() => api.commands.length, { timeout: 15_000 }).toBe(1);

    await page.getByRole("link", { name: "История" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}/history$`));
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-group")).toHaveCount(1);
    await expect(history.locator('[data-revision-id="revision-online-edit"]')).toHaveCount(0);

    await page.evaluate(() => {
      (window as unknown as { __historyMarker?: string }).__historyMarker = "alive";
    });
    releaseCommand();
    await expect(history.locator('[data-revision-id="revision-online-edit"]')).toBeVisible({ timeout: 60_000 });
    await expect(history.getByTestId("history-group")).toHaveCount(2);
    const syncedGroup = history.locator('[data-revision-id="revision-online-edit"]');
    await expect(syncedGroup.getByTestId("history-source")).toContainText("Офлайн");
    await expect(syncedGroup.locator('[data-field-key="quantity"]')).toContainText("2");
    await expect(syncedGroup.locator('[data-field-key="quantity"]')).toContainText("1");
    await expect.poll(() => api.snapshotRequests.length).toBeGreaterThan(1);
    expect(api.historyRequests).toEqual([]);
    expect(await page.evaluate(() => (window as unknown as { __historyMarker?: string }).__historyMarker)).toBe(
      "alive"
    );
  });

  test("shows a new offline item's history after acceptance without a reload", async ({ page, context, baseURL }) => {
    test.setTimeout(120_000);
    const initial = historySnapshot(false);
    initial.history = [event("event-before", "2026-12-20T12:00:00Z")];
    initial.snapshotVersion = "snap_history_create_1";

    let resolveSnapshotServed!: () => void;
    const snapshotServed = new Promise<void>(resolve => {
      resolveSnapshotServed = resolve;
    });
    const api = await mockOfflineApi(context, initial, {
      onSnapshot: () => {
        resolveSnapshotServed();
      },
      onCommand: async (envelope, setSnapshot) => {
        // Let the reconnect snapshot check return the old snapshot before the
        // accepted write arrives, as when a foreground check races a command.
        await snapshotServed;
        const payload = envelope.payload as Record<string, unknown>;
        const template = initial.entities.find(entity => entity.id === ITEM_ID)!;
        const entity: OfflineSnapshotV1["entities"][number] = {
          ...structuredClone(template),
          id: String(payload.entityId),
          version: "ver_new_history_item",
          assetId: "000-777",
          name: String(payload.name),
          description: String(payload.description ?? ""),
          quantity: Number(payload.quantity ?? 1),
          createdAt: "2026-12-21T12:05:00Z",
          updatedAt: "2026-12-21T12:05:00Z",
          parentId: (payload.parentId as string | null) ?? null,
          locationId: (payload.locationId as string | null) ?? null,
          entityTypeId: String(payload.entityTypeId),
          tagIds: [],
          fields: [],
          attachments: [],
        };
        const synced = structuredClone(initial);
        synced.snapshotVersion = "snap_history_create_2";
        synced.capturedAt = "2026-12-21T12:05:00Z";
        synced.write = { ...initial.write!, stateRevision: 43 };
        synced.entities.push(entity);
        synced.history = [
          event("event-created-new", "2026-12-21T12:05:00Z", {
            entityId: entity.id,
            revisionId: "revision-created-new",
            kind: "created",
            source: "offline",
            payload: { location: null, parent: { id: LOCATION_ID, name: "Чердак" } },
          }),
          ...(initial.history ?? []),
        ];
        setSnapshot(synced);
        const result = offlineWriteResultFixture("entityCreateApplied");
        return {
          status: 200,
          json: {
            ...result,
            commandId: envelope.commandId,
            batchId: envelope.batchId ?? null,
            stateRevision: 43,
            instanceEpoch: examples.snapshot.write!.instanceEpoch,
            membershipId: examples.snapshot.write!.membershipId,
            acceptedAt: "2026-12-21T12:05:00Z",
            replayWindowEndsAt: "2027-01-20T12:05:00Z",
            records: { ...result.records, entities: [entity] },
          },
        };
      },
    });

    await prepareSession(page, context, baseURL);
    await seedOffline(page, initial);
    await page.goto(`/location/${LOCATION_ID}`, { waitUntil: "domcontentloaded" });
    await expect(page.getByRole("heading", { name: "Attic", level: 1 })).toBeVisible({ timeout: 15_000 });
    await page.getByRole("button", { name: "Создать предмет" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Offline history item");
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]+$/);
    const createdId = new URL(page.url()).pathname.split("/").pop()!;
    await expect(page.getByRole("heading", { name: "Offline history item", level: 1 })).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");
    expect(api.commands).toHaveLength(0);

    // Pending creation stays out of history until the server confirms it.
    await page.getByRole("link", { name: "История" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${createdId}/history$`));
    const history = page.getByTestId("entity-history");
    await expect(history).toBeVisible({ timeout: 15_000 });
    await expect(history.getByTestId("history-empty")).toBeVisible();
    await expect(history.getByTestId("history-event")).toHaveCount(0);
    await page.evaluate(() => {
      (window as unknown as { __historyMarker?: string }).__historyMarker = "alive";
    });

    await page.evaluate(key => {
      window.localStorage.setItem(key, "true");
      window.dispatchEvent(new Event("online"));
    }, onlineFlagKey);
    await expect.poll(() => api.commands.length, { timeout: 60_000 }).toBe(1);
    await expect(history.locator('[data-revision-id="revision-created-new"]')).toBeVisible({ timeout: 60_000 });
    await expect(history.getByTestId("history-event")).toHaveCount(1);
    const createdGroup = history.locator('[data-revision-id="revision-created-new"]');
    await expect(createdGroup.getByTestId("history-event")).toHaveAttribute("data-kind", "created");
    await expect(createdGroup.getByTestId("history-source")).toContainText("Офлайн");
    expect(api.snapshotRequests.length).toBeGreaterThanOrEqual(2);
    expect(api.historyRequests).toEqual([]);
    expect(await page.evaluate(() => (window as unknown as { __historyMarker?: string }).__historyMarker)).toBe(
      "alive"
    );
  });
});
