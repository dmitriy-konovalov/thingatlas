import { expect, test } from "@playwright/test";
import type { BrowserContext, Page } from "@playwright/test";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const DEMO_USERNAME = "demo@example.com";
const DEMO_PASSWORD = "demodemo";
const OFFLINE_KEY = "test:acceptance-online";
const PNG_BYTES = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII=",
  "base64"
);

test.use({ locale: "ru-RU" });

interface Session {
  token: string;
  userId: string;
  collectionId: string;
  collectionName: string;
  currency: string;
}

async function apiJson<T>(
  context: BrowserContext,
  baseURL: string,
  session: Pick<Session, "token" | "collectionId"> | null,
  method: string,
  path: string,
  data?: unknown
): Promise<T> {
  const headers: Record<string, string> = {};
  if (session) {
    headers.Authorization = session.token;
    headers["X-Tenant"] = session.collectionId;
  }
  const response = await context.request.fetch(`${baseURL}${path}`, {
    method,
    headers,
    data,
  });
  const body = await response.text();
  expect(response.ok(), `${method} ${path} -> ${response.status()}: ${body}`).toBe(true);
  return (body ? JSON.parse(body) : null) as T;
}

async function login(context: BrowserContext, baseURL: string): Promise<Session> {
  const loginResponse = await context.request.post(`${baseURL}/api/v1/users/login`, {
    data: {
      username: DEMO_USERNAME,
      password: DEMO_PASSWORD,
      stayLoggedIn: true,
    },
  });
  expect(loginResponse.status(), await loginResponse.text()).toBe(200);
  const auth = (await loginResponse.json()) as { token: string };
  const headers = { Authorization: auth.token };
  const self = (await (await context.request.get(`${baseURL}/api/v1/users/self`, { headers })).json()) as {
    item: { id: string; defaultGroupId: string };
  };
  const group = (await (await context.request.get(`${baseURL}/api/v1/groups`, { headers })).json()) as {
    id: string;
    name: string;
    currency: string;
  };
  return {
    token: auth.token,
    userId: self.item.id,
    collectionId: group.id,
    collectionName: group.name,
    currency: group.currency,
  };
}

