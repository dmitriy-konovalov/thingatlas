import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { encode } from "uqr";

const COLLECTION_ID = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const ITEM_ID = "11111111-1111-4111-8111-111111111111";
const LOCATION_ID = "22222222-2222-4222-8222-222222222222";
const LEGACY_HTTPS = "https://homebox.tazik.pro";
const LEGACY_HTTP = "http://homebox.local:7745";

const collection = {
  id: COLLECTION_ID,
  name: "Моя коллекция",
  commercialStatus: "active",
  role: "owner",
};

const group = {
  ...collection,
  currency: "RUB",
  legacyLabelOrigins: [LEGACY_HTTPS, LEGACY_HTTP],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

const item = {
  archived: false,
  assetId: "000-042",
  attachments: [],
  children: [],
  createdAt: "2026-01-01T00:00:00Z",
  description: "",
  entityType: { id: "type-item", name: "Item", isLocation: false },
  fields: [],
  id: ITEM_ID,
  imageId: null,
  insured: false,
  itemCount: 0,
  lifetimeWarranty: false,
  location: null,
  locationId: null,
  manufacturer: "",
  modelNumber: "",
  name: "Фотоаппарат",
  notes: "",
  parent: null,
  purchaseDate: "2026-01-01T00:00:00Z",
  purchaseFrom: "",
  purchasePrice: 0,
  quantity: 1,
  serialNumber: "",
  soldDate: "0001-01-01T00:00:00Z",
  soldNotes: "",
  soldPrice: 0,
  soldTo: "",
  syncChildEntityLocations: false,
  tags: [],
  thumbnailId: null,
  totalPrice: 0,
  updatedAt: "2026-01-01T00:00:00Z",
  warrantyDetails: "",
  warrantyExpires: "0001-01-01T00:00:00Z",
};

const location = {
  ...item,
  assetId: "000-001",
  children: [],
  entityType: { id: "type-location", name: "Location", isLocation: true },
  id: LOCATION_ID,
  name: "Шкаф",
  notes: "Верхняя полка",
};

async function mockApp(page: Page): Promise<void> {
  await page.addInitScript(() => {
    window.sessionStorage.setItem("hb.auth.silent_login_suppressed", "true");
  });

  await page.route("**/api/v1/**", async route => {
    const url = new URL(route.request().url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      return route.fulfill({
        json: {
          cloud: false,
          allowRegistration: true,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: false, allowLocal: true },
          title: "ThingAtlas",
          versions: [],
        },
      });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: {
            id: "owner-1",
            name: "Тест",
            email: "test@example.com",
            defaultGroupId: COLLECTION_ID,
            groupIds: [COLLECTION_ID],
          },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      return route.fulfill({ json: { item: { language: "ru" } } });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({ json: [collection] });
    }
    if (path === "/api/v1/groups") {
      return route.fulfill({ json: group });
    }
    if (path === `/api/v1/entities/${ITEM_ID}`) {
      return route.fulfill({ json: item });
    }
    if (path === `/api/v1/entities/${LOCATION_ID}`) {
      return route.fulfill({ json: location });
    }
    if (path === `/api/v1/entities/${ITEM_ID}/path` || path === `/api/v1/entities/${LOCATION_ID}/path`) {
      return route.fulfill({ json: [] });
    }
    if (path === "/api/v1/entities") {
      const isLocation = url.searchParams.get("isLocation") === "true";
      return route.fulfill({ json: { items: isLocation ? [location] : [], total: 0 } });
    }
    if (path === "/api/v1/assets/000-042") {
      return route.fulfill({
        json: {
          items: [
            {
              id: ITEM_ID,
              name: item.name,
              assetId: item.assetId,
              entityType: item.entityType,
              itemCount: 0,
            },
          ],
          total: 1,
        },
      });
    }
    if (path === "/api/v1/assets/000-001") {
      return route.fulfill({
        json: {
          items: [
            {
              id: LOCATION_ID,
              name: location.name,
              assetId: location.assetId,
              entityType: location.entityType,
              itemCount: 0,
            },
          ],
          total: 1,
        },
      });
    }

    return route.fulfill({ json: [] });
  });
}

