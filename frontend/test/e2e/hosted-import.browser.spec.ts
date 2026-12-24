import { Buffer } from "node:buffer";
import { expect, test } from "@playwright/test";
import type { Page, Request } from "@playwright/test";
import type { CollectionExport } from "../../lib/api/classes/backups";

test.use({ serviceWorkers: "block" });

const collectionId = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const importJob: CollectionExport = {
  id: "11111111-1111-4111-8111-111111111111",
  createdAt: "2026-12-20T10:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  groupId: collectionId,
  kind: "import",
  status: "pending",
  progress: 0,
  sizeBytes: 0,
  preserveIds: false,
  appKeyId: "",
  artifactPath: "",
  error: "",
  sessionId: "",
};

type ImportOutcome = { status: number; json?: unknown; body?: string } | "network";

type MockOptions = {
  cloud?: boolean;
  role?: "owner" | "user";
  language?: "en" | "ru";
  onImport?: (request: Request, url: URL) => ImportOutcome | Promise<ImportOutcome>;
  listJobs?: () => CollectionExport[];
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
      const tenant = request.headers()["x-tenant"];
      const items = !tenant || tenant === collectionId ? (options.listJobs?.() ?? []) : [];
      await route.fulfill({ json: { items } });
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

async function chooseRestoreFile(page: Page, name = "restore.zip", buffer = Buffer.from("PK-restore")) {
  await page.getByTestId("restore-file-input").setInputFiles({
    name,
    mimeType: "application/zip",
    buffer,
  });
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

test("hosted owner chooses a ZIP archive, reviews options, and confirms before upload", async ({ page }) => {
  const { imports } = await mockApp(page, { cloud: true, role: "owner" });
  await page.goto("/collection/tools");

  await expect(page.getByRole("button", { name: "Import Inventory" })).toBeVisible();
  await expect(page.getByTestId("restore-section")).toBeVisible();
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
  await expect(page.getByTestId("restore-upload")).toContainText("Choose ZIP archive");
  await expect(page.getByTestId("restore-confirm-panel")).toHaveCount(0);
  await expect(page.getByTestId("restore-preserve-ids")).toHaveCount(0);

  await chooseRestoreFile(page, "home-export.zip");
  await expect(page.getByTestId("restore-confirm-panel")).toBeVisible();
  await expect(page.getByTestId("restore-selected-file")).toContainText("home-export.zip");
  await expect(page.getByTestId("restore-preserve-ids")).not.toBeChecked();
  await expect(page.getByText("Preserve original identifiers", { exact: true })).toBeVisible();
  await expect(page.getByTestId("restore-confirm")).toContainText("Restore collection");
  expect(imports, "selecting a file must not upload it").toHaveLength(0);

  await page.getByTestId("restore-clear-selection").click();
  await expect(page.getByTestId("restore-confirm-panel")).toHaveCount(0);
  await expect(page.getByTestId("restore-upload")).toContainText("Choose ZIP archive");
  expect(imports).toHaveLength(0);
});

test("self-hosted owner still sees ZIP restore and localized copy", async ({ page }) => {
  await mockApp(page, { cloud: false, role: "owner", language: "ru" });
  await page.goto("/collection/tools");

  await expect(page.getByTestId("restore-section")).toBeVisible();
  await expect(page.getByTestId("restore-upload")).toContainText("Выбрать ZIP-архив");
  await chooseRestoreFile(page, "backup.zip");
  await expect(page.getByTestId("restore-confirm-panel")).toBeVisible();
  await expect(page.getByText("Проверьте параметры восстановления", { exact: true })).toBeVisible();
  await expect(page.getByText("Сохранять исходные идентификаторы", { exact: true })).toBeVisible();
  await expect(page.getByTestId("restore-confirm")).toContainText("Восстановить коллекцию");
  await expect(page.getByTestId("restore-preserve-ids")).not.toBeChecked();
});

test("restore upload reports loading state and single-color progress until the server responds", async ({ page }) => {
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
  await chooseRestoreFile(page);
  await expect(page.getByTestId("restore-confirm-panel")).toBeVisible();
  expect(imports).toHaveLength(0);

  await page.getByTestId("restore-confirm").click();
  const progress = page.getByTestId("restore-progress");
  await expect(progress).toBeVisible();
  await expect(progress).toContainText(/Uploading archive…|Processing upload…/);
  const progressBar = progress.getByRole("progressbar");
  await expect(progressBar).toBeVisible();
  await expect(progressBar).toHaveClass(/bg-primary\/15/);
  await expect(progressBar).not.toHaveClass(/bg-secondary/);
  const indicator = progressBar.locator(":scope > div");
  await expect(indicator).toHaveClass(/bg-primary/);
  await expect(indicator).not.toHaveClass(/bg-(?:red|yellow|green)-500/);
  await expect(page.getByTestId("restore-upload")).toBeDisabled();
  await expect(page.getByTestId("restore-confirm")).toHaveCount(0);

  releaseUpload();
  await expect(page.getByTestId("restore-job")).toBeVisible();
  await expect(page.getByTestId("restore-job-status")).toHaveText("Queued");
  await expect(progress).toHaveCount(0);
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
  await expect(page.getByTestId("restore-upload")).toContainText("Choose ZIP archive");
  expect(imports).toHaveLength(1);
  expect(imports[0]!.preserveIds).toBe("false");
  expect(imports[0]!.tenant).toBe(collectionId);
});

test("restore progress fill stays visible against its track in the hosted Atlas theme", async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("homebox/preferences/location", JSON.stringify({ theme: "atlas" }));
  });
  let releaseUpload!: () => void;
  const gate = new Promise<void>(resolve => {
    releaseUpload = resolve;
  });
  await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: async () => {
      await gate;
      return { status: 202, json: importJob };
    },
  });

  await page.goto("/collection/tools");
  await expect(page.locator("html")).toHaveClass(/theme-atlas/);
  await chooseRestoreFile(page, "atlas.zip");
  await page.getByTestId("restore-confirm").click();

  const progress = page.getByTestId("restore-progress");
  await expect(progress.getByRole("progressbar")).toHaveClass(/bg-primary\/15/);
  const contrast = await progress.evaluate(element => {
    const root = element.querySelector('[role="progressbar"]') as HTMLElement;
    const fill = root.firstElementChild as HTMLElement;
    const parse = (value: string) => {
      const parts = value.match(/[\d.]+/g)?.map(Number) ?? [];
      return { r: parts[0] ?? 0, g: parts[1] ?? 0, b: parts[2] ?? 0, a: parts[3] ?? 1 };
    };
    const blend = (foreground: ReturnType<typeof parse>, background: ReturnType<typeof parse>) => ({
      r: foreground.r * foreground.a + background.r * (1 - foreground.a),
      g: foreground.g * foreground.a + background.g * (1 - foreground.a),
      b: foreground.b * foreground.a + background.b * (1 - foreground.a),
    });
    const luminance = (color: { r: number; g: number; b: number }) => {
      const channel = (value: number) => {
        const normalized = value / 255;
        return normalized <= 0.03928 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * channel(color.r) + 0.7152 * channel(color.g) + 0.0722 * channel(color.b);
    };
    const card = parse(getComputedStyle(element).backgroundColor);
    const track = blend(parse(getComputedStyle(root).backgroundColor), card);
    const indicator = blend(parse(getComputedStyle(fill).backgroundColor), card);
    const lighter = Math.max(luminance(track), luminance(indicator));
    const darker = Math.min(luminance(track), luminance(indicator));
    return (lighter + 0.05) / (darker + 0.05);
  });
  expect(contrast).toBeGreaterThan(2.5);

  releaseUpload();
  await expect(page.getByTestId("restore-job")).toBeVisible();
});

