import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const collectionId = "4d9d7e2a-6c1f-4a3e-9f0a-2b8c5d1e7a44";
const collection = {
  id: collectionId,
  name: "Family home",
  commercialStatus: "active",
  role: "owner",
};
const closingCollection = {
  id: "8b1c2f4e-5a6d-4c3b-9e8f-1a2b3c4d5e6f",
  name: "Closing home",
  commercialStatus: "active",
  closure: { state: "open" },
  role: "owner",
};

/**
 * Hosted collection creation is available after onboarding. The switcher is
 * the only entry point left once a collection is selected, so these checks
 * mock the hosted API and confirm that the direct path keeps working and that
 * the closed trigger no longer repeats the selected collection's status.
 */
async function mockHostedApp(
  page: Page,
  options: { cloud?: boolean; createStatus?: number; createBody?: Record<string, unknown> } = {}
): Promise<{ creates: Array<Record<string, unknown>> }> {
  const creates: Array<Record<string, unknown>> = [];
  let created: typeof collection | null = null;

  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;

    if (path === "/api/v1/groups" && request.method() === "POST") {
      const status = options.createStatus ?? 201;
      const payload = (options.createBody ?? {
        id: "6f0e5b31-7f5a-4c58-8a51-0e2f4a8d9b12",
        name: "Second home",
      }) as { id: string; name: string };

      creates.push(request.postDataJSON() as Record<string, unknown>);
      if (status < 400) {
        created = { id: payload.id, name: payload.name, commercialStatus: "active", role: "owner" };
      }

      await route.fulfill({ status, json: options.createBody ?? payload });
      return;
    }

    const responses: Record<string, unknown> = {
      "/api/v1/status": {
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
      "/api/v1/users/self": {
        item: {
          name: "Test",
          email: "test@example.com",
          defaultGroupId: collectionId,
        },
      },
      "/api/v1/users/self/settings": { item: { language: "en" } },
      "/api/v1/groups/all": created ? [collection, closingCollection, created] : [collection, closingCollection],
    };

    await route.fulfill({ json: responses[path] ?? [] });
  });

  return { creates };
}

// The production build registers a PWA service worker. WebKit routes requests
// from it past page.route, which lets mocked API calls reach the real backend.
test.use({ serviceWorkers: "block" });

test.describe("signed in to the hosted app", () => {
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  });

  test("opens collection creation directly from the switcher after selecting a collection", async ({ page }) => {
    await mockHostedApp(page);
    await page.goto("/profile");

    const trigger = page.getByRole("combobox", { name: "Select Collection" });
    await expect(trigger).toContainText("Family home");

    // The closed trigger carries the selected name only; status stays in the list.
    await expect(trigger.getByTestId("collection-status-badge")).toHaveCount(0);

    await trigger.click();
    await expect(page.getByRole("option", { name: "Family home" }).getByTestId("collection-status-badge")).toHaveCount(
      1
    );
    await expect(
      page.getByRole("option", { name: "Closing home" }).getByTestId("collection-status-badge")
    ).toHaveAttribute("title", "Closing");
    await page.getByRole("option", { name: "Create New Collection" }).click();

    const dialog = page.getByRole("dialog", { name: "Create Collection" });
    await expect(dialog).toBeVisible();

    // Closing and opening again must not depend on the onboarding screen.
    await dialog.getByRole("button", { name: "Close" }).click();
    await expect(dialog).toBeHidden();

    await trigger.click();
    await page.getByRole("option", { name: "Create New Collection" }).click();
    await expect(dialog).toBeVisible();
  });

  test("creates a collection through the existing form when the right allows it", async ({ page }) => {
    const { creates } = await mockHostedApp(page);
    await page.goto("/profile");

    await page.getByRole("combobox", { name: "Select Collection" }).click();
    await page.getByRole("option", { name: "Create New Collection" }).click();

    const dialog = page.getByRole("dialog", { name: "Create Collection" });
    await dialog.getByRole("textbox", { name: "Collection Name" }).fill("Second home");
    await Promise.all([
      page.waitForResponse(
        response => new URL(response.url()).pathname === "/api/v1/groups" && response.request().method() === "POST"
      ),
      dialog.getByRole("button", { name: "Create", exact: true }).click(),
    ]);

    expect(creates).toEqual([{ name: "Second home" }]);
    await expect(page.getByRole("combobox", { name: "Select Collection" })).toContainText("Second home");
  });

  test("keeps collection creation on the self-hosted switcher", async ({ page }) => {
    await mockHostedApp(page, { cloud: false });
    await page.goto("/profile");

    await page.getByRole("combobox", { name: "Select Collection" }).click();
    await page.getByRole("option", { name: "Create New Collection" }).click();

    await expect(page.getByRole("dialog", { name: "Create Collection" })).toBeVisible();
  });

  const refusals = [
    {
      code: "collectionSlotLimitReached",
      message: "The collection limit has been reached. Delete an existing collection before creating a new one.",
    },
    {
      code: "collectionUnavailable",
      message:
        "Ordinary use is currently unavailable. Reload the page or ask the collection owner to check the commercial status.",
    },
  ];

  for (const refusal of refusals) {
    test(`keeps the ${refusal.code} refusal when creation starts from the switcher`, async ({ page }) => {
      await mockHostedApp(page, {
        createStatus: 403,
        createBody: { code: refusal.code, message: refusal.message },
      });
      await page.goto("/profile");

      const trigger = page.getByRole("combobox", { name: "Select Collection" });
      await trigger.click();
      await page.getByRole("option", { name: "Create New Collection" }).click();

      const dialog = page.getByRole("dialog", { name: "Create Collection" });
      await dialog.getByRole("textbox", { name: "Collection Name" }).fill("Second home");
      await dialog.getByRole("button", { name: "Create", exact: true }).click();

      await expect(page.getByText(refusal.message)).toBeVisible();
      await expect(dialog).toBeVisible();

      // The refused collection never reaches the switcher.
      await dialog.getByRole("button", { name: "Close" }).click();
      await trigger.click();
      await expect(page.getByRole("option", { name: "Family home" })).toBeVisible();
      await expect(page.getByRole("option", { name: "Second home" })).toHaveCount(0);
    });
  }
});