async function signIn(page: Page, baseURL: string | undefined): Promise<void> {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

async function installFakeAr(page: Page, qrValue: string): Promise<void> {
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

async function setFakeArValue(page: Page, qrValue: string): Promise<void> {
  await page.evaluate(value => window.sessionStorage.setItem("__fakeQrValue", value), qrValue);
}

async function installFakeQrCamera(page: Page, matrix: boolean[][]): Promise<void> {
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

async function setQrMatrix(page: Page, value: string): Promise<void> {
  const matrix = encode(value, { border: 4, ecc: "M" }).data;
  await page.evaluate(data => {
    (window as unknown as { __qrMatrix: boolean[][] }).__qrMatrix = data;
  }, matrix);
}

test.describe("Online legacy label scanning with configured collection origins", () => {
  test.use({ locale: "ru-RU", serviceWorkers: "block" });

  test("opens item, location and asset legacy labels in the built-in scanner and rejects foreign origins", async ({
    page,
    baseURL,
    browserName,
  }) => {
    test.skip(browserName !== "chromium", "Canvas-backed fake camera stream is verified in Chromium");
    test.setTimeout(120_000);
    await signIn(page, baseURL);
    await mockApp(page);
    await installFakeQrCamera(page, encode(`${LEGACY_HTTPS}/item/${ITEM_ID}`, { border: 4, ecc: "M" }).data);

    await page.goto(`/location/${LOCATION_ID}`);
    await expect(page.getByRole("heading", { name: "Шкаф" })).toBeVisible({ timeout: 15_000 });
    await setQrMatrix(page, `${LEGACY_HTTPS}/item/${ITEM_ID}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible();

    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible({ timeout: 15_000 });
    await setQrMatrix(page, `${LEGACY_HTTPS}/location/${LOCATION_ID}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/location/${LOCATION_ID}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Шкаф" })).toBeVisible();

    await page.goto(`/location/${LOCATION_ID}`);
    await expect(page.getByRole("heading", { name: "Шкаф" })).toBeVisible({ timeout: 15_000 });
    await setQrMatrix(page, `${LEGACY_HTTP}/a/000-042`);
    await page.getByRole("button", { name: "Сканер" }).click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible();

    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible({ timeout: 15_000 });
    await setQrMatrix(page, `https://evil.example/item/${ITEM_ID}`);
    await page.getByRole("button", { name: "Сканер" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("alert")).toContainText("Недействительный URL штрих-кода", { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
  });

  test("shows item, location and asset legacy labels in AR and opens them in the active collection", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    await signIn(page, baseURL);
    await mockApp(page);
    await installFakeAr(page, `${LEGACY_HTTPS}/item/${ITEM_ID}`);

    // The app shell selects the active collection before AR opens in normal navigation.
    await page.goto(`/item/${ITEM_ID}`);
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible({ timeout: 15_000 });
    await page.goto("/scanner-ar");
    let card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Фотоаппарат");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
    await expect(page.getByRole("heading", { name: "Фотоаппарат" })).toBeVisible();

    await setFakeArValue(page, `${LEGACY_HTTPS}/location/${LOCATION_ID}`);
    await page.goto("/scanner-ar");
    card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Шкаф");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/location/${LOCATION_ID}$`));
    await expect(page.getByRole("heading", { name: "Шкаф" })).toBeVisible();

    await setFakeArValue(page, `${LEGACY_HTTP}/a/000-042`);
    await page.goto("/scanner-ar");
    card = page.getByTestId("ar-overlay-card");
    await expect(card).toContainText("Фотоаппарат");
    await card.click();
    await expect(page).toHaveURL(new RegExp(`/item/${ITEM_ID}$`));
  });
});
