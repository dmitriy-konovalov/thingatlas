import { defineConfig, devices } from "@playwright/test";

const artifacts = process.env.PLAYWRIGHT_ARTIFACTS ?? "./.hosted-identity-artifacts";

// The stand owns its isolation: no web server is started here, and the run
// script removes containers and volumes afterwards. Trace and video stay off:
// they can contain session cookies and provider tokens.
export default defineConfig({
  testDir: "./e2e",
  testMatch: /hosted-identity\.browser\.spec\.ts/,
  timeout: 10 * 60 * 1000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["line"]],
  outputDir: `${artifacts}/playwright`,
  use: {
    baseURL: process.env.E2E_BASE_URL,
    // The run generates its own CA; the browser context trusts the whole run
    // instead of installing a system root on the runner.
    ignoreHTTPSErrors: true,
    screenshot: "only-on-failure",
    trace: "off",
    video: "off",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
