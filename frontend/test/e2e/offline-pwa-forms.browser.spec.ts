import { expect, test } from "@playwright/test";
import type { BrowserContext, Page } from "@playwright/test";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

interface UserSummary {
  id: string;
  name: string;
  email: string;
  defaultGroupId: string;
  groupIds: string[];
  isSuperuser: boolean;
  oidcIssuer: string;
  oidcSubject: string;
}

interface CollectionContext {
  user: UserSummary;
  collectionId: string;
}

const DEMO_USERNAME = "demo@example.com";
const DEMO_PASSWORD = "demodemo";
const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

test.use({ locale: "ru-RU" });

function uniqueName(prefix: string): string {
  return `${prefix} ${Date.now().toString(36)} ${Math.random().toString(36).slice(2, 6)}`;
}

async function loginByApi(context: BrowserContext, baseURL: string): Promise<void> {
  const response = await context.request.post(`${baseURL}/api/v1/users/login`, {
    data: {
      username: DEMO_USERNAME,
      password: DEMO_PASSWORD,
      stayLoggedIn: true,
    },
  });
  expect(response.status(), await response.text()).toBe(200);
}

async function waitForServiceWorker(page: Page): Promise<void> {
  await expect
    .poll(
      async () =>
        page.evaluate(async () => {
          const registration = await navigator.serviceWorker.getRegistration();
          return registration?.active?.state ?? "";
        }),
      { timeout: 20_000 }
    )
    .toBe("activated");
}

async function waitForPreparedCopy(page: Page, collectionId: string): Promise<void> {
  await expect
    .poll(
      async () =>
        page.evaluate(async targetCollectionId => {
          const db = await new Promise<IDBDatabase>((resolve, reject) => {
            const request = indexedDB.open("thingatlas-offline");
            request.onupgradeneeded = () => {
              const database = request.result;
              for (const store of ["principals", "versions", "copies", "files", "staging"]) {
                if (!database.objectStoreNames.contains(store)) {
                  database.createObjectStore(store);
                }
              }
            };
            request.onsuccess = () => resolve(request.result);
            request.onerror = () => reject(request.error);
          });
          try {
            return await new Promise<boolean>(resolve => {
              const tx = db.transaction("copies", "readonly");
              const request = tx.objectStore("copies").getAll();
              request.onsuccess = () => {
                const copies = request.result as Array<{
                  collectionId?: string;
                  visibility?: string;
                  snapshot?: { write?: { contractVersion?: number } };
                }>;
                const copy = copies.find(entry => entry.collectionId === targetCollectionId);
                resolve(Boolean(copy?.visibility === "visible" && copy.snapshot?.write?.contractVersion === 1));
              };
              request.onerror = () => resolve(false);
            });
          } finally {
            db.close();
          }
        }, collectionId),
      { timeout: 20_000 }
    )
    .toBe(true);
}

async function saveCollectionOffline(page: Page, collectionId: string): Promise<void> {
  await page.goto("/offline");
  const card = page.getByTestId(`offline-collection-${collectionId}`);
  await expect(card).toBeVisible();
  const saveButton = card.getByTestId("offline-save-collection");
  if ((await saveButton.count()) > 0) {
    await saveButton.click();
  }
  await waitForPreparedCopy(page, collectionId);
}

async function collectionContext(page: Page): Promise<CollectionContext> {
  return page.evaluate(async () => {
    const userResponse = await fetch("/api/v1/users/self");
    const user = ((await userResponse.json()) as { item: UserSummary }).item;
    const groups = (await (await fetch("/api/v1/groups/all")).json()) as Array<{
      id: string;
    }>;
    const collection = groups.find(group => group.id === user.defaultGroupId) ?? groups[0];
    if (!collection) {
      throw new Error("No collection available for the demo user");
    }
    return { user, collectionId: collection.id };
  });
}

