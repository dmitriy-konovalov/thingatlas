import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ITEM_ID = examples.ids.itemDrill!;
const LOCATION_ID = examples.ids.locationAttic!;
const ITEM_TYPE_ID = examples.ids.typeItem!;
const LOCATION_TYPE_ID = examples.ids.typeLocation!;
const TAG_ID = examples.ids.tagTools!;
const GARDEN_ID = "34343434-3434-4434-8434-343434343434";
const CONFLICT_DELETED_ID = "30000000-0000-4000-8000-000000000001";
const CONFLICT_MOVED_ID = "30000000-0000-4000-8000-000000000002";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";
const onlineFlagKey = "test:offline-actions-online";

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

function baseEntity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
  const template = structuredClone(writePreparedSnapshotFixture().entities.find(entity => entity.id === ITEM_ID)!);
  return {
    ...template,
    ...overrides,
  };
}

function snapshotFixture(): OfflineSnapshotV1 {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.snapshotVersion = "snap_actions_e2e";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  snapshot.collection.legacyLabelOrigins = ["https://legacy.actions.example"];
  snapshot.write = {
    contractVersion: 1,
    stateRevision: 42,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
  };
  snapshot.entities.push(
    baseEntity({
      id: GARDEN_ID,
      name: "Garden",
      assetId: "000-900",
      entityTypeId: LOCATION_TYPE_ID,
      parentId: null,
      locationId: null,
      version: "ver_garden",
      tagIds: [],
    })
  );
  return snapshot;
}

function batchSnapshot(): OfflineSnapshotV1 {
  const snapshot = snapshotFixture();
  for (let index = 1; index <= 20; index += 1) {
    const suffix = String(index).padStart(12, "0");
    snapshot.entities.push(
      baseEntity({
        id: `30000000-0000-4000-8000-${suffix}`,
        name: `Batch item ${String(index).padStart(2, "0")}`,
        assetId: `100-${String(index).padStart(3, "0")}`,
        entityTypeId: ITEM_TYPE_ID,
        parentId: LOCATION_ID,
        locationId: null,
        version: `ver_batch_${index}`,
        tagIds: [TAG_ID],
      })
    );
  }
  return snapshot;
}

interface MockApi {
  commands: Array<{ envelope: Record<string, unknown>; response: Record<string, unknown> }>;
  snapshotRequests: string[];
  labelRequests: string[];
  mutations: string[];
  setSnapshot(snapshot: OfflineSnapshotV1): void;
}

type CommandHandler = (
  envelope: Record<string, unknown>,
  api: MockApi
) => Promise<{ status: number; body: Record<string, unknown> } | null>;

function emptyRecords() {
  return {
    entities: [],
    tags: [],
    entityTypes: [],
    templates: [],
    maintenanceEntries: [],
  };
}

function emptyRemoved() {
  return {
    entities: [],
    tags: [],
    entityTypes: [],
    templates: [],
    maintenanceEntries: [],
    attachments: [],
  };
}