test("preserveIds can be checked during review and is sent only after confirmation", async ({ page }) => {
  const { imports } = await mockApp(page, { cloud: true, role: "owner" });
  await page.goto("/collection/tools");

  const checkbox = page.getByTestId("restore-preserve-ids");
  await chooseRestoreFile(page, "first.zip");
  await expect(checkbox).not.toBeChecked();
  expect(imports).toHaveLength(0);

  await page.getByTestId("restore-confirm").click();
  await expect.poll(() => imports.length).toBe(1);
  expect(imports[0]!.preserveIds).toBe("false");
  await expect(page.getByTestId("restore-job")).toBeVisible();
  await expect(page.getByTestId("restore-confirm-panel")).toHaveCount(0);

  await chooseRestoreFile(page, "second.zip");
  await expect(checkbox).not.toBeChecked();
  expect(imports).toHaveLength(1);
  await checkbox.click();
  await expect(checkbox).toBeChecked();
  await page.getByTestId("restore-confirm").click();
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

  await chooseRestoreFile(page, "too-large.zip", Buffer.from("PK-1"));
  await page.getByTestId("restore-confirm").click();
  await expect(page.getByTestId("restore-error")).toContainText("exceeds the import size limit");
  await expect(page.getByTestId("restore-progress")).toHaveCount(0);

  await chooseRestoreFile(page, "not-empty.zip", Buffer.from("PK-2"));
  await page.getByTestId("restore-confirm").click();
  await expect(page.getByTestId("restore-error")).toContainText("Restore requires a collection with no items");

  await chooseRestoreFile(page, "offline.zip", Buffer.from("PK-3"));
  await page.getByTestId("restore-confirm").click();
  await expect(page.getByTestId("restore-error")).toContainText("Check your network connection");
  await expect(page.getByTestId("restore-upload")).toBeEnabled();
});

