import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const collectionA = "9dfb0f74-932e-4ff7-b575-bf078b096131";
const collectionB = "3ac16a4e-75a6-4b4f-8d8e-8d8fc9fbc5fa";
const existingKeyId = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";

type AppKey = {
  id: string;
  userId: string;
  name: string;
  createdAt: string;
  expiresAt: string | null;
  lastUsedAt: string | null;
  collections: Array<{ collectionId: string; access: "read" | "write" }>;
};

test.use({ serviceWorkers: "block" });

async function mockApp(page: Page) {
  let keys: AppKey[] = [
    {
      id: existingKeyId,
      userId: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10",
      name: "Existing script",
      createdAt: "2026-12-01T10:00:00Z",
      expiresAt: "2027-01-01T10:00:00Z",
      lastUsedAt: null,
      collections: [
        { collectionId: collectionA, access: "read" },
        { collectionId: collectionB, access: "write" },
      ],
    },
  ];
  const createdPayloads: Array<Record<string, unknown>> = [];
  const deletedIDs: string[] = [];

  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;

    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: true,
          allowRegistration: false,
          build: { version: "v0.0.0", commit: "test", buildTime: "2026-12-10T00:00:00Z" },
          demo: false,
          health: true,
          labelPrinting: false,
          latest: { version: "v0.0.0", date: "2026-12-10T00:00:00Z" },
          message: "",
          oidc: { enabled: true, allowLocal: false, autoRedirect: false },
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
            defaultGroupId: collectionA,
          },
        },
      });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "en" } } });
      return;
    }
    if (path === "/api/v1/users/self/commercial-usage") {
      await route.fulfill({
        json: {
          item: {
            limitsActive: true,
            collectionPlaces: { used: 2, limit: 3 },
            items: { used: 0, limit: 0 },
            attachmentBytes: { used: 0, limit: 0 },
          },
        },
      });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({
        json: [
          { id: collectionA, name: "My collection", role: "owner", commercialStatus: "active" },
          { id: collectionB, name: "Shared collection", role: "user", commercialStatus: "active" },
        ],
      });
      return;
    }
    if (path === "/api/v1/users/self/app-keys" && request.method() === "GET") {
      await route.fulfill({ json: keys });
      return;
    }
    if (path === "/api/v1/users/self/app-keys" && request.method() === "POST") {
      const payload = request.postDataJSON() as Record<string, unknown>;
      createdPayloads.push(payload);
      const created: AppKey & { token: string } = {
        id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
        userId: "0d2feb10-2b57-4d6a-8e4e-3e6d6f6c2a10",
        name: String(payload.name),
        createdAt: "2026-12-18T12:00:00Z",
        expiresAt: null,
        lastUsedAt: null,
        collections: (payload.collections as Array<{ collectionId: string; access: "read" | "write" }>).map(c => ({
          collectionId: c.collectionId,
          access: c.access,
        })),
        token: "hb_once_shown_secret",
      };
      const { token, ...metadata } = created;
      keys = [metadata, ...keys];
      await route.fulfill({ status: 201, json: created });
      return;
    }
    const deleteMatch = path.match(/^\/api\/v1\/users\/self\/app-keys\/([^/]+)$/);
    if (deleteMatch && request.method() === "DELETE") {
      deletedIDs.push(deleteMatch[1]!);
      keys = keys.filter(key => key.id !== deleteMatch[1]);
      await route.fulfill({ status: 204, body: "" });
      return;
    }
    await route.fulfill({ json: [] });
  });

  return { createdPayloads, deletedIDs };
}

test.beforeEach(async ({ context, baseURL }) => {
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
});

