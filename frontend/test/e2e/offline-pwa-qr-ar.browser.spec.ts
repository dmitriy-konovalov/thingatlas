import { expect, test } from "@playwright/test";
import type { BrowserContext, Page } from "@playwright/test";
import { encode } from "uqr";
import { COLLECTION_A, COLLECTION_B, USER_A } from "../support/offline-fixtures";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "../../lib/offline/types";

const ITEM_TYPE = "11111111-1111-4111-8111-111111111111";
const LOCATION_TYPE = "22222222-2222-4222-8222-222222222222";
const ATTIC_A = "10000000-0000-4000-8000-000000000001";
const SHELF_A = "10000000-0000-4000-8000-000000000002";
const GARAGE_A = "10000000-0000-4000-8000-000000000003";
const DRILL_A = "20000000-0000-4000-8000-000000000001";
const SPARE_A = "20000000-0000-4000-8000-000000000002";
const BOX_ONE_A = "20000000-0000-4000-8000-000000000003";
const BOX_TWO_A = "20000000-0000-4000-8000-000000000004";
const DOCK_B = "10000000-0000-4000-8000-000000000010";
const KAYAK_B = "20000000-0000-4000-8000-000000000010";
const MISSING_ID = "99999999-9999-4999-8999-999999999999";
const UNSAVED_COLLECTION = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee";
const LEGACY_HTTPS = "https://homebox.tazik.pro";
const LEGACY_HTTP = "http://homebox.local:7745";
const LEGACY_B = "https://cabin.example";

const preferencesKey = "homebox/preferences/location";
const sessionCacheKey = "homebox/offline/session";

const user = {
  id: USER_A,
  name: "Demo",
  email: "demo@example.com",
  defaultGroupId: COLLECTION_A,
  groupIds: [COLLECTION_A, COLLECTION_B],
  isSuperuser: false,
  oidcIssuer: "",
  oidcSubject: "",
};

function entity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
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

function snapshotA(legacyLabelOrigins: string[] = []): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_home",
    collectionId: COLLECTION_A,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_A, name: "Дом", currency: "RUB", legacyLabelOrigins },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities: [
      entity({ id: ATTIC_A, name: "Чердак", entityTypeId: LOCATION_TYPE }),
      entity({ id: SHELF_A, name: "Полка", entityTypeId: LOCATION_TYPE, parentId: ATTIC_A }),
      entity({ id: GARAGE_A, name: "Гараж", entityTypeId: LOCATION_TYPE }),
      entity({
        id: DRILL_A,
        name: "Cordless drill",
        assetId: "000-042",
        parentId: ATTIC_A,
        description: "18 V drill",
      }),
      entity({
        id: SPARE_A,
        name: "Spare part",
        assetId: "000-055",
        parentId: DRILL_A,
        locationId: SHELF_A,
      }),
      entity({ id: BOX_ONE_A, name: "Box one", assetId: "000-777", parentId: ATTIC_A }),
      entity({ id: BOX_TWO_A, name: "Box two", assetId: "000-777", parentId: GARAGE_A }),
    ],
  };
}

function snapshotB(legacyLabelOrigins: string[] = []): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_cabin",
    collectionId: COLLECTION_B,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: { id: COLLECTION_B, name: "Дача", currency: "RUB", legacyLabelOrigins },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities: [
      entity({ id: DOCK_B, name: "Причал", entityTypeId: LOCATION_TYPE }),
      entity({ id: KAYAK_B, name: "Cabin kayak", assetId: "000-100", parentId: DOCK_B }),
    ],
  };
}

async function seedOfflineCopies(
  page: Page,
  snapshots: OfflineSnapshotV1[],
  options: { user?: typeof user; collectionId?: string } = {}
) {
  const instanceId = new URL(page.url()).origin;
  const seededUser = options.user ?? user;
  const preferredCollectionId = options.collectionId ?? COLLECTION_A;
  await page.evaluate(
    async ({
      databaseName,
      instanceId,
      principalId,
      snapshots,
      preferencesKey,
      sessionCacheKey,
      user,
      preferredCollectionId,
    }) => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open(databaseName, 1);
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
      principalId: seededUser.id,
      snapshots,
      preferencesKey,
      sessionCacheKey,
      user: seededUser,
      preferredCollectionId,
    }
  );
}

