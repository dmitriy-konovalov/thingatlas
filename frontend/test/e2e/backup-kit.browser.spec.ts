import { readFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import type { Page, Route } from "@playwright/test";
import { makeSnapshot } from "../support/offline-fixtures";

test.use({ serviceWorkers: "block" });

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const collection = {
  id: collectionId,
  name: "Домашняя коллекция",
  commercialStatus: "active",
  role: "owner",
};
const originalId = "66666666-6666-4666-8666-666666666666";
const secondOriginalId = "99999999-9999-4999-8999-999999999999";
const externalId = "12121212-1212-4121-8121-121212121212";

type BackupKitMockOptions = {
  language?: "en" | "ru";
  csvStatus?: number;
  csvCode?: string;
};

async function mockBackupKitApp(page: Page, options: BackupKitMockOptions = {}) {
  const offlineRequests: Array<{
    method: string;
    path: string;
    body?: string;
  }> = [];
  const snapshot = makeSnapshot(collectionId, "snap_backup_kit", {
    entityName: "Дрель",
  });
  const entity = snapshot.entities[0]!;
  entity.attachments[0]!.title = "фото.jpg";
  entity.attachments.push(
    {
      id: secondOriginalId,
      kind: "original",
      type: "manual",
      primary: false,
      title: "инструкция.pdf",
      mimeType: "application/pdf",
      sizeBytes: 4096,
      externalLink: false,
      url: null,
    },
    {
      id: externalId,
      kind: "original",
      type: "attachment",
      primary: false,
      title: "Внешняя ссылка",
      mimeType: "link/url",
      sizeBytes: 0,
      externalLink: true,
      url: "https://example.com/manual",
    }
  );

  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (path.startsWith("/api/v1/offline/")) {
      offlineRequests.push({
        method,
        path,
        body: method === "POST" ? (request.postData() ?? "") : undefined,
      });
      if (method === "GET" && path.endsWith("/snapshot")) {
        await route.fulfill({ json: snapshot });
        return;
      }
      if (method === "GET" && path.endsWith("/backup-kit.csv")) {
        if (options.csvStatus && options.csvStatus >= 400) {
          await route.fulfill({
            status: options.csvStatus,
            json: {
              error: "backup kit refused",
              code: options.csvCode ?? "collection_suspended",
            },
          });
          return;
        }
        await route.fulfill({
          status: 200,
          headers: {
            "Content-Type": "text/csv; charset=utf-8",
            "Content-Disposition": 'attachment; filename="thingatlas-backup-kit.csv"',
          },
          body: "HB.asset_id,HB.name,HB.location\n000-001,Дрель,Дом / Кладовка\n",
        });
        return;
      }
      if (method === "POST" && path.endsWith("/backup-kit.zip")) {
        await route.fulfill({
          status: 200,
          headers: {
            "Content-Type": "application/zip",
            "Content-Disposition": 'attachment; filename="thingatlas-backup-kit-selected.zip"',
          },
          body: "PK-selected-kit",
        });
        return;
      }
      await route.fulfill({
        status: 404,
        json: { error: "not found", code: "invalid_request" },
      });
      return;
    }

    const responses: Record<string, unknown> = {
      "/api/v1/status": {
        cloud: true,
        allowRegistration: false,
        build: {
          version: "v0.0.0",
          commit: "test",
          buildTime: "2026-12-10T00:00:00Z",
        },
        demo: false,
        health: true,
        labelPrinting: false,
        latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
        message: "",
        oidc: {
          enabled: true,
          allowLocal: false,
          autoRedirect: false,
          buttonText: "Sign in with OIDC",
        },
        title: "ThingAtlas",
        versions: [],
      },
      "/api/v1/users/self": {
        item: {
          name: "Тест",
          email: "test@example.com",
          defaultGroupId: collectionId,
        },
      },
      "/api/v1/users/self/settings": {
        item: { language: options.language ?? "en" },
      },
      "/api/v1/groups/all": [collection],
      "/api/v1/groups": { ...collection, currency: "RUB" },
      "/api/v1/group/exports": { items: [] },
    };
    await route.fulfill({ json: responses[path] ?? [] });
  });

  return { offlineRequests };
}

