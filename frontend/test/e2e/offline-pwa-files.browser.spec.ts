import { readFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import type { Locator, Page, Route } from "@playwright/test";
import { COLLECTION_A, ENTITY_ID, ORIGINAL_ID, THUMBNAIL_ID, USER_A, makeSnapshot } from "../support/offline-fixtures";
import type { OfflineSnapshotV1 } from "../../lib/offline/types";

const MANUAL_ID = "99999999-9999-4999-8999-999999999901";
const UNPREPARED_ID = "99999999-9999-4999-8999-999999999902";
const EXTERNAL_ID = "99999999-9999-4999-8999-999999999903";
const NO_THUMB_PHOTO_ID = "99999999-9999-4999-8999-999999999904";
const OFFLINE_NOTE_ID = "99999999-9999-4999-8999-999999999905";

const preferencesKey = "homebox/preferences/location";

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

const collection = {
  id: COLLECTION_A,
  name: "Home",
  currency: "RUB",
  commercialStatus: "active",
  role: "owner",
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

const entityType = {
  id: "type-item",
  name: "Item",
  description: "",
  icon: "mdi:package-variant",
  isLocation: false,
  createdAt: "2026-12-10T00:00:00Z",
  updatedAt: "2026-12-10T00:00:00Z",
  defaultTemplateId: "template-item",
  defaultTemplate: { id: "template-item", name: "Item", fields: [] },
};

const timestamps = { createdAt: "2026-12-10T00:00:00Z", updatedAt: "2026-12-10T00:00:00Z" };

function buildSnapshot(): OfflineSnapshotV1 {
  const snapshot = makeSnapshot(COLLECTION_A, "snap_offline_files_v1", {
    name: "Home",
    entityName: "Дрель",
    entityId: ENTITY_ID,
    originalId: ORIGINAL_ID,
    thumbnailId: THUMBNAIL_ID,
  });
  snapshot.entities[0]!.attachments[0]!.title = "фото.jpg";
  snapshot.entities[0]!.attachments.push(
    {
      id: MANUAL_ID,
      kind: "original",
      type: "manual",
      primary: false,
      title: "инструкция.pdf",
      mimeType: "application/pdf",
      sizeBytes: 16,
      externalLink: false,
      url: null,
    },
    {
      id: UNPREPARED_ID,
      kind: "original",
      type: "attachment",
      primary: false,
      title: "чек.txt",
      mimeType: "text/plain",
      sizeBytes: 9,
      externalLink: false,
      url: null,
    },
    {
      id: EXTERNAL_ID,
      kind: "original",
      type: "attachment",
      primary: false,
      title: "Внешняя ссылка",
      mimeType: "link/url",
      sizeBytes: 0,
      externalLink: true,
      url: "https://example.com/manual",
    },
    {
      id: NO_THUMB_PHOTO_ID,
      kind: "original",
      type: "photo",
      primary: false,
      title: "фонарь.jpg",
      mimeType: "image/jpeg",
      sizeBytes: 13,
      externalLink: false,
      url: null,
    },
    {
      id: OFFLINE_NOTE_ID,
      kind: "original",
      type: "attachment",
      primary: false,
      title: "offline-note.txt",
      mimeType: "text/plain",
      sizeBytes: 33,
      externalLink: false,
      url: null,
    }
  );
  return snapshot;
}

function buildOnlineEntity() {
  return {
    id: ENTITY_ID,
    name: "Дрель",
    description: "18 V",
    quantity: 1,
    insured: false,
    archived: false,
    assetId: "000-001",
    manufacturer: "",
    modelNumber: "",
    notes: "",
    purchaseDate: "",
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: "",
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: false,
    warrantyDetails: "",
    warrantyExpires: "",
    serialNumber: "",
    createdAt: timestamps.createdAt,
    updatedAt: timestamps.updatedAt,
    syncChildEntityLocations: false,
    entityType,
    fields: [],
    tags: [],
    children: [],
    itemCount: 0,
    totalPrice: 0,
    parent: null,
    location: null,
    attachments: [
      {
        id: ORIGINAL_ID,
        title: "фото.jpg",
        type: "photo",
        primary: true,
        mimeType: "image/jpeg",
        path: "",
        ...timestamps,
        thumbnail: {
          id: THUMBNAIL_ID,
          type: "thumbnail",
          title: "",
          primary: false,
          mimeType: "image/jpeg",
          path: "",
          ...timestamps,
        },
      },
      {
        id: MANUAL_ID,
        title: "инструкция.pdf",
        type: "manual",
        primary: false,
        mimeType: "application/pdf",
        path: "",
        ...timestamps,
      },
      {
        id: UNPREPARED_ID,
        title: "чек.txt",
        type: "attachment",
        primary: false,
        mimeType: "text/plain",
        path: "",
        ...timestamps,
      },
      {
        id: EXTERNAL_ID,
        title: "Внешняя ссылка",
        type: "attachment",
        primary: false,
        mimeType: "link/url",
        path: "https://example.com/manual",
        ...timestamps,
      },
      {
        id: NO_THUMB_PHOTO_ID,
        title: "фонарь.jpg",
        type: "photo",
        primary: false,
        mimeType: "image/jpeg",
        path: "",
        ...timestamps,
      },
      {
        id: OFFLINE_NOTE_ID,
        title: "offline-note.txt",
        type: "attachment",
        primary: false,
        mimeType: "text/plain",
        path: "",
        ...timestamps,
      },
    ],
  };
}

const fileBodies: Record<string, { body: string; contentType: string }> = {
  [THUMBNAIL_ID]: { body: "thumbnail-bytes", contentType: "image/jpeg" },
  [ORIGINAL_ID]: { body: "photo-original-bytes", contentType: "image/jpeg" },
  [MANUAL_ID]: { body: "%PDF-1.4 manual", contentType: "application/pdf" },
  [UNPREPARED_ID]: { body: "check txt", contentType: "text/plain" },
  [NO_THUMB_PHOTO_ID]: { body: "lantern-bytes", contentType: "image/jpeg" },
  [OFFLINE_NOTE_ID]: { body: "offline note saved without network", contentType: "text/plain" },
};

async function mockFilesApp(page: Page, snapshot = buildSnapshot()) {
  const snapshotRequests: string[] = [];
  const fileRequests: string[] = [];
  const allRequests: string[] = [];
  let offline = false;

  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    allRequests.push(`${method} ${path}`);

    if (offline) {
      await route.abort("internetdisconnected");
      return;
    }

    if (path === `/api/v1/offline/collections/${COLLECTION_A}/snapshot`) {
      snapshotRequests.push(path);
      await route.fulfill({ json: snapshot, headers: { "Cache-Control": "no-store" } });
      return;
    }
    if (path.startsWith(`/api/v1/offline/collections/${COLLECTION_A}/files/`)) {
      const fileId = path.split("/").pop() ?? "";
      fileRequests.push(fileId);
      const file = fileBodies[fileId];
      if (!file) {
        await route.fulfill({
          status: 404,
          json: { error: "file is unavailable", code: "file_unavailable" },
        });
        return;
      }
      await route.fulfill({
        status: 200,
        headers: {
          "Content-Type": file.contentType,
          "Content-Length": String(new TextEncoder().encode(file.body).byteLength),
          "Cache-Control": "no-store",
        },
        body: file.body,
      });
      return;
    }
    if (path === "/api/v1/status") {
      await route.fulfill({ json: status });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "ru" } } });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: [collection] });
      return;
    }
    if (path === "/api/v1/groups") {
      await route.fulfill({ json: collection });
      return;
    }
    if (path === "/api/v1/entity-types") {
      await route.fulfill({ json: [entityType] });
      return;
    }
    if (path === "/api/v1/tags") {
      await route.fulfill({ json: [] });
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
      await route.fulfill({ json: buildOnlineEntity() });
      return;
    }
    if (path === "/api/v1/entities") {
      await route.fulfill({ json: { items: [], total: 0 } });
      return;
    }
    await route.fulfill({ json: [] });
  });

  return {
    snapshotRequests,
    fileRequests,
    allRequests,
    setOffline(value: boolean) {
      offline = value;
    },
  };
}