async function prepareOfflineApp(
  page: Page,
  context: BrowserContext,
  options: { snapshots: OfflineSnapshotV1[]; browserOnline?: boolean }
) {
  await page.addInitScript(
    ({ browserOnline }) => {
      window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
      if (!browserOnline) {
        Object.defineProperty(navigator, "onLine", { configurable: true, get: () => false });
      }
    },
    { browserOnline: options.browserOnline ?? true }
  );
  await page.route("**/api/v1/**", async route => {
    const pathname = new URL(route.request().url()).pathname;
    if (pathname === "/api/v1/status") {
      await route.fulfill({
        json: {
          health: true,
          versions: [],
          title: "Atlas",
          message: "",
          build: { version: "test", commit: "test", buildTime: "" },
          latest: { version: "test", date: "" },
          demo: false,
          allowRegistration: true,
          cloud: false,
          labelPrinting: false,
          oidc: { enabled: false, allowLocal: true },
          telemetry: { enabled: false },
        },
      });
      return;
    }
    if (pathname === "/api/v1/users/self") {
      await route.fulfill({ json: { item: user } });
      return;
    }
    if (pathname === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: {} } });
      return;
    }
    await route.abort("internetdisconnected");
  });
  await page.goto("/");
  await page.locator("#login-form").waitFor();
  await context.addCookies([{ url: new URL(page.url()).origin, name: "hb.auth.session", value: "true" }]);
  await seedOfflineCopies(page, options.snapshots);
}

async function installFakeAr(page: Page, qrValue: string) {
  await page.addInitScript(value => {
    let stored: string | null;
    try {
      stored = window.sessionStorage.getItem("__fakeQrValue");
    } catch {
      stored = null;
    }
    (window as unknown as { __fakeQrValue: string }).__fakeQrValue = stored ?? value;
    class FakeWorker {
      onmessage: ((event: { data: unknown }) => void) | null = null;
      onerror: ((event: unknown) => void) | null = null;
      constructor() {
        setTimeout(() => {
          this.onmessage?.({ data: { type: "ready" } });
        }, 0);
      }
      postMessage(message: { type?: string; id?: number; frame?: { close?: () => void } }) {
        if (message.type !== "detect") return;
        const rawValue = (window as unknown as { __fakeQrValue?: string }).__fakeQrValue;
        const barcodes = rawValue
          ? [
              {
                rawValue,
                format: "qr_code",
                boundingBox: { x: 100, y: 100, width: 100, height: 100 },
                cornerPoints: [
                  { x: 100, y: 100 },
                  { x: 200, y: 100 },
                  { x: 200, y: 200 },
                  { x: 100, y: 200 },
                ],
              },
            ]
          : [];
        message.frame?.close?.();
        setTimeout(() => {
          this.onmessage?.({ data: { type: "result", id: message.id, barcodes } });
        }, 0);
      }
      terminate() {}
    }
    Object.defineProperty(window, "Worker", { configurable: true, writable: true, value: FakeWorker });
    const stream = new MediaStream();
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: {
        getUserMedia: async () => stream,
        enumerateDevices: async () => [{ kind: "videoinput", deviceId: "fake-camera", label: "Fake camera" }],
      },
    });
    Object.defineProperty(HTMLMediaElement.prototype, "readyState", { configurable: true, get: () => 4 });
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    (window as unknown as { createImageBitmap: () => Promise<{ close: () => void }> }).createImageBitmap =
      async () => ({ close() {} });
  }, qrValue);
}

async function setFakeArValue(page: Page, qrValue: string) {
  await page.evaluate(value => window.sessionStorage.setItem("__fakeQrValue", value), qrValue);
}