test("backup table lists only export jobs and never shows completed imports as backups", async ({ page }) => {
  const exportRow: CollectionExport = {
    ...importJob,
    id: "22222222-2222-4222-8222-222222222222",
    kind: "export",
    status: "completed",
    progress: 100,
    sizeBytes: 2048,
    createdAt: "2026-12-20T09:00:00Z",
  };
  const completedImport: CollectionExport = {
    ...importJob,
    id: "33333333-3333-4333-8333-333333333333",
    kind: "import",
    status: "completed",
    progress: 100,
    sizeBytes: 4096,
    createdAt: "2026-12-20T10:00:00Z",
  };
  await mockApp(page, {
    cloud: true,
    role: "owner",
    listJobs: () => [completedImport, exportRow],
  });

  await page.goto("/collection/tools");
  const table = page.locator("table");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  await expect(table).toContainText("2.0 KB");
  await expect(table).not.toContainText("4.0 KB");
  await expect(table.getByRole("link", { name: "Download" })).toHaveCount(1);
  await expect(page.getByTestId("restore-job")).toHaveCount(0);
});

test("import progress reaches 100% and completed without reloading the page", async ({ page }) => {
  let importStarted = false;
  let listCalls = 0;
  const stages = [
    { ...importJob, status: "pending", progress: 0 },
    { ...importJob, status: "running", progress: 35 },
    { ...importJob, status: "running", progress: 85 },
    { ...importJob, status: "completed", progress: 100, sizeBytes: 1024 },
  ];
  await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: () => {
      importStarted = true;
      return { status: 202, json: importJob };
    },
    listJobs: () => {
      if (!importStarted) {
        return [];
      }
      return [stages[Math.min(listCalls++, stages.length - 1)]!];
    },
  });

  await page.goto("/collection/tools");
  await chooseRestoreFile(page, "progress.zip");
  await page.getByTestId("restore-confirm").click();

  const job = page.getByTestId("restore-job");
  await expect(job).toBeVisible();
  await expect(job.getByTestId("restore-job-progress")).toHaveClass(/bg-primary\/15/);
  await expect(job.getByTestId("restore-job-status")).toHaveText("Restore completed", { timeout: 10000 });
  await expect(job.getByTestId("restore-job-progress")).toHaveAttribute("aria-valuenow", "100");
  await expect(job.getByTestId("restore-job-hint")).toContainText("Refresh the page");
  await expect(job.getByTestId("restore-job-refresh")).toBeVisible();
  await expect(job.getByTestId("restore-job-percent")).toHaveText("100%");
  await expect(page.locator("table")).toHaveCount(0);
});

test("restore job shows running progress and failure without reloading the page", async ({ page }) => {
  let importStarted = false;
  let current: CollectionExport = importJob;
  await mockApp(page, {
    cloud: true,
    role: "owner",
    onImport: () => {
      importStarted = true;
      return { status: 202, json: importJob };
    },
    listJobs: () => (importStarted ? [current] : []),
  });

  await page.goto("/collection/tools");
  await chooseRestoreFile(page, "failing.zip");
  await page.getByTestId("restore-confirm").click();

  const job = page.getByTestId("restore-job");
  await expect(job.getByTestId("restore-job-status")).toHaveText("Queued");

  current = { ...importJob, status: "running", progress: 40 };
  await expect(job.getByTestId("restore-job-status")).toHaveText("Restoring archive…", { timeout: 5000 });
  await expect(job.getByTestId("restore-job-percent")).toHaveText("40%");
  await expect(job.getByTestId("restore-job-progress")).toHaveAttribute("aria-valuenow", "40");

  current = { ...importJob, status: "failed", progress: 40, error: "import failed" };
  await expect(job.getByTestId("restore-job-status")).toHaveText("Restore failed", { timeout: 5000 });
  await expect(job.getByTestId("restore-job-hint")).toContainText("rolled back");
  await expect(job.getByTestId("restore-job-progress")).toHaveCount(0);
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
  await chooseRestoreFile(page, "large-restore.zip", archive);
  await page.getByTestId("restore-confirm").click();

  await expect(page.getByTestId("restore-job")).toBeVisible();
  await imported;
  expect(received, "the browser must send the archive").toBeTruthy();
  // Playwright's WebKit route layer exposes only the multipart headers for a
  // streamed File body, so byte-level checks run on Chromium and Firefox.
  if (browserName !== "webkit") {
    expect(received!.length).toBeGreaterThan(size);
    expect(received!.includes(marker)).toBe(true);
  }
});