async function waitForPreparedCopy(page: Page, collectionId: string): Promise<void> {
  await expect
    .poll(
      async () =>
        page.evaluate(async targetCollectionId => {
          const db = await new Promise<IDBDatabase>((resolve, reject) => {
            const request = indexedDB.open("thingatlas-offline");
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
      { timeout: 30_000 }
    )
    .toBe(true);
}

async function saveCollectionOffline(page: Page, session: Session): Promise<void> {
  await page.goto("/offline", { waitUntil: "domcontentloaded" });
  await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText(session.collectionName, {
    timeout: 15_000,
  });
  const card = page.getByTestId(`offline-collection-${session.collectionId}`);
  await card.getByTestId("offline-save-collection").click({ timeout: 15_000 });
  await waitForPreparedCopy(page, session.collectionId);
  await expect(card.getByTestId("offline-collection-status")).toContainText("Онлайн", { timeout: 30_000 });
}

async function installOfflineSwitch(
  context: BrowserContext,
  page: Page,
  collectionId: string
): Promise<{ setOffline(value: boolean): Promise<void>; setRouteOffline(value: boolean): void }> {
  let offline = false;
  await context.route("**/api/v1/**", async route => {
    if (offline) {
      await route.abort("internetdisconnected");
      return;
    }
    await route.continue();
  });
  await context.addInitScript(key => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    Object.defineProperty(Navigator.prototype, "onLine", {
      configurable: true,
      get() {
        return window.localStorage.getItem(key) !== "false";
      },
    });
  }, OFFLINE_KEY);
  // Collection selection is setup for these scenarios. Starting in the target
  // collection avoids a full reload through the online collection switcher.
  await page.addInitScript(id => {
    const key = "homebox/preferences/location";
    const raw = localStorage.getItem(key);
    const prefs = raw ? JSON.parse(raw) : {};
    localStorage.setItem(key, JSON.stringify({ ...prefs, collectionId: id, language: "ru" }));
  }, collectionId);
  return {
    async setOffline(value: boolean) {
      offline = value;
      await page.evaluate(
        ({ key, offline: next }) => {
          window.localStorage.setItem(key, next ? "false" : "true");
          window.dispatchEvent(new Event(next ? "offline" : "online"));
        },
        { key: OFFLINE_KEY, offline: value }
      );
    },
    setRouteOffline(value: boolean) {
      offline = value;
    },
  };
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

async function snapshot(context: BrowserContext, baseURL: string, session: Session): Promise<OfflineSnapshotV1> {
  return apiJson<OfflineSnapshotV1>(
    context,
    baseURL,
    session,
    "GET",
    `/api/v1/offline/collections/${session.collectionId}/snapshot`
  );
}

test.describe("Offline PWA write acceptance", () => {
  test.use({ serviceWorkers: "block" });

  test("runs type/tag -> template -> item -> photo -> maintenance and bulk conflict against the real backend", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    test.skip(
      browserName === "webkit",
      "Playwright WebKit ephemeral contexts cannot store Blobs in IndexedDB: the local photo upload reports a storage error"
    );
    test.setTimeout(240_000);
    const session = await login(context, baseURL!);
    const suffix = Date.now().toString(36);
    const isolated = await apiJson<{ id: string; name: string; currency: string }>(
      context,
      baseURL!,
      { token: session.token, collectionId: "" },
      "POST",
      "/api/v1/groups",
      { name: `AcceptCollection ${suffix}` }
    );
    session.collectionId = isolated.id;
    session.collectionName = isolated.name;
    session.currency = isolated.currency;
    const types = await apiJson<Array<{ id: string; isLocation: boolean }>>(
      context,
      baseURL!,
      session,
      "GET",
      "/api/v1/entity-types"
    );
    const itemType = types.find(type => !type.isLocation)!;
    const locationType = types.find(type => type.isLocation)!;

    const bulkLocationPrefix = `AcceptBulkLoc ${suffix}`;
    const bulkPrefix = `AcceptBulkItem ${suffix}`;
    const templateLocation = await apiJson<{ id: string }>(context, baseURL!, session, "POST", "/api/v1/entities", {
      name: "Attic",
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    });
    expect(templateLocation.id).toBeTruthy();
    const source = await apiJson<{ id: string }>(context, baseURL!, session, "POST", "/api/v1/entities", {
      name: `${bulkLocationPrefix} source`,
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    });
    const target = await apiJson<{ id: string }>(context, baseURL!, session, "POST", "/api/v1/entities", {
      name: `${bulkLocationPrefix} target`,
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    });
    const other = await apiJson<{ id: string }>(context, baseURL!, session, "POST", "/api/v1/entities", {
      name: `${bulkLocationPrefix} other`,
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    });
    const bulkItems: Array<{ id: string }> = [];
    for (const index of [1, 2]) {
      bulkItems.push(
        await apiJson<{ id: string }>(context, baseURL!, session, "POST", "/api/v1/entities", {
          name: `${bulkPrefix} ${index}`,
          description: "",
          quantity: 1,
          entityTypeId: itemType.id,
          parentId: source.id,
          tagIds: [],
        })
      );
    }

    const legacyOrigin = `https://legacy-acceptance-${suffix}.example`;
    await apiJson(context, baseURL!, session, "PUT", "/api/v1/groups", {
      name: session.collectionName,
      currency: session.currency,
      legacyLabelOrigins: [legacyOrigin],
    });

    const switcher = await installOfflineSwitch(context, page, session.collectionId);
    await saveCollectionOffline(page, session);

    const mutations: string[] = [];
    page.on("request", request => {
      if (request.method() === "GET") return;
      const path = new URL(request.url()).pathname;
      if (path.startsWith("/api/v1/")) {
        mutations.push(`${request.method()} ${path}`);
      }
    });

    await switcher.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    // 1. Create a tag offline.
    const tagName = `AcceptTag ${suffix}`;
    const typeName = `AcceptType ${suffix}`;
    await page.getByRole("link", { name: "Метки", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Метки", exact: true })).toBeVisible({ timeout: 15_000 });
    await page.keyboard.press("Shift+3");
    let dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill(tagName);
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/tag\/[0-9a-f-]+$/u);
    const createdTagId = /\/([0-9a-f-]+)$/u.exec(new URL(page.url()).pathname)![1]!;
    await expect(page.getByRole("heading", { name: tagName })).toBeVisible();

    // 2. Create an entity type offline.
    await page.getByRole("link", { name: "Типы объектов", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Типы объектов", exact: true })).toBeVisible();
    await page.getByRole("main").getByRole("button", { name: "Создать", exact: true }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("textbox").first().fill(typeName);
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page.getByText(typeName, { exact: true })).toBeVisible();
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.getByText(typeName, { exact: true })).toBeVisible();

    // 3. Create a template that uses the new tag and creates a dependent item.
    const templateName = `AcceptTemplate ${suffix}`;
    const templateDefaultName = `AcceptItem ${suffix}`;
    await page.getByRole("link", { name: "Шаблоны", exact: true }).click();
    await page.getByTestId("templates-create-button").first().click();
    const templateForm = page.getByTestId("template-create-form");
    await expect(templateForm).toBeVisible();
    await page.getByTestId("template-create-name").locator("input").fill(templateName);
    await page.getByTestId("template-create-default-name").locator("input").fill(templateDefaultName);
    await page.getByTestId("template-create-location").getByRole("combobox").click();
    await page.getByRole("option", { name: "Attic", exact: true }).click();
    const templateTags = page.getByTestId("template-create-tags").locator("input");
    await templateTags.click();
    await templateTags.fill(tagName);
    const tagOption = page.getByRole("option", { name: tagName, exact: true });
    await expect(tagOption).toBeVisible();
    await tagOption.hover();
    await templateTags.press("Enter");
    await expect(page.getByTestId("template-create-tags").getByText(tagName, { exact: true })).toBeVisible();
    await page.getByTestId("template-create-add-field").click();
    await page.getByTestId("template-create-field-name").locator("input").fill("Питание");
    await page.getByTestId("template-create-field-value").locator("input").fill("18 В");
    await page.getByTestId("template-create-submit").click();
    await expect(templateForm).toHaveCount(0, { timeout: 15_000 });
    await expect(page.getByRole("heading", { name: templateName })).toBeVisible();

    let queue = await readQueue(page);
    const templateOperation = queue.find(operation => operation.type === "template.create")!;
    expect(templateOperation).toBeTruthy();
    const newTemplateId = (templateOperation.localEffect as { template: { id: string } }).template.id;

    // 4. Create an item from the locally created template and local type.
    await page.locator(`a[href="/template/${newTemplateId}"]`).click();
    await expect(page).toHaveURL(new RegExp(`/template/${newTemplateId}$`));
    await page.getByTestId("template-create-item").click();
    const itemForm = page.getByTestId("template-create-item-form");
    await expect(itemForm).toBeVisible();
    await expect(page.getByTestId("template-item-name").locator("input")).toHaveValue(templateDefaultName);
    await expect(itemForm.getByRole("combobox").first()).toContainText("Attic");
    await expect(itemForm.getByRole("button", { name: tagName, exact: true })).toBeVisible();
    const entityTypeSelect = itemForm.locator("button[role='combobox']").last();
    await entityTypeSelect.click();
    await page.getByRole("option", { name: typeName, exact: true }).click();
    await page.getByTestId("template-create-item-submit").click();
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]{36}$/);
    const itemId = new URL(page.url()).pathname.split("/").pop()!;
    await expect(page.getByRole("heading", { name: templateDefaultName })).toBeVisible();
    await expect(page.getByText("Питание")).toBeVisible();
    await expect(page.getByText("18 В")).toBeVisible();

    queue = await readQueue(page);
    const itemOperation = queue.find(operation => operation.type === "entity.createFromTemplate")!;
    expect(itemOperation).toBeTruthy();
    expect(itemOperation.dependsOn).toContain(templateOperation.commandId);

    // 5. Add a photo to the new item offline.
    await page.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    const attachmentsBlock = page.getByTestId("entity-edit-attachments-slot");
    await expect(attachmentsBlock).toBeVisible();
    await attachmentsBlock.locator('input[type="file"]').setInputFiles({
      name: `accept-photo-${suffix}.png`,
      mimeType: "image/png",
      buffer: PNG_BYTES,
    });
    const photoRow = attachmentsBlock
      .locator("li")
      .filter({ hasText: `accept-photo-${suffix}.png` })
      .first();
    await expect(photoRow).toBeVisible();
    await expect(photoRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute("data-phase", "local");

    // 6. Add a maintenance entry to the same item offline.
    const maintenanceName = `AcceptMaintenance ${suffix}`;
    await page.goto(`/item/${itemId}/maintenance`, {
      waitUntil: "domcontentloaded",
    });
    await page.getByRole("button", { name: "Новая запись" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByText("Новая запись")).toBeVisible();
    await dialog.getByLabel("Название записи").fill(maintenanceName);
    await dialog.locator('input[data-test-id="dp-input"]').nth(1).click();
    const todayCell = page.locator(".dp__menu .dp__today").last();
    await expect(todayCell).toBeVisible();
    await todayCell.click();
    const selectDate = page.locator(".dp__menu .dp__action_select");
    if (await selectDate.isVisible().catch(() => false)) {
      await selectDate.click();
    }
    await expect(dialog.locator('input[data-test-id="dp-input"]').nth(1)).not.toHaveValue("");
    await dialog.getByRole("button", { name: "Создать" }).click();
    const maintenanceCard = page.locator("[data-card]").filter({ hasText: maintenanceName });
    await expect(maintenanceCard).toBeVisible();
    await expect(maintenanceCard.getByTestId("maintenance-local-status")).toHaveText("Сохранено на устройстве");

    // 7. Bulk move two confirmed items to the target location while offline.
    await page.evaluate(() => {
      const key = "homebox/preferences/location";
      const raw = localStorage.getItem(key);
      const prefs = raw ? JSON.parse(raw) : {};
      localStorage.setItem(
        key,
        JSON.stringify({
          ...prefs,
          itemDisplayView: "table",
          itemsPerTablePage: 96,
          quickActions: { ...(prefs.quickActions ?? {}), enabled: true },
          tableHeaders: [
            { value: "assetId", enabled: true },
            { value: "name", enabled: true },
            { value: "quantity", enabled: true },
            { value: "location", enabled: true },
          ],
        })
      );
    });
    await page.goto(`/search?q=${encodeURIComponent(bulkPrefix)}`, {
      waitUntil: "domcontentloaded",
    });
    const table = page.getByRole("table");
    await expect(table.getByText(`${bulkPrefix} 1`, { exact: true })).toBeVisible({ timeout: 15_000 });
    await expect(table.getByText(`${bulkPrefix} 2`, { exact: true })).toBeVisible();
    await table.locator("thead").getByRole("checkbox").click({ timeout: 15_000 });
    await expect(page.locator('tbody tr[data-state="selected"]')).toHaveCount(2);
    await page.locator("thead").getByRole("button", { name: "Открыть меню" }).click();
    await page.getByRole("menuitem", { name: "Переместить" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("combobox").click();
    await page
      .getByRole("option", {
        name: `${bulkLocationPrefix} target`,
        exact: true,
      })
      .click();
    await dialog.getByRole("button", { name: "Сохранить" }).click();
    await expect(dialog).toHaveCount(0, { timeout: 30_000 });
    const panel = page.getByTestId("batch-result-summary");
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId("batch-result-waiting")).toContainText("2");

    queue = await readQueue(page);
    const moveOperations = queue.filter(operation => operation.type === "entity.move");
    expect(moveOperations).toHaveLength(2);
    expect(moveOperations[0]!.batchId).toBe(moveOperations[1]!.batchId);
    expect(queue.every(operation => operation.status === "pending")).toBe(true);
    const queuedBeforeReconnect = queue.length;

    // Another online channel moves item 2 before the queue reconnects.
    await apiJson(context, baseURL!, session, "PATCH", `/api/v1/entities/${bulkItems[1]!.id}`, {
      id: bulkItems[1]!.id,
      parentId: other.id,
    });

    // Reconnect: dependent chain commands are sent, and the bulk batch yields
    // one applied move and one explicit placement conflict.
    await switcher.setOffline(false);
    await expect(panel.getByTestId("batch-result-applied")).toContainText("1", {
      timeout: 60_000,
    });
    await expect(panel.getByTestId("batch-result-attention")).toContainText("1");
    await expect
      .poll(
        async () => {
          const operations = await readQueue(page);
          return {
            accepted: operations.filter(operation => operation.status === "accepted").length,
            conflict: operations.filter(operation => operation.status === "conflict").length,
            unresolved: operations.filter(operation => operation.status === "pending" || operation.status === "paused")
              .length,
          };
        },
        { timeout: 90_000 }
      )
      .toEqual({
        accepted: queuedBeforeReconnect - 1,
        conflict: 1,
        unresolved: 0,
      });

    const conflictOperation = (await readQueue(page)).find(operation => operation.status === "conflict")!;
    expect(conflictOperation.type).toBe("entity.move");
    expect(conflictOperation.lastError).toMatchObject({
      code: "precondition_conflict",
      reason: "placement_changed",
    });

    // No ordinary REST mutation replaced the offline command path.
    expect(
      mutations.filter(entry => !entry.startsWith("POST /api/v1/offline/") && !entry.endsWith("/users/self/settings"))
    ).toEqual([]);
    expect(
      mutations.filter(entry => entry.includes("/entities") || entry.includes("/tags") || entry.includes("/templates"))
    ).toEqual([]);

    // Server state is the single authoritative result of the whole chain.
    const serverSnapshot = await snapshot(context, baseURL!, session);
    expect(serverSnapshot.collection.legacyLabelOrigins).toEqual([legacyOrigin]);
    expect(serverSnapshot.write?.contractVersion).toBe(1);
    expect(serverSnapshot.tags.find(tag => tag.id === createdTagId)?.name).toBe(tagName);
    expect(serverSnapshot.entityTypes.find(type => type.name === typeName)).toBeTruthy();
    const serverTemplate = serverSnapshot.templates!.find(template => template.id === newTemplateId);
    expect(serverTemplate).toMatchObject({
      name: templateName,
      defaultName: templateDefaultName,
    });
    expect(serverTemplate?.defaultTagIds).toContain(createdTagId);
    expect(serverTemplate?.fields[0]).toMatchObject({
      name: "Питание",
      textValue: "18 В",
    });

    const serverItem = serverSnapshot.entities.find(entity => entity.id === itemId);
    expect(serverItem).toBeTruthy();
    expect(serverItem!.name).toBe(templateDefaultName);
    expect(serverItem!.entityTypeId).toBe(serverSnapshot.entityTypes.find(type => type.name === typeName)!.id);
    expect(serverItem!.tagIds).toContain(createdTagId);
    expect(serverItem!.parentId).toBeTruthy();
    expect(serverItem!.fields[0]).toMatchObject({
      name: "Питание",
      textValue: "18 В",
    });
    const photo = serverItem!.attachments.find(
      entry => entry.kind === "original" && entry.title === `accept-photo-${suffix}.png`
    );
    expect(photo).toBeTruthy();
    expect(photo!.mimeType).toBe("image/png");
    expect(
      serverSnapshot.maintenanceEntries?.some(entry => entry.entityId === itemId && entry.name === maintenanceName)
    ).toBe(true);

    const photoResponse = await context.request.get(`${baseURL}/api/v1/entities/${itemId}/attachments/${photo!.id}`, {
      headers: {
        Authorization: session.token,
        "X-Tenant": session.collectionId,
      },
    });
    expect(photoResponse.ok(), await photoResponse.text()).toBe(true);
    expect(Buffer.from(await photoResponse.body())).toEqual(PNG_BYTES);

    expect(serverSnapshot.entities.find(entity => entity.id === bulkItems[0]!.id)?.parentId).toBe(target.id);
    expect(serverSnapshot.entities.find(entity => entity.id === bulkItems[1]!.id)?.parentId).toBe(other.id);
    expect(serverSnapshot.entities.filter(entity => entity.name === `${bulkPrefix} 1`)).toHaveLength(1);
  });
  test("switching to another user purges the previous user's queued work without sending it", async ({
    page,
    context,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const sessionA = await login(context, baseURL!);
    const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
    const isolated = await apiJson<{ id: string; name: string; currency: string }>(
      context,
      baseURL!,
      { token: sessionA.token, collectionId: "" },
      "POST",
      "/api/v1/groups",
      { name: `AcceptSwitch ${suffix}` }
    );
    sessionA.collectionId = isolated.id;
    sessionA.collectionName = isolated.name;
    sessionA.currency = isolated.currency;
    const types = await apiJson<Array<{ id: string; isLocation: boolean }>>(
      context,
      baseURL!,
      sessionA,
      "GET",
      "/api/v1/entity-types"
    );
    const itemType = types.find(type => !type.isLocation)!;
    const locationType = types.find(type => type.isLocation)!;
    const location = await apiJson<{ id: string }>(context, baseURL!, sessionA, "POST", "/api/v1/entities", {
      name: `Switch location ${suffix}`,
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    });
    const originalName = `Switch item ${suffix}`;
    const item = await apiJson<{ id: string }>(context, baseURL!, sessionA, "POST", "/api/v1/entities", {
      name: originalName,
      description: "",
      quantity: 1,
      entityTypeId: itemType.id,
      parentId: location.id,
      tagIds: [],
    });

    const switcher = await installOfflineSwitch(context, page, sessionA.collectionId);
    await saveCollectionOffline(page, sessionA);

    await switcher.setOffline(true);
    await page.goto(`/item/${item.id}/edit`, { waitUntil: "domcontentloaded" });
    const nameInput = page.getByRole("textbox", { name: /Название/ }).first();
    await expect(nameInput).toHaveValue(originalName);
    await nameInput.fill(`${originalName} offline`);
    await page.getByTestId("item-save-details").click();
    await expect(page).toHaveURL(new RegExp(`/item/${item.id}$`));
    await expect(page.getByTestId("item-write-status")).toContainText("Сохранено на устройстве");
    expect(await readQueue(page)).toHaveLength(1);

    // Replace the browser session with another user while the old tab is gone.
    await page.close();
    const emailB = `switch-${suffix}@example.com`;
    const passwordB = "Switch-Pass-123!";
    const register = await context.request.post(`${baseURL}/api/v1/users/register`, {
      data: { email: emailB, password: passwordB, name: "Switch User", token: "" },
    });
    expect(register.ok(), await register.text()).toBe(true);
    const loginB = await context.request.post(`${baseURL}/api/v1/users/login`, {
      data: { username: emailB, password: passwordB, stayLoggedIn: true },
    });
    expect(loginB.ok(), await loginB.text()).toBe(true);
    const selfB = await apiJson<{ item: { email: string } }>(context, baseURL!, null, "GET", "/api/v1/users/self");
    expect(selfB.item.email).toBe(emailB);

    switcher.setRouteOffline(false);
    const switched = await context.newPage();
    const previousCollectionCommands: string[] = [];
    switched.on("request", request => {
      const path = new URL(request.url()).pathname;
      if (request.method() === "POST" && path === `/api/v1/offline/collections/${sessionA.collectionId}/commands`) {
        previousCollectionCommands.push(path);
      }
    });
    await switched.addInitScript(key => {
      window.localStorage.setItem(key, "true");
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    }, OFFLINE_KEY);
    await switched.goto("/home", { waitUntil: "domcontentloaded" });
    await expect(switched.getByTestId("logout-button")).toBeVisible();

    await expect
      .poll(
        () =>
          switched.evaluate(() => {
            const raw = localStorage.getItem("homebox/offline/session");
            return raw ? (JSON.parse(raw) as { user?: { email?: string } }).user?.email : null;
          }),
        { timeout: 15_000, message: "The browser adopts the new authenticated identity" }
      )
      .toBe(emailB);
    await expect
      .poll(
        () =>
          switched.evaluate(async () => {
            const db = await new Promise<IDBDatabase>((resolve, reject) => {
              const request = indexedDB.open("thingatlas-offline");
              request.onsuccess = () => resolve(request.result);
              request.onerror = () => reject(request.error);
            });
            try {
              const stores = ["copies", "queue", "overlays", "confirmedResults", "outgoingFiles"];
              const transaction = db.transaction(stores, "readonly");
              const counts = await Promise.all(
                stores.map(
                  store =>
                    new Promise<number>((resolve, reject) => {
                      const request = transaction.objectStore(store).count();
                      request.onsuccess = () => resolve(request.result);
                      request.onerror = () => reject(request.error);
                    })
                )
              );
              return Object.fromEntries(stores.map((store, index) => [store, counts[index]]));
            } finally {
              db.close();
            }
          }),
        { timeout: 15_000, message: "The previous user's offline state has been purged" }
      )
      .toEqual({ copies: 0, queue: 0, overlays: 0, confirmedResults: 0, outgoingFiles: 0 });

    await switched.goto("/offline", { waitUntil: "domcontentloaded" });
    await expect(switched.getByTestId(`offline-collection-${sessionA.collectionId}`)).toHaveCount(0);
    const verifyResponse = await fetch(`${baseURL}/api/v1/entities/${item.id}`, {
      headers: { Authorization: sessionA.token, "X-Tenant": sessionA.collectionId },
    });
    const verifyBody = await verifyResponse.text();
    expect(verifyResponse.ok, verifyBody).toBe(true);
    const serverItem = JSON.parse(verifyBody) as { name: string };
    expect(serverItem.name).toBe(originalName);
    expect(previousCollectionCommands).toEqual([]);
  });
});