async function createLocationOffline(page: Page, name: string): Promise<string> {
  await page.keyboard.press("Shift+Digit2");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("textbox").first().fill(name);
  await dialog.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(page).toHaveURL(/\/location\/[0-9a-f-]+$/);
  const locationId = new URL(page.url()).pathname.split("/").pop()!;
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  const status = page.getByTestId("location-write-status");
  await expect(status).toHaveAttribute("data-phase", "local");
  await expect(status).toContainText("Сохранено на устройстве");
  return locationId;
}

async function createItemOffline(page: Page, name: string): Promise<string> {
  await page.keyboard.press("Shift+Digit1");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("textbox").first().fill(name);
  await dialog.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(page).toHaveURL(/\/item\/[0-9a-f-]+$/);
  const itemId = new URL(page.url()).pathname.split("/").pop()!;
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  const status = page.getByTestId("item-write-status");
  await expect(status).toHaveAttribute("data-phase", "local");
  await expect(status).toContainText("Сохранено на устройстве");
  return itemId;
}

function trackMutations(page: Page, mutations: string[]): void {
  page.on("request", request => {
    const method = request.method();
    if (method === "GET" || method === "HEAD" || method === "OPTIONS") {
      return;
    }
    const path = new URL(request.url()).pathname;
    if (path.startsWith("/api/v1/")) {
      mutations.push(`${method} ${path}`);
    }
  });
}

async function seedCopy(
  page: Page,
  options: {
    collectionId: string;
    user: UserSummary;
    snapshot: OfflineSnapshotV1;
    visibility?: "visible" | "hidden";
    hiddenReason?: string | null;
  }
): Promise<void> {
  const instanceId = new URL(page.url()).origin;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      collectionId,
      principalId,
      snapshot,
      visibility,
      hiddenReason,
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
            database.createObjectStore("versions", {
              keyPath: ["instanceId", "principalId", "collectionId"],
            });
          }
          if (!database.objectStoreNames.contains("copies")) {
            database.createObjectStore("copies", {
              keyPath: ["instanceId", "principalId", "collectionId"],
            });
          }
          if (!database.objectStoreNames.contains("files")) {
            database.createObjectStore("files", {
              keyPath: ["instanceId", "principalId", "collectionId", "fileId"],
            });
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
      try {
        await new Promise<void>((resolve, reject) => {
          const tx = db.transaction(["principals", "copies"], "readwrite");
          tx.objectStore("principals").put({
            instanceId,
            principalId,
            generation: 1,
          });
          tx.objectStore("copies").put({
            instanceId,
            principalId,
            collectionId,
            schemaVersion: 1,
            snapshot,
            snapshotVersion: snapshot.snapshotVersion,
            capturedAt: snapshot.capturedAt,
            visibility,
            hiddenReason,
            selection: { originalTypes: [], originalIds: [] },
            lastConfirmedAt: "2026-12-21T12:00:00Z",
            updatedAt: "2026-12-21T12:00:00Z",
          });
          tx.oncomplete = () => resolve();
          tx.onerror = () => reject(tx.error);
          tx.onabort = () => reject(tx.error);
        });
      } finally {
        db.close();
      }
      localStorage.setItem(preferencesKey, JSON.stringify({ collectionId, language: "ru" }));
      localStorage.setItem(sessionCacheKey, JSON.stringify({ instanceId, user }));
    },
    {
      databaseName: "thingatlas-offline",
      instanceId,
      collectionId: options.collectionId,
      principalId: options.user.id,
      snapshot: options.snapshot,
      visibility: options.visibility ?? "visible",
      hiddenReason: options.hiddenReason ?? null,
      preferencesKey,
      sessionCacheKey,
      user: options.user,
    }
  );
}

