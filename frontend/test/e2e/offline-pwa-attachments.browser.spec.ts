import { expect, test } from "@playwright/test";
import type { BrowserContext, Page, Route } from "@playwright/test";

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

const DEMO_USERNAME = "demo@example.com";
const DEMO_PASSWORD = "demodemo";
const PNG_BYTES = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII=",
  "base64"
);

test.use({ locale: "ru-RU" });

function uniqueName(prefix: string): string {
  return `${prefix} ${Date.now().toString(36)} ${Math.random().toString(36).slice(2, 6)}`;
}

async function loginByApi(context: BrowserContext, baseURL: string): Promise<void> {
  const response = await context.request.post(`${baseURL}/api/v1/users/login`, {
    data: { username: DEMO_USERNAME, password: DEMO_PASSWORD, stayLoggedIn: true },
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

async function collectionContext(page: Page): Promise<{ user: UserSummary; collectionId: string }> {
  return page.evaluate(async () => {
    const userResponse = await fetch("/api/v1/users/self");
    const user = ((await userResponse.json()) as { item: UserSummary }).item;
    const groups = (await (await fetch("/api/v1/groups/all")).json()) as Array<{ id: string }>;
    const collection = groups.find(group => group.id === user.defaultGroupId) ?? groups[0];
    if (!collection) {
      throw new Error("No collection available for the demo user");
    }
    return { user, collectionId: collection.id };
  });
}

async function createItem(baseURL: string, context: BrowserContext): Promise<{ itemId: string; locationId: string }> {
  const types = (await (await context.request.get(`${baseURL}/api/v1/entity-types`)).json()) as Array<{
    id: string;
    isLocation: boolean;
  }>;
  const locationType = types.find(type => type.isLocation)!;
  const itemType = types.find(type => !type.isLocation)!;
  const locationResponse = await context.request.post(`${baseURL}/api/v1/entities`, {
    data: {
      name: uniqueName("Место вложений"),
      description: "",
      quantity: 1,
      entityTypeId: locationType.id,
      tagIds: [],
    },
  });
  expect(locationResponse.status(), await locationResponse.text()).toBe(201);
  const location = (await locationResponse.json()) as { id: string };
  const itemResponse = await context.request.post(`${baseURL}/api/v1/entities`, {
    data: {
      name: uniqueName("Предмет вложений"),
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
  return { itemId: item.id, locationId: location.id };
}

function rowByTitle(page: Page, title: string) {
  return page.getByTestId("entity-edit-attachments-slot").locator("li").filter({ hasText: title }).first();
}

test.describe("Offline PWA local attachments", () => {
  test.use({ serviceWorkers: "allow" });

  test("edits, previews and sends local attachments offline with cold-start preview and a lost response retry", async ({
    page,
    context,
    baseURL,
  }, testInfo) => {
    test.skip(
      testInfo.project.name === "webkit",
      "Playwright WebKit cannot reload a service-worker shell while offline"
    );
    test.setTimeout(180_000);

    await loginByApi(context, baseURL!);
    await context.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);

    const { user, collectionId } = await collectionContext(page);
    expect(user.id).toBeTruthy();
    const { itemId } = await createItem(baseURL!, context);
    await saveCollectionOffline(page, collectionId);

    await page.goto("/home");
    await expect(page.getByTestId("offline-status")).toContainText("Онлайн");
    await context.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    await page.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}/edit$`));
    const attachmentsBlock = page.getByTestId("entity-edit-attachments-slot");
    const fileInput = attachmentsBlock.locator('input[type="file"]');

    // Add a document locally and preview its bytes without a network.
    await fileInput.setInputFiles({
      name: "offline-note.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("offline document body"),
    });
    const documentRow = rowByTitle(page, "offline-note.txt");
    await expect(documentRow).toBeVisible();
    await expect(documentRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute(
      "data-phase",
      "local"
    );
    await expect(documentRow.locator('[data-testid^="attachment-write-status-"]')).toContainText(
      "Сохранено на устройстве"
    );
    await documentRow.locator('[data-testid^="attachment-preview-"]').click();
    const filePreview = page.getByTestId("offline-file-preview");
    await expect(filePreview).toBeVisible();
    await expect(filePreview.getByTestId("offline-file-preview-text")).toHaveText("offline document body");
    await filePreview.getByTestId("offline-file-preview-close").click();
    await expect(filePreview).toHaveCount(0);

    // Add two photos; the first becomes primary and the second can be chosen explicitly.
    await fileInput.setInputFiles({ name: "first.png", mimeType: "image/png", buffer: PNG_BYTES });
    const firstPhotoRow = rowByTitle(page, "first.png");
    await expect(firstPhotoRow).toBeVisible();
    await expect(firstPhotoRow).toHaveAttribute("data-testid", /attachment-row-/);
    await fileInput.setInputFiles({ name: "second.png", mimeType: "image/png", buffer: PNG_BYTES });
    const secondPhotoRow = rowByTitle(page, "second.png");
    await expect(secondPhotoRow).toBeVisible();
    await secondPhotoRow.locator('[data-testid^="attachment-set-primary-"]').click();
    await expect(secondPhotoRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute(
      "data-phase",
      "local"
    );

    // Edit metadata locally.
    await documentRow.locator('[data-testid^="attachment-edit-"]').click();
    const editDialog = page.getByRole("dialog");
    await expect(editDialog).toBeVisible();
    const editTitleInput = editDialog.getByLabel("Название вложения");
    await editTitleInput.fill("Инструкция");
    // A background local-view refresh can briefly remount the attachment list on
    // slow browsers; refill if the input was replaced before asserting the value.
    if ((await editTitleInput.inputValue()) !== "Инструкция") {
      await editTitleInput.fill("Инструкция");
    }
    await expect(editTitleInput).toHaveValue("Инструкция");
    await editDialog.getByRole("button", { name: "Обновить" }).click();
    await expect(editDialog).toHaveCount(0, { timeout: 15_000 });
    const renamedDocumentRow = rowByTitle(page, "Инструкция");
    await expect(renamedDocumentRow).toBeVisible();

    // Add an external link: metadata only, no file bytes.
    await page.getByTestId("entity-add-external-link").click();
    await page.getByTestId("entity-external-link-url").fill("https://example.com/manual");
    await page.getByTestId("entity-external-link-title").fill("Руководство");
    await page.getByTestId("entity-external-link-submit").click();
    const linkRow = rowByTitle(page, "Руководство");
    await expect(linkRow).toBeVisible();
    await expect(linkRow.locator('a[href="https://example.com/manual"]')).toBeVisible();

    // Add and delete an unsent local file: it disappears without a server command.
    await fileInput.setInputFiles({
      name: "temporary.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("temporary"),
    });
    const temporaryRow = rowByTitle(page, "temporary.txt");
    await expect(temporaryRow).toBeVisible();
    await temporaryRow.locator('[data-testid^="attachment-delete-"]').click();
    await page.getByRole("button", { name: "Подтвердить" }).click();
    await expect(temporaryRow).toHaveCount(0);

    // Cold restart without a network: photo, document and link metadata are visible and open.
    await page.close();
    const restarted = await context.newPage();
    await restarted.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await restarted.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    await expect(restarted.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(restarted.getByTestId("offline-status")).toContainText("Офлайн");
    await expect(restarted.getByTestId("offline-photo-thumbnail").first()).toBeVisible();
    await expect(restarted.getByTestId("offline-photo-thumbnail").first()).toHaveAttribute("src", /^blob:/);
    const restartedLink = restarted.locator('a[href="https://example.com/manual"]').first();
    await expect(restartedLink).toBeVisible();
    await expect(restartedLink).toContainText("Руководство");
    const restartedDocRow = restarted.getByRole("listitem").filter({ hasText: "Инструкция" }).first();
    await expect(restartedDocRow).toBeVisible();
    await restartedDocRow.locator('[data-testid^="attachment-open-"]').click();
    const restartedPreview = restarted.getByTestId("offline-file-preview");
    await expect(restartedPreview).toBeVisible();
    await expect(restartedPreview.getByTestId("offline-file-preview-text")).toHaveText("offline document body");
    await restartedPreview.getByTestId("offline-file-preview-close").click();

    // Open the editor while still offline so the retry action can be observed
    // immediately after reconnecting without racing a navigation.
    await restarted.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    await expect(restarted).toHaveURL(new RegExp(`/item/${itemId}/edit$`));
    const editBlock = restarted.getByTestId("entity-edit-attachments-slot");
    await expect(editBlock).toBeVisible();
    await expect(editBlock.getByTestId("entity-add-external-link")).toBeVisible();
    await expect(restarted.getByTestId("offline-status")).toContainText("Офлайн");

    // Reconnect: accept the first multipart upload on the server but return a
    // transient refusal with a long Retry-After to the client, so the lost
    // response stays visibly paused until the explicit retry action is used.
    let droppedUpload = false;
    let allowUploads = false;
    const documentCommandIds: string[] = [];
    await restarted.route(`**/api/v1/offline/collections/${collectionId}/attachments`, async (route: Route) => {
      const request = route.request();
      if (request.method() !== "POST") {
        await route.continue();
        return;
      }
      const body = request.postDataBuffer()?.toString("utf8") ?? "";
      if (!body.includes('"title":"offline-note.txt"')) {
        await route.continue();
        return;
      }
      const match = /"commandId":"([^"]+)"/.exec(body);
      if (match?.[1]) {
        documentCommandIds.push(match[1]);
      }
      if (!droppedUpload) {
        droppedUpload = true;
        const serverResponse = await route.fetch();
        expect(serverResponse.ok(), await serverResponse.text()).toBe(true);
        await route.fulfill({
          status: 503,
          json: { error: "collection writes are closed", code: "write_paused" },
          headers: { "Cache-Control": "no-store", "Retry-After": "60" },
        });
        return;
      }
      if (!allowUploads) {
        await route.fulfill({
          status: 503,
          json: { error: "collection writes are closed", code: "write_paused" },
          headers: { "Cache-Control": "no-store", "Retry-After": "60" },
        });
        return;
      }
      await route.continue();
    });

    await context.setOffline(false);
    await restarted.evaluate(() => window.dispatchEvent(new Event("online")));
    await expect.poll(() => droppedUpload, { timeout: 30_000 }).toBe(true);

    // The failed upload is shown explicitly as paused with a retry action.
    const pausedDocumentRow = editBlock.locator("li").filter({ hasText: "Инструкция" }).first();
    const retryButton = pausedDocumentRow.locator('[data-testid^="attachment-retry-"]');
    await expect(retryButton).toBeVisible({ timeout: 30_000 });
    await expect(pausedDocumentRow.locator('[data-phase="paused"]')).toContainText("Пауза");
    allowUploads = true;
    await retryButton.click();

    await expect
      .poll(
        async () => {
          const response = await context.request.get(`${baseURL}/api/v1/entities/${itemId}`);
          if (!response.ok()) return null;
          const item = (await response.json()) as {
            attachments?: Array<{ title: string; type: string; primary: boolean; mimeType: string; path: string }>;
          };
          return item.attachments ?? [];
        },
        { timeout: 60_000 }
      )
      .toEqual(
        expect.arrayContaining([
          expect.objectContaining({ title: "Инструкция", type: "attachment", mimeType: "text/plain" }),
          expect.objectContaining({ title: "first.png", type: "photo" }),
          expect.objectContaining({ title: "second.png", type: "photo", primary: true }),
          expect.objectContaining({ title: "Руководство", type: "attachment", mimeType: "link/url" }),
        ])
      );

    const serverItem = (await (await context.request.get(`${baseURL}/api/v1/entities/${itemId}`)).json()) as {
      attachments: Array<{ id: string; title: string; type: string; primary: boolean; mimeType: string }>;
    };
    expect(serverItem.attachments).toHaveLength(4);
    expect(serverItem.attachments.filter(entry => entry.title === "Инструкция")).toHaveLength(1);
    expect(serverItem.attachments.filter(entry => entry.title === "Руководство")).toHaveLength(1);
    expect(serverItem.attachments.filter(entry => entry.type === "photo")).toHaveLength(2);
    expect(serverItem.attachments.find(entry => entry.title === "temporary.txt")).toBeUndefined();
    expect(documentCommandIds.length).toBeGreaterThanOrEqual(2);
    expect(new Set(documentCommandIds).size).toBe(1);

    // The accepted attachment stays viewable locally after a fresh snapshot/restart.
    const documentAttachment = serverItem.attachments.find(entry => entry.title === "Инструкция")!;
    await expect
      .poll(
        async () => {
          const response = await context.request.get(
            `${baseURL}/api/v1/entities/${itemId}/attachments/${documentAttachment.id}`
          );
          if (!response.ok()) return "";
          return response.text();
        },
        { timeout: 30_000 }
      )
      .toBe("offline document body");

    // Final local queue is accepted and local preview still works.
    await restarted.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    const acceptedDocRow = restarted.getByRole("listitem").filter({ hasText: "Инструкция" }).first();
    await acceptedDocRow.locator('[data-testid^="attachment-open-"]').click();
    const acceptedPreview = restarted.getByTestId("offline-file-preview");
    await expect(acceptedPreview).toBeVisible();
    await expect(acceptedPreview.getByTestId("offline-file-preview-text")).toHaveText("offline document body");
  });

  test("creates an item with a photo offline and uploads the photo after the item is confirmed", async ({
    page,
    context,
    baseURL,
  }, testInfo) => {
    test.skip(
      testInfo.project.name === "webkit",
      "Playwright WebKit cannot reload a service-worker shell while offline"
    );
    test.setTimeout(120_000);
    await loginByApi(context, baseURL!);
    await context.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);
    const { collectionId } = await collectionContext(page);
    await saveCollectionOffline(page, collectionId);

    await page.goto("/home");
    await expect(page.getByTestId("offline-status")).toContainText("Онлайн");
    await context.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    const name = uniqueName("Предмет с фото");
    await page.keyboard.press("Shift+Digit1");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await dialog.locator("#photo-uploader").setInputFiles({
      name: "local-photo.png",
      mimeType: "image/png",
      buffer: PNG_BYTES,
    });
    await expect(dialog.locator('img[src^="data:image/png"]')).toBeVisible();
    await dialog.getByTestId("entity-create-local-file-input").setInputFiles({
      name: "create-document.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("create document body"),
    });
    await expect(dialog.locator('[data-testid^="entity-create-pending-file-"]')).toContainText("create-document.txt");
    await dialog.getByTestId("entity-create-add-link").click();
    await dialog.getByTestId("entity-create-link-url").fill("https://example.com/create-link");
    await dialog.getByTestId("entity-create-link-title").fill("Ссылка при создании");
    await dialog.getByTestId("entity-create-link-submit").click();
    await expect(dialog.locator('[data-testid^="entity-create-pending-link-"]')).toContainText("Ссылка при создании");
    await dialog.getByRole("combobox", { name: "Место хранения" }).click();
    await page.getByRole("option").first().click();
    await dialog.getByRole("textbox").first().fill(name);
    await dialog.getByRole("button", { name: "Создать", exact: true }).click();
    await expect(page).toHaveURL(/\/item\/[0-9a-f-]+$/);
    const itemId = new URL(page.url()).pathname.split("/").pop()!;
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
    await expect(page.getByTestId("offline-photo-thumbnail").first()).toBeVisible();
    await expect(page.getByTestId("offline-photo-thumbnail").first()).toHaveAttribute("src", /^blob:/);

    await page.close();
    const restarted = await context.newPage();
    await restarted.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await restarted.goto(`/item/${itemId}`, { waitUntil: "domcontentloaded" });
    await expect(restarted.getByRole("heading", { name, level: 1 })).toBeVisible();
    await expect(restarted.getByTestId("offline-photo-thumbnail").first()).toBeVisible();
    const createdDocRow = restarted.getByRole("listitem").filter({ hasText: "create-document.txt" }).first();
    await expect(createdDocRow).toBeVisible();
    await createdDocRow.locator('[data-testid^="attachment-open-"]').click();
    const createdDocPreview = restarted.getByTestId("offline-file-preview");
    await expect(createdDocPreview).toBeVisible();
    await expect(createdDocPreview.getByTestId("offline-file-preview-text")).toHaveText("create document body");
    await createdDocPreview.getByTestId("offline-file-preview-close").click();
    await expect(restarted.locator('a[href="https://example.com/create-link"]').first()).toBeVisible();

    await context.setOffline(false);
    await restarted.evaluate(() => window.dispatchEvent(new Event("online")));
    await expect
      .poll(
        async () => {
          const response = await context.request.get(`${baseURL}/api/v1/entities/${itemId}`);
          if (!response.ok()) return null;
          const item = (await response.json()) as {
            attachments?: Array<{ id: string; title: string; type: string; mimeType: string }>;
          };
          return item.attachments ?? [];
        },
        { timeout: 60_000 }
      )
      .toEqual(
        expect.arrayContaining([
          expect.objectContaining({ title: "local-photo.png", type: "photo" }),
          expect.objectContaining({ title: "create-document.txt", type: "attachment", mimeType: "text/plain" }),
          expect.objectContaining({
            title: "Ссылка при создании",
            type: "attachment",
            mimeType: "link/url",
            path: "https://example.com/create-link",
          }),
        ])
      );
    const serverItem = (await (await context.request.get(`${baseURL}/api/v1/entities/${itemId}`)).json()) as {
      attachments: Array<{ id: string; title: string }>;
    };
    expect(serverItem.attachments).toHaveLength(3);
    const photoResponse = await context.request.get(
      `${baseURL}/api/v1/entities/${itemId}/attachments/${serverItem.attachments.find(a => a.title === "local-photo.png")!.id}`
    );
    expect(photoResponse.ok(), await photoResponse.text()).toBe(true);
    expect(Buffer.from(await photoResponse.body()).equals(PNG_BYTES)).toBe(true);
  });

  test("shows a rejected upload explicitly and keeps the local file until the user discards it", async ({
    page,
    context,
    baseURL,
  }, testInfo) => {
    test.skip(
      testInfo.project.name === "webkit",
      "Playwright WebKit cannot reload a service-worker shell while offline"
    );
    test.setTimeout(120_000);
    await loginByApi(context, baseURL!);
    await context.addInitScript(() => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
    });
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);
    const { collectionId } = await collectionContext(page);
    const { itemId } = await createItem(baseURL!, context);
    await saveCollectionOffline(page, collectionId);

    await page.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    await context.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");
    const attachmentsBlock = page.getByTestId("entity-edit-attachments-slot");
    await attachmentsBlock.locator('input[type="file"]').setInputFiles({
      name: "rejected.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("too big for this deployment"),
    });
    const rejectedRow = rowByTitle(page, "rejected.txt");
    await expect(rejectedRow).toBeVisible();
    await expect(rejectedRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute(
      "data-phase",
      "local"
    );

    await page.route(`**/api/v1/offline/collections/${collectionId}/attachments`, async (route: Route) => {
      if (route.request().method() !== "POST") {
        await route.continue();
        return;
      }
      await route.fulfill({
        status: 413,
        json: { error: "uploaded file exceeds the size limit", code: "invalid_request" },
        headers: { "Cache-Control": "no-store" },
      });
    });
    await context.setOffline(false);
    await page.evaluate(() => window.dispatchEvent(new Event("online")));

    await expect(rejectedRow.locator('[data-testid^="attachment-write-status-"]')).toHaveAttribute(
      "data-phase",
      "conflict",
      { timeout: 30_000 }
    );
    const rejectedStatus = rejectedRow.locator('[data-testid^="attachment-write-status-"]');
    await expect(rejectedStatus).toContainText("Конфликт");
    await expect(rejectedStatus).toContainText("больше допустимого размера");
    await expect(rejectedRow.locator('[data-testid^="attachment-preview-"]')).toBeEnabled();

    const serverItem = (await (await context.request.get(`${baseURL}/api/v1/entities/${itemId}`)).json()) as {
      attachments?: Array<{ title: string }>;
    };
    expect((serverItem.attachments ?? []).some(entry => entry.title === "rejected.txt")).toBe(false);

    await rejectedRow.locator('[data-testid^="attachment-delete-"]').click();
    await page.getByRole("button", { name: "Подтвердить" }).click();
    await expect(rejectedRow).toHaveCount(0);
  });

  test("shows a local storage failure explicitly and keeps no local attachment", async ({
    page,
    context,
    baseURL,
  }, testInfo) => {
    test.setTimeout(90_000);
    await loginByApi(context, baseURL!);
    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await waitForServiceWorker(page);
    const { collectionId } = await collectionContext(page);
    const { itemId } = await createItem(baseURL!, context);
    await saveCollectionOffline(page, collectionId);

    await page.goto(`/item/${itemId}/edit`, { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(new RegExp(`/item/${itemId}/edit$`));
    const attachmentsBlock = page.getByTestId("entity-edit-attachments-slot");
    const fileInput = attachmentsBlock.locator('input[type="file"]');
    // Wait for the lazy route chunk, offline mode state and prepared form to hydrate
    // before selecting a file or cutting the network. Under parallel CI load the
    // attachments block can mount before localWriteMode is ready; WebKit can also
    // abort a still-loading module import and show the SPA 500 screen.
    await expect(page.getByTestId("item-save-details")).toBeVisible();
    await expect(attachmentsBlock).toBeVisible();
    await expect(attachmentsBlock.getByTestId("entity-add-external-link")).toBeVisible();
    await expect(attachmentsBlock).toContainText(
      "Изменения вложений сохраняются на устройстве и отправляются автоматически."
    );
    await expect(fileInput).toBeAttached();
    if (testInfo.project.name !== "webkit") {
      // WebKit under Playwright cannot read a selected file after the context
      // goes offline (NotReadableError); the prepared online path queues the
      // same local save and exercises the quota failure identically.
      await context.setOffline(true);
      await expect(page.getByTestId("offline-status")).toContainText("Офлайн");
    }
    await page.evaluate(() => {
      const originalAdd = IDBObjectStore.prototype.add;
      IDBObjectStore.prototype.add = function (this: IDBObjectStore, ...args: Parameters<typeof originalAdd>) {
        if (this.name === "outgoingFiles") {
          throw new DOMException("storage is full", "QuotaExceededError");
        }
        return originalAdd.apply(this, args);
      } as typeof originalAdd;
    });

    await fileInput.setInputFiles({
      name: "quota.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("cannot save"),
    });
    const status = page.getByTestId("entity-attachments-write-status");
    await expect(status).toHaveAttribute("data-phase", "error", { timeout: 15_000 });
    await expect(status).toContainText("Не удалось сохранить");
    await expect(status).toContainText("не хватает места");
    await expect(rowByTitle(page, "quota.txt")).toHaveCount(0);
  });
});
