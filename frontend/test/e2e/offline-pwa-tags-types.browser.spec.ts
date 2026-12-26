import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const TAG_TOOLS = examples.ids.tagTools!;
const ENTITY_ID = examples.ids.itemDrill!;
const INDEPENDENT_TAG_ID = "29000000-0000-4000-8000-000000000099";
const NIL_UUID = "00000000-0000-0000-0000-000000000000";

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
  snapshot.snapshotVersion = "snap_tags_types_1";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  return snapshot;
}

async function seedOffline(page: Page, snapshot: OfflineSnapshotV1): Promise<void> {
  await page.evaluate(
    async ({ databaseName, instanceId, principalId, user, snapshot, preferencesKey, sessionCacheKey }) => {
      const request = indexedDB.open(databaseName, 2);
      request.onupgradeneeded = () => {
        const database = request.result;
        const stores: Array<[string, IDBObjectStoreParameters]> = [
          ["principals", { keyPath: "instanceId" }],
          ["versions", { keyPath: ["instanceId", "principalId", "collectionId"] }],
          ["copies", { keyPath: ["instanceId", "principalId", "collectionId"] }],
          [
            "files",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "fileId"],
            },
          ],
          [
            "staging",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "stagingId"],
            },
          ],
          [
            "queue",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
            },
          ],
          [
            "overlays",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
            },
          ],
          [
            "confirmedResults",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "commandId"],
            },
          ],
          [
            "outgoingFiles",
            {
              keyPath: ["instanceId", "principalId", "collectionId", "commandId", "fileId"],
            },
          ],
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
        tx.objectStore("principals").put({
          instanceId,
          principalId,
          generation: 1,
        });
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
      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId: snapshot.collectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId: new URL(page.url()).origin,
      principalId: USER_A,
      user: { ...user, id: USER_A },
      snapshot,
      preferencesKey,
      sessionCacheKey,
    }
  );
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

function emptyRecords() {
  return {
    entities: [],
    tags: [],
    entityTypes: [],
    templates: [],
    maintenanceEntries: [],
  };
}

interface MockApi {
  snapshot: OfflineSnapshotV1;
  commands: Array<{ envelope: Record<string, unknown> }>;
  versionCounter: number;
}

function applyCommand(api: MockApi, envelope: Record<string, unknown>) {
  const type = envelope.type as string;
  const payload = envelope.payload as Record<string, unknown>;
  const write = api.snapshot.write!;
  const revision = write.stateRevision + 1;
  const accepted = (records: Record<string, unknown>, removed: Record<string, unknown>) => {
    write.stateRevision = revision;
    api.versionCounter += 1;
    return {
      status: 200,
      body: {
        contractVersion: 1,
        commandId: envelope.commandId,
        batchId: null,
        status: "applied",
        stateRevision: revision,
        instanceEpoch: envelope.instanceEpoch,
        membershipId: envelope.membershipId,
        acceptedAt: "2026-12-21T12:05:10Z",
        replayWindowEndsAt: "2027-01-20T12:05:10Z",
        records,
        removed,
      },
    };
  };

  if (type === "tag.create") {
    const tag = {
      id: payload.tagId as string,
      version: `ver_tag_${api.versionCounter}`,
      parentId: typeof payload.parentId === "string" && payload.parentId ? payload.parentId : NIL_UUID,
      name: payload.name as string,
      description: (payload.description as string) ?? "",
      color: (payload.color as string) ?? "",
      icon: (payload.icon as string) ?? "",
    };
    api.snapshot.tags.push(tag);
    return accepted({ ...emptyRecords(), tags: [tag] }, emptyRemoved());
  }
  if (type === "tag.update") {
    const tag = api.snapshot.tags.find(entry => entry.id === payload.tagId)!;
    const set = (payload.set ?? {}) as Record<string, unknown>;
    for (const [key, value] of Object.entries(set)) {
      if (key === "parentId") {
        tag.parentId = typeof value === "string" && value ? value : NIL_UUID;
      } else if (key in tag) {
        (tag as unknown as Record<string, unknown>)[key] = value;
      }
    }
    tag.version = `ver_tag_${api.versionCounter}`;
    return accepted({ ...emptyRecords(), tags: [tag] }, emptyRemoved());
  }
  if (type === "tag.delete") {
    const tagId = payload.tagId as string;
    api.snapshot.tags = api.snapshot.tags.filter(tag => tag.id !== tagId);
    for (const entity of api.snapshot.entities) {
      entity.tagIds = entity.tagIds.filter(id => id !== tagId);
    }
    return accepted(emptyRecords(), { ...emptyRemoved(), tags: [tagId] });
  }
  if (type === "entityType.create") {
    const entityType = {
      id: payload.entityTypeId as string,
      version: `ver_type_${api.versionCounter}`,
      name: payload.name as string,
      description: "",
      isLocation: Boolean(payload.isLocation),
      icon: (payload.icon as string) ?? "",
      defaultTemplateId: (payload.defaultTemplateId as string | null) ?? null,
    };
    api.snapshot.entityTypes.push(entityType);
    return accepted({ ...emptyRecords(), entityTypes: [entityType] }, emptyRemoved());
  }
  if (type === "entityType.update") {
    const entityType = api.snapshot.entityTypes.find(entry => entry.id === payload.entityTypeId)!;
    const set = (payload.set ?? {}) as Record<string, unknown>;
    for (const [key, value] of Object.entries(set)) {
      if (key in entityType) {
        (entityType as unknown as Record<string, unknown>)[key] = value;
      }
    }
    entityType.version = `ver_type_${api.versionCounter}`;
    return accepted({ ...emptyRecords(), entityTypes: [entityType] }, emptyRemoved());
  }
  if (type === "entityType.delete") {
    const typeId = payload.entityTypeId as string;
    api.snapshot.entityTypes = api.snapshot.entityTypes.filter(entry => entry.id !== typeId);
    return accepted(emptyRecords(), {
      ...emptyRemoved(),
      entityTypes: [typeId],
    });
  }
  if (type === "entity.update") {
    const entity = api.snapshot.entities.find(entry => entry.id === payload.entityId)!;
    const tags = payload.tags as { add?: string[]; remove?: string[] } | undefined;
    if (tags) {
      const next = new Set(entity.tagIds);
      for (const tagId of tags.add ?? []) next.add(tagId);
      for (const tagId of tags.remove ?? []) next.delete(tagId);
      entity.tagIds = [...next];
    }
    entity.version = `ver_entity_${api.versionCounter}`;
    return accepted({ ...emptyRecords(), entities: [entity] }, emptyRemoved());
  }
  return {
    status: 409,
    body: {
      contractVersion: 1,
      commandId: envelope.commandId,
      status: "rejected",
      code: "invalid_request",
    },
  };
}