async function setCopyVisibility(
  page: Page,
  collectionId: string,
  principalId: string,
  visibility: "visible" | "hidden",
  hiddenReason: string | null
): Promise<void> {
  await page.evaluate(
    async ({ collectionId, principalId, visibility, hiddenReason }) => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open("thingatlas-offline");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      try {
        await new Promise<void>((resolve, reject) => {
          const tx = db.transaction("copies", "readwrite");
          const store = tx.objectStore("copies");
          const request = store.getAll();
          request.onsuccess = () => {
            for (const copy of request.result as Array<Record<string, unknown>>) {
              if (copy.collectionId === collectionId && copy.principalId === principalId) {
                store.put({
                  ...copy,
                  visibility,
                  hiddenReason,
                  updatedAt: new Date().toISOString(),
                });
              }
            }
          };
          tx.oncomplete = () => resolve();
          tx.onerror = () => reject(tx.error);
          tx.onabort = () => reject(tx.error);
        });
      } finally {
        db.close();
      }
    },
    { collectionId, principalId, visibility, hiddenReason }
  );
}

function stripWriteBasis(snapshot: OfflineSnapshotV1): OfflineSnapshotV1 {
  const stripped = structuredClone(snapshot) as OfflineSnapshotV1 & {
    write?: unknown;
  };
  delete stripped.write;
  delete stripped.templates;
  delete stripped.maintenanceEntries;
  for (const tag of stripped.tags) {
    delete (tag as { version?: string }).version;
  }
  for (const type of stripped.entityTypes) {
    delete (type as { version?: string }).version;
  }
  for (const entity of stripped.entities) {
    delete (entity as { version?: string }).version;
    for (const attachment of entity.attachments) {
      delete (attachment as { version?: string }).version;
    }
  }
  return stripped;
}

