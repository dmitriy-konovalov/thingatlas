import { expect, test, type Page } from "@playwright/test";

// The PWA service worker can bypass page.route, letting the real backend sign
// out the mocked profile. WebKit routes those requests past the mock, so block
// service workers for this scenario.
test.use({ serviceWorkers: "block" });

async function loginAsDemo(page: Page) {
  await page.goto("/home");
  await expect(page).toHaveURL("/");
  await page.fill("input[type='text']", "demo@example.com");
  await page.fill("input[type='password']", "demodemo");
  await page.click("button[type='submit']");
  await expect(page).toHaveURL("/home");
}

test("valid login", async ({ page }) => {
  await loginAsDemo(page);
});

test("self-hosted profile keeps the name greeting and local password form", async ({ page, context, baseURL }) => {
  // The real login cannot be used here: the plain-HTTP E2E server sets auth
  // cookies with Domain=localhost, which WebKit drops. Mock the signed-in
  // account instead, as the other self-hosted UI scenarios do.
  await context.addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  await page.route("**/api/v1/**", route => route.fulfill({ json: [] }));
  await page.route("**/api/v1/status", route =>
    route.fulfill({
      json: {
        health: true,
        versions: [],
        title: "Homebox",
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
    })
  );
  await page.route("**/api/v1/users/self", route =>
    route.fulfill({
      json: {
        item: {
          id: "00000000-0000-4000-8000-000000000001",
          name: "Demo",
          email: "demo@example.com",
          defaultGroupId: "00000000-0000-4000-8000-000000000002",
        },
      },
    })
  );
  await page.route("**/api/v1/users/self/settings", route => route.fulfill({ json: { item: { language: "en" } } }));
  await page.route("**/api/v1/users/self/api-keys", route => route.fulfill({ json: [] }));

  await page.goto("/profile");

  // Self-host has no cabinet, so the sidebar keeps the greeting with the
  // local profile name and never links to an account screen.
  await expect(page.getByText("Welcome, Demo")).toBeVisible();
  await expect(page.getByTestId("cabinet-home-link")).toHaveCount(0);
  await expect(page.getByTestId("cabinet-password-link")).toHaveCount(0);

  // A local password change stays available through the existing form.
  await page.getByTestId("local-password-change").click();
  await expect(page.locator("#current-password")).toBeVisible();
  await expect(page.locator("#new-password")).toBeVisible();
});

test("invalid login", async ({ page }) => {
  await page.goto("/home");
  await expect(page).toHaveURL("/");
  await page.fill("input[type='text']", "dummy@example.com");
  await page.fill("input[type='password']", "dummy");
  await page.click("button[type='submit']");
  await page.waitForTimeout(500);
  await expect(page.locator("div[class*='login-error']").first()).toHaveText("Invalid email or password");
  await expect(page).toHaveURL("/");
});

test("registration", async ({ page }) => {
  test.slow();
  // Each attempt needs a fresh address: the projects and workers share one
  // backend, so a fixed address makes parallel runs collide and retries
  // start against an account created by the previous attempt.
  const email = `register-${Date.now()}-${Math.random().toString(36).slice(2, 8)}@example.com`;
  // Register a new user
  await page.goto("/home");
  await expect(page).toHaveURL("/");
  await page.getByTestId("register-button").click();

  await page.waitForTimeout(1000);

  await page.getByTestId("email-input").locator("input").fill(email);
  await page.getByTestId("name-input").locator("input").fill("Test User");
  await page.getByTestId("password-input").locator("input").fill("ThisIsAStrongDemoPass");
  await page.getByTestId("confirm-register-button").click();
  await expect(page.getByText("User registered").first()).toBeVisible();
  await expect(page).toHaveURL("/");

  // Try to register the same user again (it should fail)
  await page.goto("/home");
  await expect(page).toHaveURL("/");
  await page.getByTestId("register-button").click();
  await page.getByTestId("email-input").locator("input").fill(email);
  await page.getByTestId("name-input").locator("input").fill("Test User");
  await page.getByTestId("password-input").locator("input").fill("ThisIsAStrongDemoPass");
  await page.getByTestId("confirm-register-button").click();
  await expect(page).toHaveURL("/");
  await page.waitForTimeout(500);
  await expect(page.locator("div[class*='login-error']").first()).toHaveText("Problem registering user");
});