async function mockActionsApi(
  context: BrowserContext,
  initialSnapshot: OfflineSnapshotV1,
  onCommand?: CommandHandler
): Promise<MockApi> {
  let snapshot = initialSnapshot;
  let snapshotGeneration = 0;
  const api: MockApi = {
    commands: [],
    snapshotRequests: [],
    labelRequests: [],
    mutations: [],
    setSnapshot(next) {
      snapshot = next;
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
    if (path !== "/api/v1/status" && path.startsWith("/api/v1/")) {
      if (method === "GET") {
        api.snapshotRequests.push(path);
      }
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
    if (path === "/api/v1/groups" && method === "PUT") {
      const body = request.postDataJSON() as {
        name?: string;
        currency?: string;
        legacyLabelOrigins?: string[];
        labelSettings?: OfflineSnapshotV1["collection"]["labelSettings"];
      };
      snapshot.collection.name = body.name ?? snapshot.collection.name;
      snapshot.collection.currency = body.currency ?? snapshot.collection.currency;
      snapshot.collection.legacyLabelOrigins = body.legacyLabelOrigins ?? snapshot.collection.legacyLabelOrigins;
      if (body.labelSettings) {
        snapshot.collection.labelSettings = body.labelSettings;
      }
      snapshot.snapshotVersion = `${snapshot.snapshotVersion}_settings`;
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
    if (path.includes("labelmaker") || path === "/api/v1/qrcode") {
      api.labelRequests.push(path);
      await route.fulfill({ status: 500, json: { error: "label server should not be used offline" } });
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      snapshotGeneration += 1;
      snapshot.snapshotVersion = `${snapshot.snapshotVersion.replace(/_\d+$/, "")}_${snapshotGeneration}`;
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && method === "POST") {
      const envelope = request.postDataJSON() as Record<string, unknown>;
      const handled = onCommand ? await onCommand(envelope, api) : null;
      if (handled) {
        api.commands.push({ envelope, response: handled.body });
        await route.fulfill({
          status: handled.status,
          json: handled.body,
          headers: { "Cache-Control": "no-store" },
        });
        return;
      }
      api.commands.push({
        envelope,
        response: { status: 503, code: "write_paused" },
      });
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
    if (path === `/api/v1/entities/${ITEM_ID}` && method === "GET") {
      const drill = snapshot.entities.find(entity => entity.id === ITEM_ID);
      await route.fulfill({
        json: {
          ...drill,
          parent: drill?.parentId ? snapshot.entities.find(entity => entity.id === drill.parentId) : null,
          tags: [],
          attachments: [],
          fields: [],
          children: [],
          totalPrice: 0,
        },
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
  await context.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get() {
        return window.localStorage.getItem("test:offline-actions-online") === "true";
      },
    });
  });
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function seedOffline(
  page: Page,
  snapshot: OfflineSnapshotV1,
  preferences: Record<string, unknown> = {}
): Promise<void> {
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
      preferences,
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
      localStorage.setItem(
        preferencesKey,
        JSON.stringify({ collectionId: selectedCollectionId, language: "ru", ...preferences })
      );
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
      preferences,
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
      const records = await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
        const tx = db.transaction("queue", "readonly");
        const request = tx.objectStore("queue").getAll();
        request.onsuccess = () => resolve(request.result as Array<Record<string, unknown>>);
        request.onerror = () => reject(request.error);
      });
      return records.map(record => {
        const copy = { ...record };
        delete copy.scope;
        return copy;
      });
    } finally {
      db.close();
    }
  });
}

async function setOnline(page: Page): Promise<void> {
  await page.evaluate(key => {
    window.localStorage.setItem(key, "true");
    window.dispatchEvent(new Event("online"));
  }, onlineFlagKey);
}

function resultEnvelope(
  envelope: Record<string, unknown>,
  overrides: Record<string, unknown>
): Record<string, unknown> {
  return {
    contractVersion: 1,
    commandId: envelope.commandId,
    batchId: envelope.batchId ?? null,
    status: "applied",
    stateRevision: 43,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
    acceptedAt: "2026-12-21T12:05:00Z",
    replayWindowEndsAt: "2027-01-20T12:05:00Z",
    records: emptyRecords(),
    removed: emptyRemoved(),
    ...overrides,
  };
}

