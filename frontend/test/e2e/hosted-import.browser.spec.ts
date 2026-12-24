import { Buffer } from "node:buffer";
import { expect, test } from "@playwright/test";
import type { Page, Request } from "@playwright/test";

test.use({ serviceWorkers: "block" });

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const importJob = {
  id: "11111111-1111-4111-8111-111111111111",
  createdAt: "2026-12-20T10:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  groupId: collectionId,
  kind: "import",
  status: "pending",
  progress: 0,
  sizeBytes: 0,
  preserveIds: false,
};

type ImportOutcome = { status: number; json?: unknown; body?: string } | "network";

type MockOptions = {
  cloud?: boolean;
  role?: "owner" | "user";
  language?: "en" | "ru";
  onImport?: (request: Request, url: URL) => ImportOutcome | Promise<ImportOutcome>;
};

type CapturedImport = {
  url: string;
  preserveIds: string | null;
  tenant: string | undefined;
  body: Buffer;
};

type CapturedCsvImport = {
  tenant: string | undefined;
  body: Buffer;
};

async function mockApp(page: Page, options: MockOptions = {}) {
  const imports: CapturedImport[] = [];
  const csvImports: CapturedCsvImport[] = [];

  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: options.cloud ?? true,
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
      });
      return;
    }

    if (path === "/api/v1/users/self") {
      await route.fulfill({
        json: {
          item: {
            id: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10",
            name: "Owner",
            email: "owner@example.test",
            defaultGroupId: collectionId,
          },
        },
      });
      return;
    }

    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({
        json: { item: { language: options.language ?? "en" } },
      });
      return;
    }

    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [
          {
            id: collectionId,
            name: "Home collection",
            role: options.role ?? "owner",
            commercialStatus: "active",
          },
        ],
      });
      return;
    }

    if (path === "/api/v1/group/exports" && request.method() === "GET") {
      await route.fulfill({ json: { items: [] } });
      return;
    }

    if (path === "/api/v1/group/import" && request.method() === "POST") {
      imports.push({
        url: url.toString(),
        preserveIds: url.searchParams.get("preserveIds"),
        tenant: request.headers()["x-tenant"],
        body: request.postDataBuffer() ?? Buffer.alloc(0),
      });
      const outcome = options.onImport ? await options.onImport(request, url) : { status: 202, json: importJob };
      if (outcome === "network") {
        await route.abort("connectionreset");
        return;
      }
      if (outcome.json !== undefined) {
        await route.fulfill({ status: outcome.status, json: outcome.json });
      } else {
        await route.fulfill({
          status: outcome.status,
          body: outcome.body ?? "",
        });
      }
      return;
    }

    if (path === "/api/v1/entities/import" && request.method() === "POST") {
      csvImports.push({
        tenant: request.headers()["x-tenant"],
        body: request.postDataBuffer() ?? Buffer.alloc(0),
      });
      await route.fulfill({ status: 204, body: "" });
      return;
    }

    await route.fulfill({ json: [] });
  });

  return { imports, csvImports };
}

test.beforeEach(async ({ context, baseURL }) => {
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
});

test("hosted member sees CSV import but cannot start ZIP restore", async ({ page }) => {
  const { csvImports } = await mockApp(page, { cloud: true, role: "user" });
  await page.goto("/collection/tools");

  await expect(page.getByRole("heading", { name: "CSV import and export" }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Import Inventory" })).toBeVisible();
  await page.getByRole("button", { name: "Import Inventory" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("Import CSV File", { exact: true })).toBeVisible();
  await dialog.locator('input[type="file"]').setInputFiles({
    name: "items.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("HB.name,HB.location\nDrill,Home\n"),
  });
  const submit = dialog.getByRole("button", { name: "Import", exact: true });
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect.poll(() => csvImports.length).toBe(1);
  expect(csvImports[0]!.tenant).toBe(collectionId);
  expect(csvImports[0]!.body.length).toBeGreaterThan(0);
  await expect(page.getByText("Import successful!")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).first().click();
  await expect(dialog).toHaveCount(0);

  await expect(page.getByTestId("restore-section")).toHaveCount(0);
  await expect(page.getByTestId("restore-upload")).toHaveCount(0);
  await expect(page.getByTestId("restore-file-input")).toHaveCount(0);
});

test("hosted owner sees CSV import and default-off ZIP restore", async ({ page }) => {
  await mockApp(page, { cloud: true, role: "owner" });
  await page.goto("/collection/tools");

  await expect(page.getByRole("button", { name: "Import Inventory" })).toBeVisible();
  await expect(page.getByTestId("restore-section")).toBeVisible();
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
  await expect(page.getByTestId("restore-preserve-ids")).not.toBeChecked();
  await expect(page.getByText("Preserve original identifiers", { exact: true })).toBeVisible();
  await expect(page.getByTestId("restore-section")).toContainText(
    "Keeps every original UUID from the archive. If any identifier collides with an existing record, the import fails and all changes are rolled back."
  );
});

test("self-hosted owner still sees ZIP restore and localized copy", async ({ page }) => {
  await mockApp(page, { cloud: false, role: "owner", language: "ru" });
  await page.goto("/collection/tools");

  await expect(page.getByTestId("restore-section")).toBeVisible();
  await expect(page.getByTestId("restore-upload")).toContainText("Загрузка и восстановление");
  await expect(page.getByText("Сохранять исходные идентификаторы", { exact: true })).toBeVisible();
  await expect(page.getByTestId("restore-preserve-ids")).not.toBeChecked();
});

test("restore upload reports loading state and progress until the server responds", async ({ page }) => {
  let releaseUpload!: () => void;
  const gate = new Promise<void>(resolve => {
    releaseUpload = resolve;
  });
  const { imports } = await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: async () => {
      await gate;
      return { status: 202, json: importJob };
    },
  });

  await page.goto("/collection/tools");
  const file = {
    name: "restore.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-restore"),
  };
  await page.getByTestId("restore-file-input").setInputFiles(file);

  const progress = page.getByTestId("restore-progress");
  await expect(progress).toBeVisible();
  await expect(progress).toContainText(/Uploading archive…|Processing upload…/);
  await expect(progress.getByRole("progressbar")).toBeVisible();
  await expect(page.getByTestId("restore-upload")).toBeDisabled();
  await expect(page.getByTestId("restore-preserve-ids")).toBeDisabled();

  releaseUpload();
  await expect(page.getByTestId("restore-status")).toContainText("Restore started");
  await expect(progress).toHaveCount(0);
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
  expect(imports).toHaveLength(1);
  expect(imports[0]!.preserveIds).toBe("false");
  expect(imports[0]!.tenant).toBe(collectionId);
});