async function mockOfflineApi(page: Page, snapshot: OfflineSnapshotV1): Promise<MockApi> {
  const api: MockApi = { snapshot, commands: [], versionCounter: 0 };
  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (path === "/api/v1/status") return route.fulfill({ json: baseStatus });
    if (path === "/api/v1/users/self") return route.fulfill({ json: { item: { ...user, id: USER_A } } });
    if (path === "/api/v1/users/self/settings") return route.fulfill({ json: { item: { language: "ru" } } });
    if (path === "/api/v1/users/logout" || path === "/api/v1/users/logout/all") {
      return route.fulfill({ status: 200, json: {} });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({
        json: [
          {
            id: api.snapshot.collectionId,
            name: api.snapshot.collection.name,
            role: "owner",
            commercialStatus: "active",
            currency: api.snapshot.collection.currency,
          },
        ],
      });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({
        json: {
          id: api.snapshot.collectionId,
          name: api.snapshot.collection.name,
          currency: api.snapshot.collection.currency,
          commercialStatus: "active",
          role: "owner",
        },
      });
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      return route.fulfill({
        json: api.snapshot,
        headers: { "Cache-Control": "no-store" },
      });
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && method === "POST") {
      const envelope = request.postDataJSON() as Record<string, unknown>;
      api.commands.push({ envelope });
      const outcome = applyCommand(api, envelope);
      return route.fulfill({
        status: outcome.status,
        json: outcome.body,
        headers: { "Cache-Control": "no-store" },
      });
    }
    if (method === "GET") return route.fulfill({ json: [] });
    return route.fulfill({ json: {} });
  });
  return api;
}

async function prepareSession(page: Page, context: BrowserContext, baseURL: string | undefined): Promise<void> {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    localStorage.setItem("e2e-online", "false");
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get: () => localStorage.getItem("e2e-online") === "true",
    });
  });
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

