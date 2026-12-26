import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../support/offline-write-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const examples = loadOfflineWriteExamples();
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const TEMPLATE_ID = examples.ids.templateDrill!;
const LOCATION = examples.ids.locationAttic!;
const TAG = examples.ids.tagTools!;
const TYPE_ITEM = examples.ids.typeItem!;

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";
const onlineFlagKey = "test:offline-templates-online";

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
  snapshot.snapshotVersion = "snap_templates_e2e";
  snapshot.capturedAt = "2026-12-21T12:00:00Z";
  snapshot.write = {
    contractVersion: 1,
    stateRevision: 42,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
  };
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

interface MockApi {
  commands: Array<{ envelope: Record<string, unknown>; response: Record<string, unknown> }>;
  snapshotRequests: string[];
}

function commandResult(
  commandId: string,
  stateRevision: number,
  records: Record<string, unknown>
): Record<string, unknown> {
  return {
    contractVersion: 1,
    commandId,
    batchId: null,
    status: "applied",
    stateRevision,
    instanceEpoch: examples.snapshot.write!.instanceEpoch,
    membershipId: examples.snapshot.write!.membershipId,
    acceptedAt: "2026-12-21T12:05:00Z",
    replayWindowEndsAt: "2027-01-20T12:05:00Z",
    records: {
      entities: [],
      tags: [],
      entityTypes: [],
      templates: [],
      maintenanceEntries: [],
      ...records,
    },
    removed: {
      entities: [],
      tags: [],
      entityTypes: [],
      templates: [],
      maintenanceEntries: [],
      attachments: [],
    },
  };
}

function serverEntityFromCommand(
  envelope: Record<string, unknown>,
  state: { itemAssetId: string; itemFieldId: string }
) {
  const payload = envelope.payload as {
    entityId: string;
    templateBasis: {
      fields: Array<Record<string, unknown>>;
      defaultInsured: boolean;
      defaultManufacturer: string;
      defaultModelNumber: string;
      defaultLifetimeWarranty: boolean;
      defaultWarrantyDetails: string;
    };
    values: {
      name: string;
      description: string;
      quantity: number;
      parentId: string | null;
      locationId: string | null;
      entityTypeId: string;
      tagIds: string[];
    };
  };
  const basis = payload.templateBasis;
  const values = payload.values;
  return {
    id: payload.entityId,
    version: "ver_offline_item",
    assetId: state.itemAssetId,
    name: values.name,
    description: values.description,
    notes: "",
    quantity: values.quantity,
    insured: basis.defaultInsured,
    archived: false,
    createdAt: "2026-12-21T12:05:00Z",
    updatedAt: "2026-12-21T12:05:00Z",
    parentId: values.parentId,
    locationId: values.locationId ?? null,
    entityTypeId: values.entityTypeId,
    tagIds: values.tagIds,
    serialNumber: "",
    modelNumber: basis.defaultModelNumber,
    manufacturer: basis.defaultManufacturer,
    purchaseDate: null,
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: null,
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: basis.defaultLifetimeWarranty,
    warrantyExpires: null,
    warrantyDetails: basis.defaultWarrantyDetails,
    fields: basis.fields.map((field, index) => ({
      ...field,
      id: index === 0 ? state.itemFieldId : `${field.id}`,
    })),
    attachments: [],
  };
}

async function mockTemplateApi(page: Page): Promise<MockApi> {
  const api: MockApi = { commands: [], snapshotRequests: [] };
  const serverState = {
    itemAssetId: "000-777",
    itemFieldId: "e2e2e2e2-e2e2-4e2e-8e2e-e2e2e2e2e2e2",
  };
  const snapshot = snapshotFixture();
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
        },
      });
      return;
    }
    const snapshotMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/snapshot$/.exec(path);
    if (snapshotMatch && method === "GET") {
      const collectionId = decodeURIComponent(snapshotMatch[1]!);
      api.snapshotRequests.push(collectionId);
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    const commandMatch = /^\/api\/v1\/offline\/collections\/([^/]+)\/commands$/.exec(path);
    if (commandMatch && method === "POST") {
      const envelope = request.postDataJSON() as Record<string, unknown>;
      const commandId = envelope.commandId as string;
      const type = envelope.type as string;
      if (type === "template.create") {
        const payload = envelope.payload as Record<string, unknown>;
        const { templateId, ...content } = payload;
        const response = commandResult(commandId, 43, {
          templates: [
            {
              id: templateId,
              version: "ver_offline_template",
              ...content,
            },
          ],
        });
        api.commands.push({ envelope, response });
        await route.fulfill({ json: response, headers: { "Cache-Control": "no-store" } });
        return;
      }
      if (type === "entity.createFromTemplate") {
        const entity = serverEntityFromCommand(envelope, serverState);
        const response = commandResult(commandId, 44, { entities: [entity] });
        api.commands.push({ envelope, response });
        await route.fulfill({ json: response, headers: { "Cache-Control": "no-store" } });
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
    if (method === "GET") {
      await route.fulfill({ json: [] });
    } else {
      await route.fulfill({ json: {} });
    }
  });
  return api;
}

