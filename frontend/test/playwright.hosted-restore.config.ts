import { defineConfig, devices } from "@playwright/test";

const artifacts = process.env.PLAYWRIGHT_ARTIFACTS ?? "./.hosted-restore-artifacts";

// The restore rehearsal is orchestrated by stand/hosted-restore/run.sh: each
// phase runs one test against the stack currently in place. Trace and video
// stay off because they can contain session cookies.
export default defineConfig({
  testDir: "./e2e",
  testMatch: /hosted-restore\.browser\.spec\.ts/,
  timeout: 15 * 60 * 1000,
  expect: { timeout: 20_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["line"]],
  outputDir: `${artifacts}/playwright`,
  use: {
    baseURL: process.env.E2E_BASE_URL,
    ignoreHTTPSErrors: true,
    screenshot: "only-on-failure",
    trace: "off",
    video: "off",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