test.describe("Offline PWA card and list actions", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("bulk move freezes selected UUIDs, survives restart and shows 18 applied / 2 attention", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(180_000);
    const snapshot = batchSnapshot();
    const api = await mockActionsApi(context, snapshot, async envelope => {
      if (envelope.type !== "entity.move") {
        return null;
      }
      const payload = envelope.payload as {
        entityId: string;
        set: { parentId?: string };
      };
      if (payload.entityId === CONFLICT_DELETED_ID) {
        return {
          status: 409,
          body: resultEnvelope(envelope, {
            status: "conflict",
            code: "record_missing",
            reason: "record_missing",
            conflicts: [
              {
                recordType: "entity",
                recordId: payload.entityId,
                field: "exists",
                expected: true,
                current: false,
              },
            ],
            current: emptyRecords(),
            records: undefined,
            removed: undefined,
          }),
        };
      }
      if (payload.entityId === CONFLICT_MOVED_ID) {
        const current = structuredClone(snapshot.entities.find(entity => entity.id === payload.entityId)!);
        current.parentId = GARDEN_ID;
        current.version = "ver_moved_by_colleague";
        return {
          status: 409,
          body: resultEnvelope(envelope, {
            status: "conflict",
            code: "precondition_conflict",
            reason: "placement_changed",
            conflicts: [
              {
                recordType: "entity",
                recordId: payload.entityId,
                field: "parentId",
                expected: LOCATION_ID,
                current: GARDEN_ID,
                currentVersion: current.version,
              },
            ],
            current: { ...emptyRecords(), entities: [current] },
            records: undefined,
            removed: undefined,
          }),
        };
      }
      const entity = structuredClone(snapshot.entities.find(item => item.id === payload.entityId)!);
      entity.parentId = payload.set.parentId ?? null;
      entity.version = `ver_applied_${payload.entityId}`;
      return {
        status: 200,
        body: resultEnvelope(envelope, {
          stateRevision: 50,
          records: { ...emptyRecords(), entities: [entity] },
        }),
      };
    });
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot, {
      itemDisplayView: "table",
      itemsPerTablePage: 96,
      quickActions: { enabled: true },
      tableHeaders: [
        { value: "assetId", enabled: true },
        { value: "name", enabled: true },
        { value: "quantity", enabled: true },
        { value: "location", enabled: true },
      ],
    });

    await page.goto("/search?q=Batch");
    await expect(page.getByText("Batch item 20").first()).toBeVisible();
    await expect(page.getByText("Batch item 01").first()).toBeVisible();
    await page.locator('thead [role="checkbox"]').first().click();
    await expect(page.locator('tbody tr[data-state="selected"]')).toHaveCount(20);

    await page.locator("thead").getByRole("button", { name: "Открыть меню" }).click();
    await page.getByRole("menuitem", { name: "Переместить" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("combobox").click();
    await page.getByRole("option", { name: "Garden", exact: true }).click();
    await dialog.getByRole("button", { name: "Сохранить" }).click();
    await expect(dialog).toHaveCount(0, { timeout: 30_000 });

    const panel = page.getByTestId("batch-result-summary");
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId("batch-result-total")).toContainText("20");
    await expect(panel.getByTestId("batch-result-waiting")).toContainText("20");

    await expect.poll(async () => (await readQueue(page)).length).toBe(20);
    const queue = await readQueue(page);
    const moves = queue.filter(operation => operation.type === "entity.move");
    expect(moves).toHaveLength(20);
    const batchIds = new Set(moves.map(operation => operation.batchId));
    expect(batchIds.size).toBe(1);
    expect([...batchIds][0]).toBeTruthy();
    const frozenIds = moves.map(operation => (operation.intent as { entityId: string }).entityId);
    expect(new Set(frozenIds).size).toBe(20);
    expect(frozenIds.every(id => id.startsWith("30000000-"))).toBe(true);
    for (const operation of moves) {
      expect(operation.intent).toMatchObject({
        set: { parentId: GARDEN_ID },
        expected: {
          parentId: LOCATION_ID,
          locationId: null,
          entityTypeId: ITEM_TYPE_ID,
          syncChildEntityLocations: false,
        },
      });
    }
    expect(api.commands).toHaveLength(0);

    // Restart the PWA offline: the local move is visible in the location tree and list.
    await page.close();
    const restarted = await context.newPage();
    await restarted.goto("/locations");
    const gardenRow = restarted.locator('[role="treeitem"]').filter({ hasText: "Garden" }).first();
    await expect(gardenRow).toBeVisible();
    await gardenRow.click({ position: { x: 10, y: 10 } });
    await expect(restarted.getByText("Batch item 03", { exact: true }).first()).toBeVisible();

    await gardenRow.getByRole("link", { name: "Garden", exact: true }).click();
    await expect(restarted).toHaveURL(new RegExp(`/location/${GARDEN_ID}$`));
    await expect(restarted.getByRole("heading", { name: "Garden", level: 1 })).toBeVisible();
    await expect(restarted.getByText("Batch item 03", { exact: true }).first()).toBeVisible();
    const panelAfterRestart = restarted.getByTestId("batch-result-summary");
    await expect(panelAfterRestart).toBeVisible();
    await expect(panelAfterRestart.getByTestId("batch-result-waiting")).toContainText("20");

    // Reconnect: the server applies 18 commands, rejects one deleted record and
    // one concurrent placement change; the panel shows the partial result.
    await setOnline(restarted);
    await expect.poll(async () => api.commands.length, { timeout: 60_000 }).toBe(20);
    await expect(panelAfterRestart.getByTestId("batch-result-applied")).toContainText("18", { timeout: 60_000 });
    await expect(panelAfterRestart.getByTestId("batch-result-attention")).toContainText("2");
    await expect(panelAfterRestart.locator('[data-testid="batch-result-row"][data-status="conflict"]')).toHaveCount(2);
    await expect
      .poll(
        async () => {
          const ops = await readQueue(restarted);
          return {
            accepted: ops.filter(operation => operation.status === "accepted").length,
            conflict: ops.filter(operation => operation.status === "conflict").length,
          };
        },
        { timeout: 30_000 }
      )
      .toEqual({ accepted: 18, conflict: 2 });
    await panelAfterRestart.getByTestId("batch-result-dismiss").click();
    await expect(panelAfterRestart).toHaveCount(0);

    const sentMoves = api.commands.filter(command => command.envelope.type === "entity.move");
    expect(sentMoves).toHaveLength(20);
    expect(new Set(sentMoves.map(command => command.envelope.batchId)).size).toBe(1);
    expect(new Set(sentMoves.map(command => command.envelope.commandId)).size).toBe(20);
    // Wipe and ordinary REST entity mutations were not used.
    expect(api.mutations.filter(entry => !entry.startsWith("POST /api/v1/offline/"))).toEqual([]);
  });

  test("quick quantity edit, duplicate with options and delete queue locally; wipe stays online-only", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    const api = await mockActionsApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot, {
      duplicateSettings: {
        copyMaintenance: true,
        copyAttachments: true,
        copyCustomFields: true,
        copyPrefixOverride: "Черновик: ",
      },
    });

    // Quick quantity edit goes through entity.update with addressed expectations.
    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByRole("heading", { name: "Cordless drill", level: 1 })).toBeVisible();
    await page.getByTestId("item-quantity-increase").click();
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");
    let queue = await readQueue(page);
    expect(queue).toHaveLength(1);
    expect(queue[0]).toMatchObject({
      type: "entity.update",
      batchId: null,
      intent: {
        entityId: ITEM_ID,
        scalars: {
          set: { quantity: 2 },
          expected: { quantity: 1 },
        },
      },
    });
    const quantityCommandId = queue[0]!.commandId as string;

    // Duplicate with explicit temporary options through the item card menu.
    await page.getByTestId("item-actions-menu").click();
    await page.getByRole("menuitem", { name: "Копировать" }).click({ modifiers: ["Shift"] });
    const duplicateDialog = page.getByRole("dialog");
    await expect(duplicateDialog).toBeVisible();
    // Choose a custom temporary selection: keep prefix, copy custom fields only.
    await duplicateDialog.locator("#copy-maintenance").click();
    await duplicateDialog.locator("#copy-attachments").click();
    await duplicateDialog.getByRole("button", { name: "Копировать" }).click();
    await expect.poll(async () => new URL(page.url()).pathname, { timeout: 10_000 }).not.toBe(`/item/${ITEM_ID}`);
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]{36}$/);
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");
    const duplicatedId = new URL(page.url()).pathname.split("/").pop()!;
    expect(duplicatedId).not.toBe(ITEM_ID);

    queue = await readQueue(page);
    expect(queue).toHaveLength(2);
    const duplicateOperation = queue.find(operation => operation.type === "entity.duplicate")!;
    expect(duplicateOperation).toMatchObject({
      batchId: null,
      dependsOn: [quantityCommandId],
      intent: {
        sourceId: ITEM_ID,
        newEntityId: duplicatedId,
        expectedVersion: {
          $bind: {
            commandId: quantityCommandId,
            records: "entities",
            recordId: ITEM_ID,
            field: "version",
          },
        },
        copyPrefix: "Черновик: ",
        copyAttachments: false,
        copyMaintenance: false,
        copyCustomFields: true,
      },
      localEffect: {
        kind: "entity.duplicate",
        sourceId: ITEM_ID,
        newEntityId: duplicatedId,
        copyPrefix: "Черновик: ",
        copyAttachments: false,
        copyMaintenance: false,
        copyCustomFields: true,
      },
    });

    // Deleting a confirmed item queues entity.delete instead of REST.
    await page.goto(`/item/${ITEM_ID}`);
    await page.getByTestId("item-actions-menu").click();
    await page.getByRole("menuitem", { name: "Удалить" }).click();
    const confirmDialog = page.getByRole("alertdialog");
    await confirmDialog.getByRole("button", { name: "Подтвердить" }).click();
    await expect(page).toHaveURL(/\/home$/);
    queue = await readQueue(page);
    const deleteOperation = queue.find(operation => operation.type === "entity.delete")!;
    expect(deleteOperation).toMatchObject({
      batchId: null,
      dependsOn: [quantityCommandId],
      intent: {
        entityId: ITEM_ID,
        expectedVersion: {
          $bind: {
            commandId: quantityCommandId,
            records: "entities",
            recordId: ITEM_ID,
            field: "version",
          },
        },
      },
      localEffect: { kind: "entity.delete", entityId: ITEM_ID },
    });
    expect(queue).toHaveLength(3);

    // Wipe inventory remains an online-only admin screen/action and never becomes a local command.
    await page.goto("/collection/tools");
    await expect(page).toHaveURL(/\/home\/?$/);
    await expect(page.getByRole("button", { name: "Стереть данные инвентаризации" })).toHaveCount(0);
    expect(await readQueue(page)).toHaveLength(3);
    expect(api.mutations.filter(entry => entry.includes("/actions/wipe"))).toEqual([]);
    expect(api.mutations.filter(entry => !entry.startsWith("POST /api/v1/offline/"))).toEqual([]);
  });

  test("prints confirmed offline labels locally and enables a new record only after acceptance", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    const api = await mockActionsApi(context, snapshot, async envelope => {
      if (envelope.type !== "entity.create") {
        return null;
      }
      const payload = envelope.payload as Record<string, unknown>;
      const entity: OfflineSnapshotEntity = {
        id: payload.entityId as string,
        version: "ver_new_item",
        assetId: "000-777",
        name: payload.name as string,
        description: String(payload.description ?? ""),
        notes: "",
        quantity: Number(payload.quantity ?? 1),
        insured: false,
        archived: false,
        createdAt: "2026-12-21T12:05:00Z",
        updatedAt: "2026-12-21T12:05:00Z",
        parentId: (payload.parentId as string | null) ?? null,
        locationId: (payload.locationId as string | null) ?? null,
        entityTypeId: payload.entityTypeId as string,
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
      };
      return {
        status: 200,
        body: resultEnvelope(envelope, {
          stateRevision: 44,
          records: { ...emptyRecords(), entities: [entity] },
        }),
      };
    });
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    // A confirmed item's label is rendered locally without any server route.
    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByRole("heading", { name: "Cordless drill", level: 1 })).toBeVisible();
    await page.getByTestId("label-maker-open").click();
    const labelDialog = page.getByRole("dialog");
    await expect(labelDialog).toBeVisible();
    const image = labelDialog.getByTestId("label-maker-image");
    await expect(image).toBeVisible();
    await expect(image).toHaveAttribute("src", /^data:image\/png/);
    await expect(image).toHaveAttribute("data-label-url", `${new URL(page.url()).origin}/a/000-002`);
    expect(api.labelRequests).toEqual([]);
    await page.keyboard.press("Escape");

    // Bulk label generator reads confirmed local records and renders local QR images.
    await page.goto("/reports/label-generator");
    await expect(page.locator("img[data-label-value]").first()).toBeVisible();
    const labelValues = await page
      .locator("img[data-label-value]")
      .evaluateAll(images => images.slice(0, 2).map(image => image.getAttribute("data-label-value")));
    expect(labelValues[0]).toBe(`${new URL(page.url()).origin}/a/000-002`);
    expect(labelValues[1]).toBe(`${new URL(page.url()).origin}/a/000-002`);
    const qrSources = await page
      .locator("img[data-label-value]")
      .evaluateAll(images => images.slice(0, 2).map(image => image.getAttribute("src") ?? ""));
    expect(qrSources.every(source => source.startsWith("data:image/svg+xml"))).toBe(true);
    expect(api.labelRequests).toEqual([]);

    // Create a new item offline: its label is unavailable until the server accepts it.
    await page.goto(`/location/${LOCATION_ID}`);
    await expect(page.getByRole("heading", { name: "Attic", level: 1 })).toBeVisible();
    await page.getByRole("button", { name: "Создать предмет" }).click();
    const createDialog = page.getByRole("dialog");
    await expect(createDialog).toBeVisible();
    await createDialog.getByRole("textbox").first().fill("Offline label item");
    await createDialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]{36}$/);
    const newItemId = new URL(page.url()).pathname.split("/").pop()!;
    await expect(page.getByTestId("item-write-status")).toContainText("Сохранено на устройстве");

    await page.getByTestId("label-maker-open").click();
    const newLabelDialog = page.getByRole("dialog");
    await expect(newLabelDialog).toBeVisible();
    await expect(newLabelDialog.getByTestId("label-maker-unavailable")).toBeVisible();
    await expect(newLabelDialog.getByTestId("label-browser-print")).toBeDisabled();
    await expect(newLabelDialog.getByTestId("label-maker-image")).toHaveCount(0);
    await page.keyboard.press("Escape");

    await setOnline(page);
    await expect.poll(async () => api.commands.length, { timeout: 60_000 }).toBe(1);
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "accepted", {
      timeout: 60_000,
    });
    await page.getByTestId("label-maker-open").click();
    const acceptedDialog = page.getByRole("dialog");
    await expect(acceptedDialog.getByTestId("label-maker-image")).toBeVisible();
    await expect(acceptedDialog.getByTestId("label-maker-image")).toHaveAttribute(
      "data-label-url",
      `${new URL(page.url()).origin}/a/000-777`
    );
    await expect(acceptedDialog.getByTestId("label-browser-print")).toBeEnabled();
    await expect(acceptedDialog.getByTestId("label-maker-unavailable")).toHaveCount(0);
    expect(newItemId).toMatch(/^[0-9a-f-]{36}$/);
    expect(api.labelRequests).toEqual([]);
  });

  test("collection label settings saved online flow into the refreshed offline copy and local preview", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    for (const entity of snapshot.entities) {
      entity.attachments = [];
    }
    const api = await mockActionsApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);
    await setOnline(page);
    await page.goto("/offline");
    const collectionCard = page.getByTestId(`offline-collection-${COLLECTION_A}`);
    await expect(collectionCard).toBeVisible();
    await collectionCard.getByTestId("offline-refresh-collection").click();
    await expect(collectionCard.getByTestId("offline-collection-status")).toContainText("Онлайн", { timeout: 15_000 });

    // The offline copy exists, so the local preview is used even while online.
    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByTestId("label-maker-open")).toBeVisible();
    await page.getByTestId("label-maker-open").click();
    const beforeDialog = page.getByRole("dialog");
    await expect(beforeDialog.getByTestId("label-maker-image")).toBeVisible();
    const beforeImage = await beforeDialog.getByTestId("label-maker-image").getAttribute("src");
    expect(beforeImage).toMatch(/^data:image\/png/);
    await page.keyboard.press("Escape");

    // Save the three switches online with the collection settings form.
    await page.goto("/collection/settings");
    await expect(
      page.getByRole("heading", { name: "Этикетки" }).or(page.getByText("Этикетки", { exact: true }))
    ).toBeVisible();
    await page.locator("#label-show-description").click();
    await page.locator("#label-show-tags").click();
    await page.locator("#label-show-location").click();
    await page.getByRole("button", { name: "Сохранить настройки" }).click();
    await expect.poll(() => api.mutations).toContain("PUT /api/v1/groups");
    await expect(page.locator("#label-show-description")).toBeChecked();
    await expect(page.locator("#label-show-tags")).toBeChecked();
    await expect(page.locator("#label-show-location")).not.toBeChecked();

    // Refresh the saved offline copy from the updated snapshot.
    await page.goto("/offline");
    await expect(page.getByTestId(`offline-collection-${COLLECTION_A}`)).toBeVisible();
    await page.getByTestId("offline-refresh-collection").click();
    await expect
      .poll(async () =>
        page.evaluate(async () => {
          const db = await new Promise<IDBDatabase>((resolve, reject) => {
            const request = indexedDB.open("thingatlas-offline");
            request.onsuccess = () => resolve(request.result);
            request.onerror = () => reject(request.error);
          });
          try {
            const records = await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
              const tx = db.transaction("copies", "readonly");
              const request = tx.objectStore("copies").getAll();
              request.onsuccess = () => resolve(request.result as Array<Record<string, unknown>>);
              request.onerror = () => reject(request.error);
            });
            return records[0]?.snapshot
              ? (records[0].snapshot as { collection: { labelSettings?: Record<string, boolean> } }).collection
                  .labelSettings
              : null;
          } finally {
            db.close();
          }
        })
      )
      .toEqual({ showDescription: true, showTags: true, showLocation: false });

    // The local preview now renders from the refreshed snapshot settings.
    await page.goto(`/item/${ITEM_ID}`);
    await page.getByTestId("label-maker-open").click();
    const afterDialog = page.getByRole("dialog");
    const afterImage = afterDialog.getByTestId("label-maker-image");
    await expect(afterImage).toBeVisible();
    await expect(afterImage).toHaveAttribute("src", /^data:image\/png/);
    expect(await afterImage.getAttribute("src")).not.toBe(beforeImage);
    expect(api.labelRequests).toEqual([]);
  });

  test("a location created offline is selectable in the same-session item editor and is a move dependency", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    const api = await mockActionsApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto(`/item/${ITEM_ID}/edit`);
    await expect(page.getByTestId("item-save-details")).toBeVisible();
    // Load the location tree before creating the new location so the editor
    // exercises the same-session stale-store path, not a fresh page reload.
    await page.getByTestId("item-location-field").getByRole("combobox").click();
    await expect(page.getByRole("option", { name: "Attic", exact: true })).toBeVisible();
    await page.mouse.click(1270, 400);
    await expect(page.getByRole("option", { name: "Attic", exact: true })).toBeHidden();

    const locationName = "Офлайн кладовая";
    await page.keyboard.press("Shift+Digit2");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill(locationName);
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/location\/[0-9a-f-]{36}$/);
    await expect(page.getByRole("heading", { name: locationName, level: 1 })).toBeVisible();
    const locationId = new URL(page.url()).pathname.split("/").pop()!;

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}/edit$`));
    await expect(page.getByTestId("item-save-details")).toBeVisible();
    await page.getByTestId("item-location-field").getByRole("combobox").click();
    const locationOption = page.getByRole("option", { name: locationName, exact: true });
    await expect(locationOption).toBeVisible();
    await locationOption.click();
    await page.getByTestId("item-save-details").click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");

    const queue = await readQueue(page);
    const locationCreate = queue.find(
      operation =>
        operation.type === "entity.create" && (operation.intent as { name?: string } | undefined)?.name === locationName
    );
    expect(locationCreate).toBeTruthy();
    const move = queue.find(
      operation =>
        operation.type === "entity.move" &&
        (operation.intent as { entityId?: string } | undefined)?.entityId === ITEM_ID
    );
    expect(move).toMatchObject({
      dependsOn: expect.arrayContaining([locationCreate!.commandId]),
      intent: { set: { parentId: locationId } },
    });
    expect(api.mutations).toEqual([]);
  });

  test("editor placement changes and template creation queue domain commands", async ({ page, context, baseURL }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    const api = await mockActionsApi(context, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    // Move an item through the editor placement selector.
    await page.goto(`/item/${ITEM_ID}/edit`);
    await expect(page.getByTestId("item-save-details")).toBeVisible();
    await page.getByTestId("item-location-field").getByRole("combobox").click();
    await page.getByRole("option", { name: "Garden", exact: true }).click();
    await page.getByTestId("item-save-details").click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");

    let queue = await readQueue(page);
    expect(queue).toHaveLength(1);
    expect(queue[0]).toMatchObject({
      type: "entity.move",
      intent: {
        entityId: ITEM_ID,
        set: { parentId: GARDEN_ID },
        expected: {
          parentId: LOCATION_ID,
          locationId: null,
          entityTypeId: ITEM_TYPE_ID,
          syncChildEntityLocations: false,
        },
      },
      localEffect: { kind: "entity.move", entityId: ITEM_ID, set: { parentId: GARDEN_ID } },
    });

    // Move a location through its editor parent selector.
    await page.goto(`/location/${LOCATION_ID}/edit`);
    await expect(page.getByTestId("location-save")).toBeVisible();
    await page.getByTestId("location-parent-field").getByRole("combobox").click();
    await page.getByRole("option", { name: "Garden", exact: true }).click();
    await page.getByTestId("location-save").click();
    await expect(page).toHaveURL(new RegExp(`/location/${LOCATION_ID}$`));
    queue = await readQueue(page);
    expect(queue).toHaveLength(2);
    const locationMove = queue.find(
      operation =>
        operation.type === "entity.move" && (operation.intent as { entityId?: string }).entityId === LOCATION_ID
    )!;
    expect(locationMove).toMatchObject({
      type: "entity.move",
      intent: {
        entityId: LOCATION_ID,
        set: { parentId: GARDEN_ID },
        expected: {
          parentId: null,
          locationId: null,
          entityTypeId: LOCATION_TYPE_ID,
          syncChildEntityLocations: false,
        },
      },
    });

    // Create an item from a template in the prepared collection.
    await page.goto(`/location/${LOCATION_ID}`);
    await expect(page.getByRole("heading", { name: "Attic", level: 1 })).toBeVisible();
    await page.getByRole("button", { name: "Создать предмет" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByTestId("template-selector-trigger").click();
    await page.getByRole("option", { name: /Drill template/ }).click();
    await expect(dialog.getByRole("textbox").first()).toHaveValue("Cordless drill");
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]{36}$/);
    const newItemId = new URL(page.url()).pathname.split("/").pop()!;
    queue = await readQueue(page);
    expect(queue).toHaveLength(3);
    const templateOperation = queue.find(operation => operation.type === "entity.createFromTemplate")!;
    expect(templateOperation).toMatchObject({
      intent: {
        entityId: newItemId,
        templateId: examples.ids.templateDrill,
        values: {
          name: "Cordless drill",
          entityTypeId: ITEM_TYPE_ID,
          parentId: LOCATION_ID,
          tagIds: [TAG_ID],
        },
      },
    });
    expect(templateOperation.intent).toHaveProperty("templateBasis");
    expect(templateOperation.localEffect).toMatchObject({ kind: "entity.createFromTemplate" });
    expect(api.mutations).toEqual([]);
  });
});