async function prepareSession(page: Page, context: BrowserContext, baseURL: string | undefined): Promise<void> {
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get() {
        return window.localStorage.getItem("test:offline-templates-online") === "true";
      },
    });
  });
  await page.goto("/");
  await page.locator("#login-form, [data-testid='logout-button']").first().waitFor({ state: "visible" });
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function readStore(page: Page, storeName: string): Promise<Array<Record<string, unknown>>> {
  return page.evaluate(async name => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open("thingatlas-offline");
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    try {
      if (!db.objectStoreNames.contains(name)) return [];
      return await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
        const tx = db.transaction(name, "readonly");
        const request = tx.objectStore(name).getAll();
        request.onsuccess = () => resolve(request.result as Array<Record<string, unknown>>);
        request.onerror = () => reject(request.error);
      });
    } finally {
      db.close();
    }
  }, storeName);
}

test.describe("Offline PWA template flow", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("creates a template and an item from it offline, survives restart and syncs once", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const snapshot = snapshotFixture();
    const api = await mockTemplateApi(page);
    await prepareSession(page, context, baseURL);
    await seedOffline(page, snapshot);

    await page.goto("/templates");
    await expect(page.getByRole("heading", { name: "Drill template" })).toBeVisible({ timeout: 15_000 });

    // Create a template offline with a default name, location, tag and field.
    await page.getByTestId("templates-create-button").first().click();
    const createForm = page.getByTestId("template-create-form");
    await expect(createForm).toBeVisible();
    await page.getByTestId("template-create-name").locator("input").fill("Offline drill template");
    await page.getByTestId("template-create-default-name").locator("input").fill("Offline drill");
    await page.getByTestId("template-create-location").getByRole("combobox").click();
    await page.getByRole("option", { name: "Attic", exact: true }).click();
    await page.getByTestId("template-create-tags").locator("input").click();
    await page.getByTestId("template-create-tags").locator("input").fill("Tools");
    await expect(page.getByRole("option", { name: "Tools", exact: true })).toBeVisible();
    await page.getByRole("option", { name: "Tools", exact: true }).hover();
    await page.getByTestId("template-create-tags").locator("input").press("Enter");
    await expect(page.getByTestId("template-create-tags").getByText("Tools", { exact: true })).toBeVisible();
    await page.getByTestId("template-create-add-field").click();
    await page.getByTestId("template-create-field-name").locator("input").fill("Voltage");
    await page.getByTestId("template-create-field-value").locator("input").fill("18 V");
    await page.getByTestId("template-create-submit").click();
    await expect(createForm).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Offline drill template" })).toBeVisible();

    let queue = await readStore(page, "queue");
    expect(queue).toHaveLength(1);
    const templateOperation = queue[0]!;
    expect(templateOperation.type).toBe("template.create");
    const newTemplateId = (templateOperation.localEffect as { template: { id: string } }).template.id;
    expect((templateOperation.intent as { defaultTagIds: string[] }).defaultTagIds).toEqual([TAG]);
    expect((templateOperation.intent as { defaultLocationId: string }).defaultLocationId).toBe(LOCATION);
    expect((templateOperation.intent as { fields: unknown[] }).fields).toHaveLength(1);

    // Open the locally created template and create an item from it offline.
    await page.goto(`/template/${newTemplateId}`);
    await expect(page.getByRole("heading", { name: "Offline drill template" })).toBeVisible({ timeout: 15_000 });
    await page.getByTestId("template-create-item").click();
    const itemForm = page.getByTestId("template-create-item-form");
    await expect(itemForm).toBeVisible();
    await expect(page.getByTestId("template-item-name").locator("input")).toHaveValue("Offline drill");
    await expect(page.getByTestId("template-create-item-form").getByRole("combobox").first()).toContainText("Attic");
    await page.getByTestId("template-item-name").locator("input").fill("Offline drill spare");
    await page.getByTestId("template-create-item-submit").click();

    await expect(page).toHaveURL(/\/item\/[0-9a-f-]{36}$/);
    const itemUrl = page.url();
    const itemId = itemUrl.split("/item/")[1]!;
    await expect(page.getByRole("heading", { name: "Offline drill spare" })).toBeVisible();
    await expect(page.getByText("Voltage")).toBeVisible();
    await expect(page.getByText("18 V")).toBeVisible();

    queue = await readStore(page, "queue");
    expect(queue).toHaveLength(2);
    expect(queue.map(operation => operation.type).sort()).toEqual(["entity.createFromTemplate", "template.create"]);
    const itemOperation = queue.find(operation => operation.type === "entity.createFromTemplate")!;
    expect(itemOperation.dependsOn).toEqual([templateOperation.commandId]);
    expect(itemOperation.intent).toMatchObject({
      entityId: itemId,
      templateId: newTemplateId,
      values: {
        name: "Offline drill spare",
        parentId: LOCATION,
        tagIds: [TAG],
        entityTypeId: TYPE_ITEM,
      },
    });

    // Restart the PWA while still offline: both local records remain visible.
    await page.reload();
    await expect(page.getByRole("heading", { name: "Offline drill spare" })).toBeVisible({ timeout: 15_000 });
    await page.goto("/templates");
    await expect(page.getByRole("heading", { name: "Offline drill template" })).toBeVisible({ timeout: 15_000 });
    await page.goto(`/template/${TEMPLATE_ID}`);
    await expect(page.getByRole("heading", { name: "Drill template" })).toBeVisible({ timeout: 15_000 });

    // Reconnect: the template is sent first and the dependent item resolves the
    // template basis version from the accepted template result.
    await page.evaluate(key => {
      window.localStorage.setItem(key, "true");
      window.dispatchEvent(new Event("online"));
    }, onlineFlagKey);
    await expect.poll(async () => api.commands.length).toBe(2);
    await expect
      .poll(async () => {
        const operations = await readStore(page, "queue");
        return operations.length === 2 && operations.every(operation => operation.status === "accepted");
      })
      .toBe(true);

    expect(api.commands.map(command => command.envelope.type)).toEqual([
      "template.create",
      "entity.createFromTemplate",
    ]);
    const sentItem = api.commands[1]!.envelope.payload as {
      templateVersion: string;
      templateBasis: { version: string; id: string; fields: unknown[] };
      values: { name: string; parentId: string; tagIds: string[] };
    };
    expect(sentItem.templateVersion).toBe("ver_offline_template");
    expect(sentItem.templateBasis.version).toBe("ver_offline_template");
    expect(sentItem.templateBasis.id).toBe(newTemplateId);
    expect(sentItem.templateBasis.fields).toHaveLength(1);
    expect(sentItem.values).toMatchObject({
      name: "Offline drill spare",
      parentId: LOCATION,
      tagIds: [TAG],
    });
    expect(JSON.stringify(api.commands[1]!.envelope)).not.toContain("$bind");
    expect(api.commands[0]!.envelope.type).toBe("template.create");

    const queueAfterSync = await readStore(page, "queue");
    expect(queueAfterSync).toHaveLength(2);
    const confirmed = await readStore(page, "confirmedResults");
    expect(confirmed.length).toBeGreaterThanOrEqual(2);
    const itemResult = api.commands[1]!.response as {
      records: { entities: Array<{ id: string; assetId: string }> };
    };
    expect(itemResult.records.entities[0]!.id).toBe(itemId);
    expect(itemResult.records.entities[0]!.assetId).toBe("000-777");

    // The accepted server record replaces the provisional local asset ID.
    await page.goto(itemUrl);
    await expect(page.getByRole("heading", { name: "Offline drill spare" })).toBeVisible({ timeout: 15_000 });
    const localAsset = await page.evaluate(async itemIdToFind => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open("thingatlas-offline");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      try {
        const records = await new Promise<Array<Record<string, unknown>>>((resolve, reject) => {
          const tx = db.transaction("confirmedResults", "readonly");
          const request = tx.objectStore("confirmedResults").getAll();
          request.onsuccess = () => resolve(request.result as Array<Record<string, unknown>>);
          request.onerror = () => reject(request.error);
        });
        for (const record of records) {
          const result = record.result as {
            records?: { entities?: Array<{ id: string; assetId: string }> };
          };
          const entity = result.records?.entities?.find(entry => entry.id === itemIdToFind);
          if (entity) {
            return entity.assetId;
          }
        }
        return "";
      } finally {
        db.close();
      }
    }, itemId);
    expect(localAsset).toBe("000-777");
  });

  test("online template page creation uses the ordinary REST create-item route", async ({ page, context, baseURL }) => {
    const createdAt = "2026-12-21T12:00:00Z";
    const templateOut = {
      id: TEMPLATE_ID,
      name: "Drill template",
      description: "Standard online template",
      notes: "",
      defaultQuantity: 1,
      defaultInsured: false,
      defaultName: "Cordless drill",
      defaultDescription: "",
      defaultManufacturer: "",
      defaultModelNumber: "",
      defaultLifetimeWarranty: false,
      defaultWarrantyDetails: "",
      defaultLocation: { id: LOCATION, name: "Attic" },
      defaultTags: [{ id: TAG, name: "Tools" }],
      includeWarrantyFields: false,
      includePurchaseFields: false,
      includeSoldFields: false,
      fields: [
        {
          id: examples.ids.templateFieldVoltage,
          type: "text",
          name: "Voltage",
          textValue: "18 V",
          numberValue: 0,
          booleanValue: false,
          timeValue: "0001-01-01T00:00:00Z",
        },
      ],
      createdAt,
      updatedAt: createdAt,
    };
    const itemId = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d7301";
    const createdItem = {
      id: itemId,
      assetId: "000-888",
      name: "Online drill spare",
      description: "Standard online creation",
      quantity: 2,
      insured: false,
      archived: false,
      createdAt,
      updatedAt: createdAt,
      parent: {
        id: LOCATION,
        name: "Attic",
        assetId: "000-001",
        description: "",
        quantity: 1,
        insured: false,
        archived: false,
        createdAt,
        updatedAt: createdAt,
        soldDate: "",
        itemCount: 0,
      },
      entityType: {
        id: TYPE_ITEM,
        name: "Item",
        description: "",
        isLocation: false,
        icon: "",
        defaultTemplateId: "",
        defaultTemplate: { id: "", name: "", description: "", createdAt, updatedAt: createdAt },
        createdAt,
        updatedAt: createdAt,
      },
      tags: [
        {
          id: TAG,
          name: "Tools",
          parentId: "00000000-0000-0000-0000-000000000000",
          description: "",
          color: "",
          icon: "",
          createdAt,
          updatedAt: createdAt,
        },
      ],
      fields: [
        {
          id: examples.ids.templateFieldVoltage,
          type: "text",
          name: "Voltage",
          textValue: "18 V",
          numberValue: 0,
          booleanValue: false,
          timeValue: null,
        },
      ],
      attachments: [],
      children: [],
      notes: "",
      serialNumber: "",
      modelNumber: "",
      manufacturer: "",
      lifetimeWarranty: false,
      warrantyExpires: "",
      warrantyDetails: "",
      purchaseDate: "",
      purchaseFrom: "",
      purchasePrice: 0,
      soldDate: "",
      soldTo: "",
      soldPrice: 0,
      soldNotes: "",
      syncChildEntityLocations: false,
      totalPrice: 0,
    };
    const createRequests: Array<Record<string, unknown>> = [];
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const method = request.method();
      if (path === "/api/v1/status") return route.fulfill({ json: baseStatus });
      if (path === "/api/v1/users/self") return route.fulfill({ json: { item: { ...user, id: USER_A } } });
      if (path === "/api/v1/users/self/settings") return route.fulfill({ json: { item: { language: "ru" } } });
      if (path === "/api/v1/groups/all") {
        return route.fulfill({
          json: [{ id: COLLECTION_A, name: "Home", role: "owner", commercialStatus: "active", currency: "RUB" }],
        });
      }
      if (path === "/api/v1/groups") {
        return route.fulfill({
          json: { id: COLLECTION_A, name: "Home", currency: "RUB", commercialStatus: "active", role: "owner" },
        });
      }
      if (path === "/api/v1/templates" && method === "GET") {
        return route.fulfill({
          json: [
            {
              id: TEMPLATE_ID,
              name: "Drill template",
              description: "Standard online template",
              createdAt,
              updatedAt: createdAt,
            },
          ],
        });
      }
      if (path === `/api/v1/templates/${TEMPLATE_ID}` && method === "GET") {
        return route.fulfill({ json: templateOut });
      }
      if (path === `/api/v1/templates/${TEMPLATE_ID}/create-item` && method === "POST") {
        createRequests.push(request.postDataJSON() as Record<string, unknown>);
        return route.fulfill({ status: 201, json: createdItem });
      }
      if (path === `/api/v1/entities/${itemId}` && method === "GET") {
        return route.fulfill({ json: createdItem });
      }
      if (path === "/api/v1/entity-types" && method === "GET") {
        return route.fulfill({
          json: [
            {
              id: TYPE_ITEM,
              name: "Item",
              description: "",
              isLocation: false,
              icon: "",
              defaultTemplateId: "",
              defaultTemplate: { id: "", name: "", description: "", createdAt, updatedAt: createdAt },
              createdAt,
              updatedAt: createdAt,
            },
            {
              id: examples.ids.typeLocation,
              name: "Location",
              description: "",
              isLocation: true,
              icon: "",
              defaultTemplateId: "",
              defaultTemplate: { id: "", name: "", description: "", createdAt, updatedAt: createdAt },
              createdAt,
              updatedAt: createdAt,
            },
          ],
        });
      }
      if (path === "/api/v1/tags" && method === "GET") {
        return route.fulfill({
          json: [
            {
              id: TAG,
              name: "Tools",
              parentId: "00000000-0000-0000-0000-000000000000",
              description: "",
              color: "",
              icon: "",
              createdAt,
              updatedAt: createdAt,
              children: [],
            },
          ],
        });
      }
      if (path === "/api/v1/entities" && method === "GET") {
        return route.fulfill({
          json: {
            items: [
              {
                id: LOCATION,
                name: "Attic",
                assetId: "000-001",
                description: "",
                quantity: 1,
                insured: false,
                archived: false,
                createdAt,
                updatedAt: createdAt,
                soldDate: "",
                itemCount: 0,
              },
            ],
            page: 1,
            pageSize: 100,
            total: 1,
            totalPrice: 0,
          },
        });
      }
      if (path === "/api/v1/entities/tree" && method === "GET") {
        return route.fulfill({ json: [{ id: LOCATION, name: "Attic", type: "location", children: [] }] });
      }
      if (method === "GET") return route.fulfill({ json: [] });
      return route.fulfill({ json: {} });
    });
    await prepareSession(page, context, baseURL);
    await page.evaluate(
      ({ preferencesKey, onlineFlagKey, collectionId }) => {
        window.localStorage.setItem(preferencesKey, JSON.stringify({ collectionId, language: "ru" }));
        window.localStorage.setItem(onlineFlagKey, "true");
      },
      { preferencesKey, onlineFlagKey, collectionId: COLLECTION_A }
    );
    await page.goto(`/template/${TEMPLATE_ID}`);
    await expect(page.getByRole("heading", { name: "Drill template" })).toBeVisible();
    await page.getByTestId("template-create-item").click();
    await expect(page.getByTestId("template-create-item-form")).toBeVisible();
    await expect(page.getByTestId("template-item-name").locator("input")).toHaveValue("Cordless drill");
    await page.getByTestId("template-item-name").locator("input").fill("Online drill spare");
    await page.getByTestId("template-create-item-form").locator("input[type=number]").fill("2");
    await page.getByTestId("template-create-item-submit").click();
    await expect.poll(() => createRequests.length).toBe(1);
    expect(createRequests[0]).toMatchObject({
      name: "Online drill spare",
      parentId: LOCATION,
      entityTypeId: TYPE_ITEM,
      tagIds: [TAG],
      quantity: 2,
    });
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}$`));
    await expect(page.getByRole("heading", { name: "Online drill spare" })).toBeVisible();
  });
});