async function signIn(
  context: {
    addCookies: (cookies: Array<{ url: string; name: string; value: string }>) => Promise<void>;
  },
  baseURL: string | undefined
) {
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
}

test.describe("independent backup kit", () => {
  test("downloads CSV only on explicit click and marks it as a snapshot outside the PWA", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL);
    const { offlineRequests } = await mockBackupKitApp(page);
    let downloads = 0;
    page.on("download", () => {
      downloads += 1;
    });

    await page.goto("/collection/tools");
    await expect(page.getByText("Independent backup kit", { exact: true })).toBeVisible();
    await expect(page.getByTestId("backup-kit-csv")).toBeEnabled();
    await expect(page.getByText(/snapshot at download date stored outside the PWA/u).first()).toBeVisible();
    expect(offlineRequests).toEqual([]);
    expect(downloads).toBe(0);

    const downloadPromise = page.waitForEvent("download");
    await page.getByTestId("backup-kit-csv").click();
    const download = await downloadPromise;

    expect(download.suggestedFilename()).toBe("thingatlas-backup-kit.csv");
    const filePath = await download.path();
    expect(filePath).toBeTruthy();
    expect(await readFile(filePath!, "utf8")).toContain("Дрель,Дом / Кладовка");
    await expect(page.getByTestId("backup-kit-status")).toContainText("CSV backup kit");
    await expect(page.getByTestId("backup-kit-status")).toContainText("stored outside the PWA");
    expect(offlineRequests).toEqual([
      {
        method: "GET",
        path: `/api/v1/offline/collections/${collectionId}/backup-kit.csv`,
        body: undefined,
      },
    ]);
    expect(downloads).toBe(1);
  });

  test("lists only originals and downloads a ZIP with the explicitly selected file", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL);
    const { offlineRequests } = await mockBackupKitApp(page);
    await page.goto("/collection/tools");

    expect(offlineRequests).toEqual([]);
    await page.getByTestId("backup-kit-choose-originals").click();
    const originals = page.getByTestId("backup-kit-originals");
    await expect(originals).toBeVisible();
    await expect(originals.getByText("фото.jpg")).toBeVisible();
    await expect(originals.getByText("инструкция.pdf")).toBeVisible();
    await expect(originals.getByText("Внешняя ссылка")).toHaveCount(0);
    await expect(originals.getByRole("checkbox")).toHaveCount(2);
    await expect(page.getByTestId("backup-kit-zip")).toBeDisabled();

    await page.locator(`#backup-kit-original-${originalId}`).click();
    await expect(page.getByTestId("backup-kit-zip")).toBeEnabled();
    await expect(page.getByTestId("backup-kit-zip")).toContainText("(1)");

    const downloadPromise = page.waitForEvent("download");
    await page.getByTestId("backup-kit-zip").click();
    const download = await downloadPromise;

    expect(download.suggestedFilename()).toBe("thingatlas-backup-kit-selected.zip");
    const filePath = await download.path();
    expect(filePath).toBeTruthy();
    expect(await readFile(filePath!, "utf8")).toBe("PK-selected-kit");
    await expect(page.getByTestId("backup-kit-status")).toContainText("ZIP backup kit");
    await expect(page.getByTestId("backup-kit-status")).toContainText("stored outside the PWA");

    const zipRequest = offlineRequests.find(request => request.method === "POST");
    expect(zipRequest?.path).toBe(`/api/v1/offline/collections/${collectionId}/backup-kit.zip`);
    expect(JSON.parse(zipRequest?.body ?? "{}")).toEqual({
      attachmentIds: [originalId],
    });
  });

  test("disables downloads offline and reports refused requests without saving", async ({ page, context, baseURL }) => {
    await signIn(context, baseURL);
    await mockBackupKitApp(page, {
      csvStatus: 403,
      csvCode: "collection_suspended",
    });
    let downloads = 0;
    page.on("download", () => {
      downloads += 1;
    });

    await page.goto("/collection/tools");
    await expect(page.getByTestId("backup-kit-csv")).toBeEnabled();

    await context.setOffline(true);
    await expect(page.getByTestId("backup-kit-online-only")).toBeVisible();
    await expect(page.getByTestId("backup-kit-csv")).toBeDisabled();
    await expect(page.getByTestId("backup-kit-choose-originals")).toBeDisabled();
    await context.setOffline(false);
    await expect(page.getByTestId("backup-kit-online-only")).toHaveCount(0);

    await page.getByTestId("backup-kit-csv").click();
    await expect(page.getByTestId("backup-kit-error")).toContainText("temporarily suspended");
    await expect(page.getByTestId("backup-kit-status")).toHaveCount(0);
    expect(downloads).toBe(0);
  });

  test("shows the Russian snapshot notice and localizes the selection", async ({ page, context, baseURL }) => {
    await signIn(context, baseURL);
    await mockBackupKitApp(page, { language: "ru" });
    await page.goto("/collection/tools");

    await expect(page.getByText("Независимый резервный комплект", { exact: true })).toBeVisible();
    await expect(page.getByText(/снимок на дату скачивания, сохранённый вне PWA/u).first()).toBeVisible();
    await page.getByTestId("backup-kit-choose-originals").click();
    await expect(page.getByText("фото.jpg")).toBeVisible();
    await expect(page.getByTestId("backup-kit-zip")).toContainText("Скачать ZIP");
    await expect(page.getByTestId("backup-kit-zip")).toContainText("(0)");
  });

  test("keeps downloads readable after clearing browser storage without creating an offline copy", async ({
    page,
    context,
    baseURL,
  }) => {
    await signIn(context, baseURL);
    const { offlineRequests } = await mockBackupKitApp(page);
    await page.goto("/collection/tools");

    const csvDownloadPromise = page.waitForEvent("download");
    await page.getByTestId("backup-kit-csv").click();
    const csvPath = await (await csvDownloadPromise).path();
    expect(csvPath).toBeTruthy();

    await page.getByTestId("backup-kit-choose-originals").click();
    await page.locator(`#backup-kit-original-${originalId}`).click();
    const zipDownloadPromise = page.waitForEvent("download");
    await page.getByTestId("backup-kit-zip").click();
    const zipPath = await (await zipDownloadPromise).path();
    expect(zipPath).toBeTruthy();

    const offlineCopies = await page.evaluate(async () => {
      const database = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open("thingatlas-offline");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      let count = 0;
      if (database.objectStoreNames.contains("copies")) {
        count = await new Promise<number>((resolve, reject) => {
          const tx = database.transaction("copies", "readonly");
          const request = tx.objectStore("copies").count();
          request.onsuccess = () => resolve(request.result);
          request.onerror = () => reject(request.error);
        });
      }
      database.close();
      await new Promise<void>(resolve => {
        const request = indexedDB.deleteDatabase("thingatlas-offline");
        request.onsuccess = () => resolve();
        request.onerror = () => resolve();
        request.onblocked = () => resolve();
      });
      localStorage.clear();
      sessionStorage.clear();
      for (const key of await caches.keys()) {
        await caches.delete(key);
      }
      return count;
    });
    expect(offlineCopies).toBe(0);
    await context.clearCookies();
    await page.close();

    expect(await readFile(csvPath!, "utf8")).toContain("Дрель,Дом / Кладовка");
    expect(await readFile(zipPath!, "utf8")).toBe("PK-selected-kit");
    expect(offlineRequests.map(request => `${request.method} ${new URL(request.path, baseURL).pathname}`)).toEqual([
      `GET /api/v1/offline/collections/${collectionId}/backup-kit.csv`,
      `GET /api/v1/offline/collections/${collectionId}/snapshot`,
      `POST /api/v1/offline/collections/${collectionId}/backup-kit.zip`,
    ]);
  });
});