test("preserveIds is sent only after the user opts in", async ({ page }) => {
  const { imports } = await mockApp(page, { cloud: true, role: "owner" });
  await page.goto("/collection/tools");

  const checkbox = page.getByTestId("restore-preserve-ids");
  const input = page.getByTestId("restore-file-input");
  await expect(checkbox).not.toBeChecked();

  await input.setInputFiles({
    name: "first.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-first"),
  });
  await expect(page.getByTestId("restore-status")).toContainText("Restore started");
  expect(imports[0]!.preserveIds).toBe("false");

  await checkbox.click();
  await expect(checkbox).toBeChecked();
  await input.setInputFiles({
    name: "second.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-second"),
  });
  await expect.poll(() => imports.length).toBe(2);
  expect(imports[1]!.preserveIds).toBe("true");
  expect(imports[1]!.tenant).toBe(collectionId);
});

test("restore upload explains 413, 409 and network failures", async ({ page }) => {
  const outcomes: ImportOutcome[] = [
    { status: 413, json: { error: "uploaded file exceeds the size limit" } },
    {
      status: 409,
      json: {
        error: "import requires a collection with no user-created items",
      },
    },
    "network",
  ];
  let index = 0;
  await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: () => outcomes[index++]!,
  });
  await page.goto("/collection/tools");

  const input = page.getByTestId("restore-file-input");

  await input.setInputFiles({
    name: "too-large.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-1"),
  });
  await expect(page.getByTestId("restore-error")).toContainText("exceeds the import size limit");
  await expect(page.getByTestId("restore-progress")).toHaveCount(0);

  await input.setInputFiles({
    name: "not-empty.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-2"),
  });
  await expect(page.getByTestId("restore-error")).toContainText("Restore requires a collection with no items");

  await input.setInputFiles({
    name: "offline.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("PK-3"),
  });
  await expect(page.getByTestId("restore-error")).toContainText("Check your network connection");
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
});

test("large ZIP archive is uploaded through the browser without truncation", async ({ page, browserName }) => {
  const marker = Buffer.from("PK\x03\x04large-restore-marker");
  const size = 4 * 1024 * 1024;
  const archive = Buffer.concat([marker, Buffer.alloc(size - marker.length, 0x2a)]);
  let received: Buffer | undefined;
  let resolveImport!: () => void;
  const imported = new Promise<void>(resolve => {
    resolveImport = resolve;
  });
  await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: request => {
      received = request.postDataBuffer() ?? Buffer.alloc(0);
      resolveImport();
      return { status: 202, json: importJob };
    },
  });

  await page.goto("/collection/tools");
  await page.getByTestId("restore-file-input").setInputFiles({
    name: "large-restore.zip",
    mimeType: "application/zip",
    buffer: archive,
  });

  await expect(page.getByTestId("restore-status")).toContainText("Restore started");
  await imported;
  expect(received, "the browser must send the archive").toBeTruthy();
  // Playwright's WebKit route layer exposes only the multipart headers for a
  // streamed File body, so byte-level checks run on Chromium and Firefox.
  if (browserName !== "webkit") {
    expect(received!.length).toBeGreaterThan(size);
    expect(received!.includes(marker)).toBe(true);
  }
});