async function installFakeQrCamera(page: Page, matrix: boolean[][]) {
  await page.addInitScript(initialMatrix => {
    const state = window as unknown as { __qrMatrix: boolean[][] };
    state.__qrMatrix = initialMatrix;

    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: {
        getUserMedia: async () => {
          const canvas = document.createElement("canvas");
          canvas.width = 360;
          canvas.height = 360;
          const context = canvas.getContext("2d");
          if (!context) {
            return new MediaStream();
          }
          const paint = () => {
            const data = state.__qrMatrix;
            const size = data.length;
            const scale = Math.max(1, Math.floor(320 / size));
            const offset = Math.floor((360 - size * scale) / 2);
            context.fillStyle = "#ffffff";
            context.fillRect(0, 0, canvas.width, canvas.height);
            context.fillStyle = "#000000";
            for (let y = 0; y < size; y += 1) {
              for (let x = 0; x < size; x += 1) {
                if (data[y]?.[x]) {
                  context.fillRect(offset + x * scale, offset + y * scale, scale, scale);
                }
              }
            }
          };
          paint();
          const stream = canvas.captureStream(15);
          const timer = setInterval(paint, 100);
          stream.getTracks().forEach(track => {
            const stop = track.stop.bind(track);
            track.stop = () => {
              clearInterval(timer);
              stop();
            };
          });
          return stream;
        },
        enumerateDevices: async () => [{ kind: "videoinput", deviceId: "fake-camera", label: "Fake camera" }],
      },
    });
  }, matrix);
}

async function setQrMatrix(page: Page, value: string) {
  const matrix = encode(value, { border: 4, ecc: "M" }).data;
  await page.evaluate(data => {
    (window as unknown as { __qrMatrix: boolean[][] }).__qrMatrix = data;
  }, matrix);
}