test("hosted profile creates, scopes, shows once and revokes App keys", async ({ page }) => {
  const { createdPayloads, deletedIDs } = await mockApp(page);
  await page.goto("/profile");

  const card = page.getByText("App Keys", { exact: true }).locator("xpath=ancestor::*[@data-card][1]");
  await expect(card).toBeVisible();
  await expect(card.getByText("Existing script", { exact: true })).toBeVisible();
  await expect(card.getByText("My collection · Read", { exact: true })).toBeVisible();
  await expect(card.getByText("Shared collection · Write", { exact: true })).toBeVisible();

  await page.getByTestId("create-app-key").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("Create App Key", { exact: true })).toBeVisible();
  await dialog.getByLabel("Name").fill("Backup script");

  const rows = dialog.locator("div.space-y-2 > div.rounded-md.border");
  await expect(rows).toHaveCount(2);
  await rows.nth(0).getByRole("checkbox").check();
  await rows.nth(1).getByRole("checkbox").check();
  await rows.nth(1).locator("select").selectOption("write");
  await dialog.getByRole("button", { name: "Create" }).click();

  const result = page.getByRole("dialog");
  await expect(result.getByText("Your new API key", { exact: true })).toBeVisible();
  const tokenInput = result.locator("input[readonly]");
  await expect(tokenInput).toHaveValue("hb_once_shown_secret");
  await result.getByRole("button", { name: "Close" }).first().click();
  await expect(page.getByText("hb_once_shown_secret")).toHaveCount(0);

  expect(createdPayloads).toHaveLength(1);
  expect(createdPayloads[0]).toMatchObject({
    name: "Backup script",
    noExpiration: false,
    collections: [
      { collectionId: collectionA, groupId: collectionA, access: "read" },
      { collectionId: collectionB, groupId: collectionB, access: "write" },
    ],
  });
  expect(createdPayloads[0]).not.toHaveProperty("expiresAt");
  await expect(page.getByTestId("app-key-bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")).toContainText("Backup script");

  // A second key can explicitly have no expiration.
  await page.getByTestId("create-app-key").click();
  await dialog.getByLabel("Name").fill("Forever");
  await dialog.getByText("No expiration", { exact: true }).click();
  await dialog.locator("div.space-y-2 > div.rounded-md.border").nth(0).getByRole("checkbox").check();
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(page.getByRole("dialog").locator("input[readonly]")).toHaveValue("hb_once_shown_secret");
  await page.getByRole("dialog").getByRole("button", { name: "Close" }).first().click();
  expect(createdPayloads[1]).toMatchObject({ name: "Forever", noExpiration: true });
  expect(createdPayloads[1]).not.toHaveProperty("expiresAt");

  // Revoking an existing key asks for confirmation and removes it from the list.
  await page.getByTestId(`revoke-app-key-${existingKeyId}`).click();
  const confirmation = page.getByRole("alertdialog");
  await expect(confirmation).toBeVisible();
  await confirmation.getByRole("button", { name: "Confirm" }).click();
  await expect(page.getByTestId(`app-key-${existingKeyId}`)).toHaveCount(0);
  expect(deletedIDs).toEqual([existingKeyId]);
});

test("self-hosted profile keeps its API keys section and never requests App keys", async ({ page }) => {
  let appKeyRequests = 0;
  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;
    if (path.startsWith("/api/v1/users/self/app-keys")) {
      appKeyRequests += 1;
    }
    if (path === "/api/v1/status") {
      await route.fulfill({
        json: {
          cloud: false,
          allowRegistration: false,
          build: {},
          demo: false,
          health: true,
          labelPrinting: false,
          latest: {},
          message: "",
          oidc: { enabled: false, allowLocal: true },
          title: "ThingAtlas",
          versions: [],
        },
      });
      return;
    }
    if (path === "/api/v1/users/self") {
      await route.fulfill({ json: { item: { id: "u", name: "Owner", email: "owner@example.test" } } });
      return;
    }
    if (path === "/api/v1/users/self/settings") {
      await route.fulfill({ json: { item: { language: "en" } } });
      return;
    }
    if (path === "/api/v1/groups/all") {
      await route.fulfill({ json: [] });
      return;
    }
    await route.fulfill({ json: [] });
  });
  await page.goto("/profile");
  await expect(page.getByText("API Keys", { exact: true })).toBeVisible();
  await expect(page.getByText("App Keys", { exact: true })).toHaveCount(0);
  expect(appKeyRequests).toBe(0);
});