function sidebarLink(page: Page, name: string) {
  return page.locator("[data-sidebar='sidebar']").getByRole("link", { name, exact: true });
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

test.describe("Offline PWA tags and entity types", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("creates, edits and deletes tags and types offline, searches local renames and sends them on reconnect", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(180_000);
    const snapshot = preparedSnapshot();
    const api = await mockOfflineApi(page, snapshot);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    // Create a new tag offline and keep it after a page restart.
    await page.goto("/tags");
    await expect(page.getByRole("link", { name: "Tools", exact: true })).toBeVisible();
    await page.keyboard.press("Shift+3");
    let dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Roof offline");
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/tag\/[0-9a-f-]+$/u);
    const createdTagId = /\/([0-9a-f-]+)$/u.exec(new URL(page.url()).pathname)![1]!;
    await expect(page.getByRole("heading", { name: "Roof offline" })).toBeVisible();
    await sidebarLink(page, "Метки").click();
    await expect(page).toHaveURL(/\/tags$/);
    await expect(page.getByRole("link", { name: "Roof offline", exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByRole("link", { name: "Roof offline", exact: true })).toBeVisible();
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    // Edit an existing tag; local search and tag filter see the renamed tag.
    await page.getByRole("link", { name: "Tools", exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/tag/${TAG_TOOLS}$`));
    await expect(page.getByRole("heading", { name: "Tools", exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Редактировать", exact: true }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Gear tools");
    await dialog.getByRole("button", { name: "Обновить", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Gear tools", exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByRole("heading", { name: "Gear tools", exact: true })).toBeVisible();

    await sidebarLink(page, "Поиск").click();
    await expect(page).toHaveURL(/\/search$/);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    const searchInput = page.getByRole("textbox", { name: "Поиск" }).first();
    await searchInput.fill("Gear");
    await page.getByRole("button", { name: "Поиск", exact: true }).last().click();
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByText("Gear tools").first()).toBeVisible();
    await page.goto(`/search?q=Gear&tag=${TAG_TOOLS}`);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByText("Gear tools").first()).toBeVisible();

    // Add the locally created tag to the existing item through the quick
    // change-tags dialog; the queued command must be an addressed tags.add,
    // not a whole tagIds replacement, and wait for the tag create.
    await page.evaluate(() => {
      const raw = localStorage.getItem("homebox/preferences/location");
      const prefs = raw ? JSON.parse(raw) : {};
      prefs.itemDisplayView = "table";
      localStorage.setItem("homebox/preferences/location", JSON.stringify(prefs));
    });
    await page.goto("/search?q=Gear");
    const itemRow = page.getByRole("row", { name: /Cordless drill/u });
    await expect(itemRow).toBeVisible();
    await itemRow.getByRole("button", { name: "Открыть меню", exact: true }).click();
    await page.getByRole("menuitem", { name: "Изменить метки", exact: true }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    const addTagsInput = dialog.getByPlaceholder("Выбрать метки").first();
    await addTagsInput.click();
    await addTagsInput.fill("Roof");
    await page.keyboard.press("Enter");
    await expect(dialog.getByText("Roof offline").first()).toBeVisible();
    await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
    await expect(dialog).toBeHidden();
    const queuedAfterTags = await readQueue(page);
    const tagCreateOperation = queuedAfterTags.find(operation => operation.type === "tag.create")!;
    const itemTagOperation = queuedAfterTags.find(operation => operation.type === "entity.update")!;
    expect(itemTagOperation.intent).toMatchObject({
      entityId: ENTITY_ID,
      tags: { add: [createdTagId], remove: [] },
    });
    expect((itemTagOperation.intent as Record<string, unknown>).tagIds).toBeUndefined();
    expect(itemTagOperation.dependsOn).toContain(tagCreateOperation.commandId);

    // Delete the new tag while offline; it stays deleted after restart.
    await sidebarLink(page, "Метки").click();
    await expect(page).toHaveURL(/\/tags$/);
    await page.getByRole("link", { name: "Roof offline", exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/tag/${createdTagId}$`));
    await expect(page.getByRole("heading", { name: "Roof offline" })).toBeVisible();
    await page.getByRole("button", { name: "Удалить", exact: true }).click();
    const confirmation = page.getByRole("alertdialog");
    await expect(confirmation).toBeVisible();
    await confirmation.getByRole("button", { name: "Подтвердить", exact: true }).click();
    await expect(page).toHaveURL(/\/tags$/);
    await expect(page.getByRole("link", { name: "Roof offline", exact: true })).toHaveCount(0);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Метки", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "Gear tools", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "Roof offline", exact: true })).toHaveCount(0);

    // Create, rename and delete an entity type offline.
    await sidebarLink(page, "Типы объектов").click();
    await expect(page).toHaveURL(/\/collection\/entity-types$/);
    await expect(page.getByRole("heading", { name: "Типы объектов", exact: true })).toBeVisible();
    await page.getByRole("main").getByRole("button", { name: "Создать", exact: true }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Gadget offline");
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page.getByText("Gadget offline", { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByText("Gadget offline", { exact: true })).toBeVisible();

    const card = page
      .getByText("Gadget offline", { exact: true })
      .locator("xpath=ancestor::div[contains(concat(' ', normalize-space(@class), ' '), ' p-4 ')][1]");
    await card.getByRole("button").first().click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill("Gadget offline v2");
    await dialog.getByRole("button", { name: "Обновить", exact: true }).click();
    await expect(page.getByText("Gadget offline v2", { exact: true })).toBeVisible();
    await expect(page.getByText("Gadget offline", { exact: true })).toHaveCount(0);

    const renamedCard = page
      .getByText("Gadget offline v2", { exact: true })
      .locator("xpath=ancestor::div[contains(concat(' ', normalize-space(@class), ' '), ' p-4 ')][1]");
    await renamedCard.getByRole("button").nth(1).click();
    await confirmation.getByRole("button", { name: "Подтвердить", exact: true }).click();
    await expect(page.getByText("Gadget offline v2", { exact: true })).toHaveCount(0);
    await page.reload();
    await expect(page.getByRole("heading", { name: "Типы объектов", exact: true })).toBeVisible();
    await expect(page.getByText("Gadget offline v2", { exact: true })).toHaveCount(0);
    await expect(page.getByText("Gadget offline", { exact: true })).toHaveCount(0);

    // No commands were sent while offline.
    expect(api.commands).toHaveLength(0);
    const queued = await readQueue(page);
    expect(queued).toHaveLength(7);
    expect(queued.every(operation => operation.status === "pending")).toBe(true);

    // Another online channel adds an independent tag to the item while this
    // device is offline; the addressed add must preserve it on the server.
    api.snapshot.tags.push({
      id: INDEPENDENT_TAG_ID,
      version: "ver_independent_tag",
      parentId: NIL_UUID,
      name: "Independent tag",
      description: "",
      color: "",
      icon: "",
    });
    api.snapshot.entities.find(entity => entity.id === ENTITY_ID)!.tagIds.push(INDEPENDENT_TAG_ID);

    // Reconnect: reference creates resolve before their dependent updates/deletes.
    await page.evaluate(() => {
      localStorage.setItem("e2e-online", "true");
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => true });
      window.dispatchEvent(new Event("online"));
    });
    await expect.poll(() => api.commands.length, { timeout: 30_000 }).toBe(7);
    const types = api.commands.map(entry => entry.envelope.type as string);
    const firstIndexOf = (type: string) => types.indexOf(type);
    const lastIndexOf = (type: string) => types.lastIndexOf(type);
    expect(firstIndexOf("tag.create")).toBeGreaterThanOrEqual(0);
    expect(firstIndexOf("entity.update")).toBeGreaterThan(firstIndexOf("tag.create"));
    expect(firstIndexOf("tag.delete")).toBeGreaterThan(firstIndexOf("entity.update"));
    const itemCommand = api.commands.find(entry => entry.envelope.type === "entity.update")!;
    expect(itemCommand.envelope.payload).toMatchObject({
      entityId: ENTITY_ID,
      tags: { add: [createdTagId], remove: [] },
    });
    expect((itemCommand.envelope.payload as Record<string, unknown>).tagIds).toBeUndefined();
    expect(firstIndexOf("entityType.create")).toBeGreaterThanOrEqual(0);
    expect(firstIndexOf("entityType.update")).toBeGreaterThan(firstIndexOf("entityType.create"));
    expect(lastIndexOf("entityType.delete")).toBeGreaterThan(firstIndexOf("entityType.update"));
    expect(types.filter(type => type === "tag.update")).toHaveLength(1);

    await expect
      .poll(async () => (await readQueue(page)).every(operation => operation.status === "accepted"), {
        timeout: 30_000,
      })
      .toBe(true);
    const serverItem = api.snapshot.entities.find(entity => entity.id === ENTITY_ID)!;
    expect(serverItem.tagIds).toContain(INDEPENDENT_TAG_ID);
    expect(serverItem.tagIds).toContain(TAG_TOOLS);
    expect(serverItem.tagIds).not.toContain(createdTagId);

    // Local changes remain visible after the accepted results arrive.
    await sidebarLink(page, "Метки").click();
    await expect(page).toHaveURL(/\/tags$/);
    await expect(page.getByRole("link", { name: "Gear tools", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "Roof offline", exact: true })).toHaveCount(0);
    await page.evaluate(() => {
      const raw = localStorage.getItem("homebox/preferences/location");
      const prefs = raw ? JSON.parse(raw) : {};
      prefs.itemDisplayView = "card";
      localStorage.setItem("homebox/preferences/location", JSON.stringify(prefs));
    });
    await page.goto(`/search?q=Gear&tag=${TAG_TOOLS}`);
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();
    await expect(page.getByText("Gear tools").first()).toBeVisible();
    await page.goto("/collection/entity-types");
    await expect(page.getByRole("heading", { name: "Типы объектов", exact: true })).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByText("Gadget offline", { exact: true })).toHaveCount(0);
  });
});