test.describe("Offline PWA QR routes and AR", () => {
  test.use({ serviceWorkers: "block", locale: "ru-RU" });

  test("resolves old labels, UUIDs, ambiguity lists, explicit collections and missing copies", async ({
    page,
    context,
  }) => {
    test.setTimeout(120_000);
    await prepareOfflineApp(page, context, { snapshots: [snapshotA(), snapshotB()] });

    await page.goto("/a/000-042");
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`));
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    await page.goto(`/location/${ATTIC_A}`);
    await expect(page.getByRole("heading", { name: "Чердак" })).toBeVisible();
    await expect(page.getByText("Cordless drill").first()).toBeVisible();

    await page.goto(`/item/${MISSING_ID}`);
    await expect(page.getByTestId("offline-label-not-found")).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/item/${MISSING_ID}$`));

    await page.goto("/a/999-999");
    await expect(page).toHaveURL(/\/assets\/999-999$/);
    await expect(page.getByTestId("offline-label-not-found")).toBeVisible();

    await page.goto("/a/000-777");
    await expect(page).toHaveURL(/\/assets\/000-777$/);
    await expect(page.getByText("Box one").first()).toBeVisible();
    await expect(page.getByText("Box two").first()).toBeVisible();

    await page.goto("/a/000-100");
    await expect(page).toHaveURL(/\/assets\/000-100$/);
    await expect(page.getByTestId("offline-label-not-found")).toBeVisible();
    await expect(page.getByText("Cabin kayak")).toHaveCount(0);

    await page.goto(`/a/000-042?collection=${COLLECTION_B}`);
    await expect(page).toHaveURL(new RegExp(`/assets/000-042\\?collection=${COLLECTION_B}$`));
    await expect(page.getByTestId("offline-label-not-found")).toBeVisible();
    await expect(page.getByText("Cordless drill")).toHaveCount(0);

    await page.goto(`/a/000-100?collection=${COLLECTION_B}`);
    await expect(page).toHaveURL(new RegExp(`/item/${KAYAK_B}\\?collection=${COLLECTION_B}$`));
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дача");

    await page.goto(`/a/000-100?collection=${UNSAVED_COLLECTION}`);
    await expect(page.getByTestId("offline-collection-unavailable")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toHaveCount(0);
  });

  test("shows an unavailable state when no saved copy exists", async ({ page, context }) => {
    await prepareOfflineApp(page, context, { snapshots: [], browserOnline: false });

    await page.goto("/assets/000-042");
    await expect(page.getByTestId("offline-collection-unavailable")).toBeVisible();
    await expect(page.getByTestId("offline-label-not-found")).toHaveCount(0);
    await expect(page.getByText("Cordless drill")).toHaveCount(0);
  });

  test("shows a saved location QR with its contents in AR and opens the location", async ({ page, context }) => {
    await installFakeAr(page, `/location/${ATTIC_A}`);
    await prepareOfflineApp(page, context, { snapshots: [snapshotA(), snapshotB()] });

    await page.goto("/scanner-ar");
    const card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Чердак");
    await expect(card).toContainText("Cordless drill");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/location/${ATTIC_A}$`));
    await expect(page.getByRole("heading", { name: "Чердак" })).toBeVisible();
  });

  test("resolves an explicit saved collection in AR and opens the matching card", async ({ page, context }) => {
    await installFakeAr(page, `/a/000-100?collection=${COLLECTION_B}`);
    await prepareOfflineApp(page, context, { snapshots: [snapshotA(), snapshotB()] });

    await page.goto("/scanner-ar");
    const card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Cabin kayak");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/item/${KAYAK_B}\\?collection=${COLLECTION_B}$`));
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Выбрать коллекцию" })).toContainText("Дача");
  });

  test("does not present a missing offline-copy item as a proven server absence in AR", async ({ page, context }) => {
    await installFakeAr(page, `/item/${MISSING_ID}`);
    await prepareOfflineApp(page, context, { snapshots: [snapshotA(), snapshotB()] });

    await page.goto("/scanner-ar");
    const card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Нет в сохранённой офлайн-копии");
    await expect(card).not.toContainText("Предмет не найден");
  });

  test("shows collection unavailable in AR when no saved copy exists", async ({ page, context }) => {
    await installFakeAr(page, `/item/${DRILL_A}`);
    await prepareOfflineApp(page, context, { snapshots: [], browserOnline: false });

    await page.goto("/scanner-ar");
    await expect(page.getByTestId("ar-overlay-card")).toContainText("Эта коллекция не сохранена на устройстве");
  });

  test("uses the built-in scanner to resolve QR labels from saved copies", async ({ page, context, browserName }) => {
    test.skip(browserName !== "chromium", "Canvas-backed fake camera stream is verified in Chromium");
    test.setTimeout(120_000);
    const firstMatrix = encode("/a/000-042", { border: 4, ecc: "M" }).data;
    await installFakeQrCamera(page, firstMatrix);
    await prepareOfflineApp(page, context, { snapshots: [snapshotA(), snapshotB()] });

    await page.goto("/home");
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    // Ambiguous asset number shows the list inside the selected collection.
    await page.goto("/home");
    await setQrMatrix(page, "/a/000-777");
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(/\/assets\/000-777$/, { timeout: 30_000 });
    await expect(page.getByText("Box one").first()).toBeVisible();
    await expect(page.getByText("Box two").first()).toBeVisible();

    // A label missing from the saved copy stays in the scanner with a local-copy message.
    await page.goto("/home");
    await setQrMatrix(page, "/a/999-999");
    await page.getByRole("button", { name: "Сканер" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("alert")).toContainText("В офлайн-копии нет такой записи", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // An explicit collection that is not saved is unavailable even for a plain
    // internal route label.
    await page.goto("/home");
    await setQrMatrix(page, `/search?collection=${UNSAVED_COLLECTION}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(dialog.getByRole("alert")).toContainText("Эта коллекция не сохранена", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // An explicit saved collection opens that copy, not the selected one.
    await page.goto("/home");
    await setQrMatrix(page, `/a/000-100?collection=${COLLECTION_B}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${KAYAK_B}\\?collection=${COLLECTION_B}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
  });

  test("resolves legacy label origins in the scanner and rejects foreign origins and unknown paths", async ({
    page,
    context,
    browserName,
  }) => {
    test.skip(browserName !== "chromium", "Canvas-backed fake camera stream is verified in Chromium");
    test.setTimeout(120_000);
    const firstMatrix = encode(`${LEGACY_HTTPS}/item/${DRILL_A}`, { border: 4, ecc: "M" }).data;
    await installFakeQrCamera(page, firstMatrix);
    await prepareOfflineApp(page, context, {
      snapshots: [snapshotA([LEGACY_HTTPS, LEGACY_HTTP]), snapshotB([LEGACY_B])],
    });

    await page.goto("/home");
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    await page.goto("/home");
    await setQrMatrix(page, `${LEGACY_HTTPS}/location/${ATTIC_A}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/location/${ATTIC_A}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Чердак" })).toBeVisible();

    await page.goto("/home");
    await setQrMatrix(page, `${LEGACY_HTTP}/a/000-042`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    await page.goto("/home");
    await setQrMatrix(page, `https://evil.example/item/${DRILL_A}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    let dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("alert")).toContainText("Недействительный URL штрих-кода", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    await page.goto("/home");
    await setQrMatrix(page, `${LEGACY_HTTPS}/search?q=drill`);
    await page.getByRole("button", { name: "Сканер" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("alert")).toContainText("Недействительный URL штрих-кода", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // An explicit saved collection uses its own legacy origins, not the active list.
    await page.goto("/home");
    await setQrMatrix(page, `${LEGACY_HTTPS}/item/${KAYAK_B}?collection=${COLLECTION_B}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("alert")).toContainText("Недействительный URL штрих-кода", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    await page.goto("/home");
    await setQrMatrix(page, `${LEGACY_B}/item/${KAYAK_B}?collection=${COLLECTION_B}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${KAYAK_B}\\?collection=${COLLECTION_B}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Cabin kayak" })).toBeVisible();
  });

  test("resolves legacy item, location and asset labels in AR and rejects unknown origins and paths", async ({
    page,
    context,
  }) => {
    test.setTimeout(120_000);
    await installFakeAr(page, `${LEGACY_HTTPS}/item/${DRILL_A}`);
    await prepareOfflineApp(page, context, {
      snapshots: [snapshotA([LEGACY_HTTPS, LEGACY_HTTP]), snapshotB([LEGACY_B])],
    });

    await page.goto("/scanner-ar");
    let card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Cordless drill");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`));
    await expect(page.getByRole("heading", { name: "Cordless drill" })).toBeVisible();

    await setFakeArValue(page, `${LEGACY_HTTPS}/location/${ATTIC_A}`);
    await page.goto("/scanner-ar");
    card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Чердак");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/location/${ATTIC_A}$`));
    await expect(page.getByRole("heading", { name: "Чердак" })).toBeVisible();

    await setFakeArValue(page, `${LEGACY_HTTP}/a/000-042`);
    await page.goto("/scanner-ar");
    card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Cordless drill");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/item/${DRILL_A}$`));

    await setFakeArValue(page, `https://evil.example/item/${DRILL_A}`);
    await page.goto("/scanner-ar");
    await page.waitForTimeout(1_000);
    await expect(page.getByTestId("ar-overlay-card")).toHaveCount(0);

    await setFakeArValue(page, `${LEGACY_HTTPS}/search?q=drill`);
    await page.goto("/scanner-ar");
    await page.waitForTimeout(1_000);
    await expect(page.getByTestId("ar-overlay-card")).toHaveCount(0);
  });
});

test.describe("Offline PWA cold-start AR with bundled decoder", () => {
  test.use({ locale: "ru-RU" });

  test("decodes a QR with the bundled worker and wasm after losing the network", async ({
    page,
    context,
    baseURL,
    browserName,
  }) => {
    test.skip(browserName === "webkit", "Playwright WebKit cannot reload a service-worker shell while offline");
    test.setTimeout(120_000);
    const login = await context.request.post(`${baseURL}/api/v1/users/login`, {
      data: { username: "demo@example.com", password: "demodemo", stayLoggedIn: true },
    });
    expect(login.status(), await login.text()).toBe(200);

    const externalRequests: string[] = [];
    const decoderRequests: string[] = [];
    let offlineStarted = false;
    const origin = new URL(baseURL!).origin;
    page.on("request", request => {
      const url = request.url();
      if (!offlineStarted) {
        if (url.startsWith("http") && new URL(url).origin !== origin) {
          externalRequests.push(url);
        }
        return;
      }
      if (url.endsWith(".wasm") || url.includes("barcode-detector")) {
        decoderRequests.push(url);
      }
    });

    await page.goto("/home");
    await expect(page.getByTestId("logout-button")).toBeVisible();
    await expect
      .poll(
        async () => page.evaluate(async () => (await navigator.serviceWorker.getRegistration())?.active?.state ?? ""),
        { timeout: 15_000 }
      )
      .toBe("activated");

    const cachedUrls = await page.evaluate(async () => {
      const urls: string[] = [];
      for (const name of await caches.keys()) {
        const cache = await caches.open(name);
        for (const request of await cache.keys()) {
          urls.push(request.url);
        }
      }
      return urls;
    });
    const cachedWasms = cachedUrls.filter(url => url.endsWith(".wasm"));
    expect(cachedWasms.length).toBeGreaterThan(0);

    const seeded = await page.evaluate(async () => {
      const currentUser = (await (await fetch("/api/v1/users/self")).json()).item as typeof user;
      const groups = (await (await fetch("/api/v1/groups/all")).json()) as Array<{ id: string }>;
      const targetGroup =
        groups.find(group => group.id === currentUser.defaultGroupId) ??
        groups.find(group => group.id === COLLECTION_A);
      const groupId = targetGroup?.id ?? currentUser.defaultGroupId;
      const snapshot = (await (
        await fetch(`/api/v1/offline/collections/${groupId}/snapshot`, { cache: "no-store" })
      ).json()) as OfflineSnapshotV1;
      return { currentUser, groupId, snapshot };
    });
    expect(seeded.snapshot.collectionId).toBe(seeded.groupId);
    const snapshot = seeded.snapshot;
    const isLocationType = (entity: OfflineSnapshotV1["entities"][number]) =>
      snapshot.entityTypes.find(entry => entry.id === entity.entityTypeId)?.isLocation === true;
    const entity =
      snapshot.entities.find(entry => !isLocationType(entry)) ??
      snapshot.entities.find(entry => isLocationType(entry)) ??
      snapshot.entities[0];
    expect(entity).toBeTruthy();
    const entityPath = isLocationType(entity!) ? `/location/${entity!.id}` : `/item/${entity!.id}`;
    const qrValue = `${origin}${entityPath}`;

    await seedOfflineCopies(page, [snapshot], {
      user: seeded.currentUser,
      collectionId: seeded.groupId,
    });
    await page.goto("/home");
    await expect(page.getByTestId("offline-status")).toContainText("Онлайн");

    await installFakeQrCamera(page, encode(qrValue, { border: 4, ecc: "M" }).data);
    await context.setOffline(true);
    await expect(page.getByTestId("offline-status")).toContainText("Офлайн");

    offlineStarted = true;
    await page.goto("/scanner-ar", { waitUntil: "domcontentloaded" });
    const card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText(entity!.name, { timeout: 30_000 });
    expect(externalRequests).toEqual([]);
    expect(decoderRequests.length).toBeGreaterThan(0);
    for (const url of decoderRequests) {
      expect(url.startsWith(`${origin}/`), url).toBe(true);
      expect(cachedUrls, url).toContain(url);
    }
    expect(decoderRequests.some(url => url.endsWith(".wasm"))).toBe(true);
  });
});