async function signIn(page: Page, baseURL: string | undefined) {
  await page.addInitScript(
    ({ key, collectionId }) => {
      window.localStorage.setItem(key, JSON.stringify({ collectionId, language: "ru" }));
    },
    { key: preferencesKey, collectionId: COLLECTION_A }
  );
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function seedCopyThroughSettings(page: Page, api: Awaited<ReturnType<typeof mockFilesApp>>) {
  await page.goto("/offline");
  const card = page.getByTestId(`offline-collection-${COLLECTION_A}`);
  await expect(card).toBeVisible({ timeout: 15_000 });
  await card.getByTestId("offline-save-collection").click();
  await expect(card.getByTestId("offline-collection-status")).toContainText("Онлайн");
  await expect.poll(() => api.fileRequests).toEqual([THUMBNAIL_ID]);
  await expect(card.getByTestId("offline-readiness")).toContainText("Данные готовы");
  await expect(card.getByTestId("offline-files-readiness")).toContainText("Файлы готовы");
  return card;
}

async function openFilesPage(page: Page, card: Locator) {
  await card.getByTestId("offline-open-files").click();
  await expect(page).toHaveURL(/\/offline\/files\?collection=/);
  await expect(page.getByTestId("offline-files-overview")).toBeVisible();
}

test.describe("Offline PWA collection files and settings", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });
  test.skip(
    ({ browserName }) => browserName === "webkit",
    "Playwright WebKit ephemeral contexts cannot store Blobs in IndexedDB; a persistent WebKit context stores them"
  );

  test("shows data and file readiness, downloads thumbnails by default and applies type and individual selection", async ({
    page,
    baseURL,
  }) => {
    await signIn(page, baseURL);
    const api = await mockFilesApp(page);
    const card = await seedCopyThroughSettings(page, api);
    const snapshot = buildSnapshot();
    expect(snapshot.collectionId).toBe(COLLECTION_A);

    // The overview keeps the file list off the collection card.
    await expect(card.getByTestId(`offline-file-row-${ORIGINAL_ID}`)).toHaveCount(0);
    await expect(card.getByTestId("offline-open-files")).toBeVisible();
    await openFilesPage(page, card);
    await expect(page.getByTestId("offline-files-count")).toContainText("Показано");

    // Default: only the available thumbnail is fetched, never an original,
    // external link or a photo without a thumbnail.
    expect(api.fileRequests).toEqual([THUMBNAIL_ID]);
    expect(api.fileRequests).not.toContain(EXTERNAL_ID);
    await expect(page.getByTestId(`offline-file-row-${ORIGINAL_ID}`)).toContainText("Не загружен");
    await expect(page.getByTestId(`offline-file-row-${EXTERNAL_ID}`)).toContainText("Внешняя ссылка");
    await expect(page.getByTestId(`offline-file-row-${NO_THUMB_PHOTO_ID}`)).toContainText("без миниатюры");

    // Selecting the photo type downloads originals of that type only.
    await page.getByTestId(`offline-type-${COLLECTION_A}-photo`).click();
    await expect
      .poll(() => [...api.fileRequests].sort())
      .toEqual([ORIGINAL_ID, THUMBNAIL_ID, NO_THUMB_PHOTO_ID].sort());
    await expect(page.getByTestId(`offline-file-row-${ORIGINAL_ID}`)).toContainText("Сохранён");
    await expect(page.getByTestId(`offline-file-row-${NO_THUMB_PHOTO_ID}`)).toContainText("Сохранён");

    // Selecting the manual type downloads the manual PDF.
    await page.getByTestId(`offline-type-${COLLECTION_A}-manual`).click();
    await expect.poll(() => api.fileRequests).toContain(MANUAL_ID);
    await expect(page.getByTestId(`offline-file-row-${MANUAL_ID}`)).toContainText("Сохранён");

    // Opening a saved file uses the in-app preview instead of a delayed popup,
    // which standalone iOS PWAs block.
    await page.getByTestId(`offline-file-open-${MANUAL_ID}`).click();
    const settingsPreview = page.getByTestId("offline-file-preview");
    await expect(settingsPreview).toBeVisible();
    await expect(settingsPreview).toContainText("инструкция.pdf");
    const previewDownloadPromise = page.waitForEvent("download");
    await settingsPreview.getByTestId("offline-file-preview-download").click();
    const previewDownload = await previewDownloadPromise;
    expect(previewDownload.suggestedFilename()).toBe("инструкция.pdf");
    await expect(settingsPreview).toBeVisible();
    await page.getByTestId("offline-file-preview-close").click();
    await expect(settingsPreview).toHaveCount(0);

    // Marking the manual individually keeps it when the type is disabled.
    await page.getByTestId(`offline-file-individual-${MANUAL_ID}`).click();
    await page.getByTestId(`offline-type-${COLLECTION_A}-manual`).click();
    await page.getByTestId(`offline-type-${COLLECTION_A}-photo`).click();
    await expect(page.getByTestId(`offline-file-row-${MANUAL_ID}`)).toContainText("Сохранён");
    await expect(page.getByTestId(`offline-file-row-${ORIGINAL_ID}`)).toContainText("Не загружен");
    await expect(page.getByTestId(`offline-file-row-${NO_THUMB_PHOTO_ID}`)).toContainText("Не загружен");
    await page.getByTestId("offline-files-back").click();
    await expect(page).toHaveURL(/\/offline$/);
    await expect(card.getByTestId("offline-files-readiness")).toContainText("Файлы готовы");
    expect(api.fileRequests).not.toContain(EXTERNAL_ID);

    // Removing the offline copy deletes its rows and blobs from IndexedDB.
    await card.getByTestId("offline-remove-collection").click();
    await expect(card.getByTestId("offline-save-collection")).toBeVisible();
    const remaining = await page.evaluate(async () => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open("thingatlas-offline");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      const list = await new Promise<unknown[]>((resolve, reject) => {
        const tx = db.transaction(["copies", "files"], "readonly");
        const copies = tx.objectStore("copies").getAll();
        const files = tx.objectStore("files").getAll();
        tx.oncomplete = () => resolve([...copies.result, ...files.result]);
        tx.onerror = () => reject(tx.error);
      });
      db.close();
      return list.length;
    });
    expect(remaining).toBe(0);
  });

  test("opens the saved photo and downloads a prepared file from the local copy without a network, marking unprepared files", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(page, baseURL);
    const api = await mockFilesApp(page);
    const card = await seedCopyThroughSettings(page, api);
    await openFilesPage(page, card);

    // Prepare only the manual individually; the photo original stays unprepared.
    await page.getByTestId(`offline-file-individual-${MANUAL_ID}`).click();
    await expect.poll(() => api.fileRequests).toContain(MANUAL_ID);
    await expect(page.getByTestId(`offline-file-row-${MANUAL_ID}`)).toContainText("Сохранён");
    await page.getByTestId(`offline-file-individual-${OFFLINE_NOTE_ID}`).click();
    await expect.poll(() => api.fileRequests).toContain(OFFLINE_NOTE_ID);
    await expect(page.getByTestId(`offline-file-row-${OFFLINE_NOTE_ID}`)).toContainText("Сохранён");

    await page.goto(`/item/${ENTITY_ID}`);
    await expect(page.getByTestId("entity-header")).toContainText("Дрель", { timeout: 15_000 });
    // The item page loads its breadcrumb and child list after the header renders.
    await page.waitForLoadState("networkidle");

    const requestsBeforeOffline = api.allRequests.length;
    api.setOffline(true);
    await context.setOffline(true);
    await page.evaluate(() => window.dispatchEvent(new Event("offline")));
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    // The photo thumbnail comes from the local IndexedDB copy as a blob URL.
    const preparedThumbnail = page.getByTestId("offline-photo-thumbnail").first();
    await expect(preparedThumbnail).toBeVisible();
    expect(await preparedThumbnail.getAttribute("src")).toMatch(/^blob:/);

    // A photo without a thumbnail shows a placeholder and never downloads the original.
    await expect(page.getByTestId("offline-photo-placeholder").first()).toBeVisible();

    // Prepared file opens/downloads without network; unprepared files are clearly marked.
    const manualRow = page.getByTestId(`attachment-row-${MANUAL_ID}`);
    await expect(manualRow.getByTestId("offline-attachment-status")).toContainText("Сохранён");
    const downloadPromise = page.waitForEvent("download");
    await manualRow.getByTestId(`attachment-download-${MANUAL_ID}`).click();
    const download = await downloadPromise;
    expect(download.suggestedFilename()).toBe("инструкция.pdf");
    const filePath = await download.path();
    expect(filePath).toBeTruthy();
    expect(await readFile(filePath!, "utf8")).toBe("%PDF-1.4 manual");

    const noteRow = page.getByTestId(`attachment-row-${OFFLINE_NOTE_ID}`);
    await expect(noteRow.getByTestId("offline-attachment-status")).toContainText("Сохранён");
    await noteRow.getByTestId(`attachment-open-${OFFLINE_NOTE_ID}`).click();
    const filePreview = page.getByTestId("offline-file-preview");
    await expect(filePreview).toBeVisible();
    await expect(filePreview).toContainText("offline-note.txt");
    await expect(filePreview.getByTestId("offline-file-preview-text")).toHaveText("offline note saved without network");
    await filePreview.getByTestId("offline-file-preview-close").click();
    await expect(filePreview).toHaveCount(0);

    const unpreparedRow = page.getByTestId(`attachment-row-${UNPREPARED_ID}`);
    await expect(unpreparedRow.getByTestId("offline-attachment-status")).toContainText("не подготовлен");
    await expect(unpreparedRow.getByTestId(`attachment-download-${UNPREPARED_ID}`)).toBeDisabled();
    await expect(unpreparedRow.getByTestId(`attachment-open-${UNPREPARED_ID}`)).toBeDisabled();

    // The photo dialog previews the saved thumbnail and notes that the original
    // is not saved for offline use.
    await page.locator('button:has([data-testid="offline-photo-thumbnail"])').first().click();
    const dialog = page.getByTestId("offline-image-dialog");
    await expect(dialog).toBeVisible();
    await expect(page.getByTestId("offline-original-missing")).toContainText("Оригинал не сохранён");
    await page.getByTestId("offline-image-close").click();
    await expect(page.getByTestId("offline-image-dialog")).toHaveCount(0);

    expect(api.fileRequests).not.toContain(EXTERNAL_ID);
    expect(api.fileRequests).not.toContain(NO_THUMB_PHOTO_ID);
    expect(api.allRequests.length).toBe(requestsBeforeOffline);
  });

  test("shows saved photo thumbnails on item cards from the local copy without network", async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await signIn(page, baseURL);
    const snapshot = buildSnapshot();
    snapshot.entityTypes[0]!.isLocation = false;
    snapshot.entityTypes[0]!.name = "Item";
    const api = await mockFilesApp(page, snapshot);
    await seedCopyThroughSettings(page, api);

    api.setOffline(true);
    await page.evaluate(() => window.dispatchEvent(new Event("offline")));
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    await page.locator('a[href="/home"]').first().click();
    await expect(page).toHaveURL(/\/home$/);
    const card = page.locator(".item-card").filter({ hasText: "Дрель" }).first();
    await expect(card).toBeVisible();
    const image = card.getByTestId("item-card-image");
    await expect(image).toBeVisible();
    await expect(image).toHaveAttribute("src", /^blob:/);
    expect(api.allRequests.filter(request => request.includes("/attachments/"))).toEqual([]);
  });

  test("disabling offline for a collection removes its copy while offline", async ({ page, context, baseURL }) => {
    await signIn(page, baseURL);
    const api = await mockFilesApp(page);
    const card = await seedCopyThroughSettings(page, api);

    api.setOffline(true);
    await context.setOffline(true);
    await page.evaluate(() => window.dispatchEvent(new Event("offline")));

    await card.getByTestId("offline-remove-collection").click();
    await expect(card.getByTestId("offline-save-collection")).toBeVisible();
    await expect(card.getByTestId("offline-collection-status")).toHaveCount(0);
  });
});