test.describe("Offline PWA item and location forms", () => {
  test.use({ serviceWorkers: "allow" });

  test("creates and edits a location and item offline, survives restart and syncs once on reconnect", async ({
    page,
    context,
    baseURL,
  }, testInfo) => {
    test.skip(
      testInfo.project.name === "webkit",
      "Playwright WebKit cannot reload a service-worker shell while offline"
    );
    test.setTimeout(180_000);

    const mutations: string[] = [];
    trackMutations(page, mutations);
    const commandEnvelopes: Array<Record<string, unknown>> = [];
    let droppedItemCreateResponse = false;

    await loginByApi(context, baseURL!);
    await context.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);

    const { collectionId } = await collectionContext(page);
    await saveCollectionOffline(page, collectionId);

    const locationName = uniqueName("Офлайн место");
    const itemName = uniqueName("Офлайн предмет");
    const editedItemName = `${itemName} изменён`;
    const editedItemDescription = "Описание после офлайн-правки";
    const editedLocationNotes = "Заметка офлайн-места";

    await page.goto("/home");
    await expect(page.getByTestId("offline-status")).toContainText("Онлайн");

    await context.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    const locationId = await createLocationOffline(page, locationName);

    // The location editor opens by a direct URL offline and saves locally.
    await page.goto(`/location/${locationId}/edit`, {
      waitUntil: "domcontentloaded",
    });
    await expect(page).toHaveURL(new RegExp(`/location/${locationId}/edit$`));
    await expect(page.getByTestId("location-save")).toBeVisible();
    await expect(page.getByTestId("offline-placement-notice")).toHaveCount(0);
    await expect(page.getByTestId("location-parent-field").getByRole("combobox")).toBeEnabled();
    await expect(page.getByTestId("location-entity-type-field").getByRole("combobox")).toBeEnabled();
    await page.locator("textarea").nth(1).fill(editedLocationNotes);
    await page.getByTestId("location-save").click();
    await expect(page).toHaveURL(new RegExp(`/location/${locationId}$`));
    await expect(page.getByTestId("location-write-status")).toHaveAttribute("data-phase", "local");

    const itemId = await createItemOffline(page, itemName);
    await expect(page.getByTestId("item-write-status")).toContainText("Сохранено на устройстве");
    await expect(page.getByText("Инвентарный номер ожидает назначения")).toBeVisible();

    // The locally created item is immediately available in local search and tree.
    await page.locator('input[type="search"]').fill(itemName);
    await page.locator('input[type="search"]').press("Enter");
    await expect(page).toHaveURL(/\/search/);
    await expect(page.getByText(itemName).first()).toBeVisible();

    await page.goto("/locations", { waitUntil: "domcontentloaded" });
    const locationRow = page.locator('[role="treeitem"]').filter({ hasText: locationName }).first();
    await expect(locationRow).toBeVisible();
    await locationRow.click({ position: { x: 10, y: 10 } });
    await expect(page.getByText(itemName).first()).toBeVisible();

    // The item editor opens by direct URL offline and saves addressed edits locally.
    await page.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}/edit$`));
    await expect(page.getByTestId("item-save-details")).toBeVisible();
    await expect(page.getByTestId("offline-placement-notice")).toHaveCount(0);
    await expect(page.getByTestId("item-location-field").getByRole("combobox")).toBeEnabled();
    await expect(page.getByTestId("item-parent-field").getByRole("combobox")).toBeEnabled();
    await expect(page.getByTestId("item-entity-type-field").getByRole("combobox")).toBeEnabled();
    await expect(page.getByTestId("item-sync-field").getByRole("switch")).toBeEnabled();
    await page
      .getByRole("textbox", { name: /Название/ })
      .first()
      .fill(editedItemName);
    await page.locator("textarea").first().fill(editedItemDescription);
    await page.getByTestId("item-save-details").click();
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}$`));
    await expect(page.getByRole("heading", { name: editedItemName, level: 1 })).toBeVisible();
    await expect(page.getByTestId("item-write-status")).toHaveAttribute("data-phase", "local");

    expect(mutations.filter(entry => /\/api\/v1\/entities(\/|$)/.test(entry))).toEqual([]);
    expect(mutations.filter(entry => entry.includes("/attachments"))).toEqual([]);

    // Restart the application (new page, same browser profile/IndexedDB).
    await page.close();
    const restarted = await context.newPage();
    trackMutations(restarted, mutations);

    await restarted.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    await expect(restarted.getByRole("heading", { name: editedItemName, level: 1 })).toBeVisible();
    await expect(restarted.getByTestId("item-write-status")).toContainText("Сохранено на устройстве");

    // Drop the response of the first item.create after the server commits it.
    await restarted.route(`**/api/v1/offline/collections/${collectionId}/commands`, async route => {
      const request = route.request();
      if (request.method() === "POST") {
        const envelope = request.postDataJSON() as Record<string, unknown> & {
          type?: string;
          payload?: Record<string, unknown>;
        };
        commandEnvelopes.push(envelope);
        if (!droppedItemCreateResponse && envelope.type === "entity.create" && envelope.payload?.name === itemName) {
          droppedItemCreateResponse = true;
          const serverResponse = await route.fetch();
          expect(serverResponse.ok(), await serverResponse.text()).toBe(true);
          await route.abort("failed");
          return;
        }
      }
      await route.continue();
    });

    await context.setOffline(false);
    await restarted.evaluate(() => window.dispatchEvent(new Event("online")));

    const status = restarted.getByTestId("item-write-status");
    await expect(status).toHaveAttribute("data-phase", "accepted", {
      timeout: 60_000,
    });
    await expect(status).toContainText("Принято сервером");

    expect(droppedItemCreateResponse).toBe(true);
    const createEnvelope = commandEnvelopes.find(
      envelope =>
        envelope.type === "entity.create" &&
        (envelope.payload as Record<string, unknown> | undefined)?.name === itemName
    );
    expect(createEnvelope).toBeTruthy();
    expect(createEnvelope?.collectionId).toBe(collectionId);
    expect((createEnvelope?.payload as Record<string, unknown>).entityId).toBe(itemId);
    expect((createEnvelope?.payload as Record<string, unknown>).entityTypeId).toBeTruthy();
    expect((createEnvelope?.payload as Record<string, unknown>).quantity).toBe(1);
    expect((createEnvelope?.payload as Record<string, unknown>).name).toBe(itemName);
    expect(createEnvelope?.preconditions).toMatchObject({
      entityIdAbsent: true,
    });

    const updateEnvelope = commandEnvelopes.find(
      envelope => envelope.type === "entity.update" && (envelope.payload as Record<string, unknown>).entityId === itemId
    );
    expect(updateEnvelope).toBeTruthy();
    const updatePayload = updateEnvelope?.payload as {
      scalars?: { set?: Record<string, unknown>; expected?: Record<string, unknown> };
    };
    expect(Object.keys(updatePayload.scalars?.set ?? {}).sort()).toEqual(["description", "name"]);
    expect(updatePayload.scalars?.set).toEqual({
      name: editedItemName,
      description: editedItemDescription,
    });
    expect(updatePayload.scalars?.expected).toEqual({
      name: itemName,
      description: "",
    });

    const locationUpdateEnvelope = commandEnvelopes.find(
      envelope =>
        envelope.type === "entity.update" && (envelope.payload as Record<string, unknown>).entityId === locationId
    );
    expect(locationUpdateEnvelope).toBeTruthy();
    expect(
      (
        locationUpdateEnvelope?.payload as {
          scalars?: { set?: Record<string, unknown> };
        }
      ).scalars?.set
    ).toEqual({ notes: editedLocationNotes });

    // No direct REST write replaced the queued command path for a prepared copy.
    expect(mutations.filter(entry => /\/api\/v1\/entities(\/|$)/.test(entry))).toEqual([]);
    expect(
      mutations.filter(
        entry => !entry.startsWith("POST /api/v1/offline/") && !entry.endsWith("/api/v1/users/self/settings")
      )
    ).toEqual([]);
    expect(mutations.some(entry => entry.startsWith("POST /api/v1/offline/collections/"))).toBe(true);

    // The server has exactly one item with the edited card and a confirmed asset ID.
    const listResponse = await context.request.get(
      `${baseURL}/api/v1/entities?q=${encodeURIComponent(editedItemName)}&pageSize=100`
    );
    expect(listResponse.ok(), await listResponse.text()).toBe(true);
    const list = (await listResponse.json()) as {
      items: Array<{ id: string; name: string; assetId: string }>;
    };
    const matches = list.items.filter(item => item.name === editedItemName);
    expect(matches).toHaveLength(1);
    expect(matches[0]!.id).toBe(itemId);

    const itemResponse = await context.request.get(`${baseURL}/api/v1/entities/${itemId}`);
    expect(itemResponse.ok(), await itemResponse.text()).toBe(true);
    const serverItem = (await itemResponse.json()) as {
      name: string;
      description: string;
      assetId: string;
      parent?: { id: string } | null;
    };
    expect(serverItem.name).toBe(editedItemName);
    expect(serverItem.description).toBe(editedItemDescription);
    expect(serverItem.parent?.id).toBe(locationId);
    expect(serverItem.assetId).not.toBe("");
    expect(serverItem.assetId).not.toBe("000-000");

    const locationResponse = await context.request.get(`${baseURL}/api/v1/entities/${locationId}`);
    expect(locationResponse.ok(), await locationResponse.text()).toBe(true);
    const serverLocation = (await locationResponse.json()) as {
      name: string;
      notes: string;
    };
    expect(serverLocation.name).toBe(locationName);
    expect(serverLocation.notes).toBe(editedLocationNotes);

    // The confirmed inventory number appears on the open card after acceptance.
    await expect(restarted.getByText(serverItem.assetId, { exact: true }).first()).toBeVisible({ timeout: 20_000 });
    await expect(restarted.getByText("Инвентарный номер ожидает назначения")).toHaveCount(0);

    // The queue is durable and complete: a fresh snapshot carries the accepted state.
    const snapshotResponse = await context.request.get(
      `${baseURL}/api/v1/offline/collections/${collectionId}/snapshot`
    );
    expect(snapshotResponse.ok(), await snapshotResponse.text()).toBe(true);
    const snapshot = (await snapshotResponse.json()) as OfflineSnapshotV1;
    expect(snapshot.entities.filter(entity => entity.id === itemId)).toHaveLength(1);
    expect(snapshot.entities.find(entity => entity.id === itemId)?.assetId).toBe(serverItem.assetId);
  });

  test("shows a distinct local-save error and applies no local change when storage fails", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    await loginByApi(context, baseURL!);
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);
    const { user, collectionId } = await collectionContext(page);

    const types = (await (await context.request.get(`${baseURL}/api/v1/entity-types`)).json()) as Array<{
      id: string;
      isLocation: boolean;
    }>;
    const locationType = types.find(type => type.isLocation)!;
    const itemType = types.find(type => !type.isLocation)!;
    const locationResponse = await context.request.post(`${baseURL}/api/v1/entities`, {
      data: {
        name: uniqueName("Место ошибки"),
        description: "",
        quantity: 1,
        entityTypeId: locationType.id,
        tagIds: [],
      },
    });
    expect(locationResponse.status(), await locationResponse.text()).toBe(201);
    const location = (await locationResponse.json()) as { id: string };
    const originalName = uniqueName("Предмет ошибки");
    const itemResponse = await context.request.post(`${baseURL}/api/v1/entities`, {
      data: {
        name: originalName,
        description: "",
        quantity: 1,
        entityTypeId: itemType.id,
        parentId: location.id,
        locationId: null,
        tagIds: [],
      },
    });
    expect(itemResponse.status(), await itemResponse.text()).toBe(201);
    const item = (await itemResponse.json()) as { id: string };

    await saveCollectionOffline(page, collectionId);
    expect(user.id).toBeTruthy();

    // Exercise the local write with the saved copy, without a background
    // snapshot refresh racing the edit. Keep the static shell reachable in WebKit.
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => false });
    });
    await page.goto(`/item/${item.id}/edit`, { waitUntil: "domcontentloaded" });
    const editUrl = new RegExp(`/item/${item.id}/edit$`);
    await expect(page).toHaveURL(editUrl);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн", { timeout: 15_000 });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue(originalName, { timeout: 15_000 });
    const saveDetails = page.getByTestId("item-save-details");
    await expect(saveDetails).toBeEnabled();
    await page.evaluate(() => {
      const originalAdd = IDBObjectStore.prototype.add;
      IDBObjectStore.prototype.add = function (this: IDBObjectStore, ...args: Parameters<typeof originalAdd>) {
        if (this.name === "queue") {
          throw new DOMException("storage is full", "QuotaExceededError");
        }
        return originalAdd.apply(this, args);
      } as typeof originalAdd;
    });

    const changedName = `${originalName} не сохранено`;
    await nameInput.fill(changedName);
    await expect(nameInput).toHaveValue(changedName);
    await saveDetails.click();

    const status = page.getByTestId("item-edit-write-status");
    await expect(status).toHaveAttribute("data-phase", "error");
    await expect(status).toContainText("Не удалось сохранить");
    await expect(status).toContainText("не хватает места");
    await expect(page).toHaveURL(editUrl);

    const saved = (await (await context.request.get(`${baseURL}/api/v1/entities/${item.id}`)).json()) as {
      name: string;
    };
    expect(saved.name).toBe(originalName);
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(nameInput).toHaveValue(originalName, { timeout: 15_000 });
  });

  test("old and hidden copies stay read-only while the ordinary online form works", async ({
    context,
    baseURL,
  }, testInfo) => {
    test.skip(
      testInfo.project.name === "webkit",
      "Playwright WebKit cannot reload a service-worker shell while offline"
    );
    test.setTimeout(120_000);
    await loginByApi(context, baseURL!);
    const setupPage = await context.newPage();
    await setupPage.goto("/home");
    await expect(setupPage.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(setupPage);
    const { user, collectionId } = await collectionContext(setupPage);

    const types = (await (await context.request.get(`${baseURL}/api/v1/entity-types`)).json()) as Array<{
      id: string;
      isLocation: boolean;
    }>;
    const locationType = types.find(type => type.isLocation);
    const itemType = types.find(type => !type.isLocation);
    expect(locationType).toBeTruthy();
    expect(itemType).toBeTruthy();

    const locationName = uniqueName("Онлайн место");
    const createLocation = await context.request.post(`${baseURL}/api/v1/entities`, {
      data: {
        name: locationName,
        description: "",
        quantity: 1,
        entityTypeId: locationType!.id,
        tagIds: [],
      },
    });
    expect(createLocation.status(), await createLocation.text()).toBe(201);
    const location = (await createLocation.json()) as { id: string };

    const itemName = uniqueName("Онлайн предмет");
    const createItem = await context.request.post(`${baseURL}/api/v1/entities`, {
      data: {
        name: itemName,
        description: "",
        quantity: 1,
        entityTypeId: itemType!.id,
        parentId: location.id,
        locationId: null,
        tagIds: [],
      },
    });
    expect(createItem.status(), await createItem.text()).toBe(201);
    const item = (await createItem.json()) as { id: string };

    const snapshotResponse = await context.request.get(
      `${baseURL}/api/v1/offline/collections/${collectionId}/snapshot`
    );
    expect(snapshotResponse.ok(), await snapshotResponse.text()).toBe(true);
    const readOnlySnapshot = stripWriteBasis((await snapshotResponse.json()) as OfflineSnapshotV1);

    await seedCopy(setupPage, {
      collectionId,
      user,
      snapshot: readOnlySnapshot,
      visibility: "visible",
    });
    await context.setOffline(true);

    // An old read-only copy cannot open the edit form offline.
    await setupPage.goto(`/item/${item.id}/edit`, {
      waitUntil: "domcontentloaded",
    });
    await expect(setupPage).not.toHaveURL(new RegExp(`/item/${item.id}/edit$`));
    await expect(setupPage.getByRole("button", { name: "Сохранить" })).toHaveCount(0);

    // A hidden copy cannot open the edit form either.
    await setCopyVisibility(setupPage, collectionId, user.id, "hidden", "collection_suspended");
    await setupPage.goto(`/item/${item.id}/edit`, {
      waitUntil: "domcontentloaded",
    });
    await expect(setupPage).not.toHaveURL(new RegExp(`/item/${item.id}/edit$`));
    await expect(setupPage.getByRole("button", { name: "Сохранить" })).toHaveCount(0);
    await setupPage.close();

    // A fresh online browser context without an offline copy keeps the normal REST form.
    const onlineContext = await context.browser()!.newContext({ baseURL: baseURL!, locale: "ru-RU" });
    try {
      await loginByApi(onlineContext, baseURL!);
      const onlinePage = await onlineContext.newPage();
      await onlinePage.goto(`/item/${item.id}/edit`);
      await expect(onlinePage).toHaveURL(new RegExp(`/item/${item.id}/edit$`));
      const onlineMutations: string[] = [];
      onlinePage.on("request", request => {
        if (request.method() !== "GET") {
          onlineMutations.push(`${request.method()} ${new URL(request.url()).pathname}`);
        }
      });
      const onlineName = `${itemName} онлайн`;
      await onlinePage
        .getByRole("textbox", { name: /Название/ })
        .first()
        .fill(onlineName);
      await onlinePage.getByTestId("item-save-details").click();
      await expect(onlinePage).toHaveURL(new RegExp(`/item/${item.id}$`));
      await expect(onlinePage.getByRole("heading", { name: onlineName, level: 1 })).toBeVisible();
      expect(onlineMutations).toContain(`PUT /api/v1/entities/${item.id}`);
      expect(onlineMutations.some(entry => entry.includes("/api/v1/offline/"))).toBe(false);

      const savedResponse = await onlineContext.request.get(`${baseURL}/api/v1/entities/${item.id}`);
      expect(savedResponse.ok(), await savedResponse.text()).toBe(true);
      const saved = (await savedResponse.json()) as { name: string };
      expect(saved.name).toBe(onlineName);
    } finally {
      await onlineContext.close();
    }
  });
});
