import { defineConfig, devices } from "@playwright/test";

const artifacts = process.env.PLAYWRIGHT_ARTIFACTS ?? "./.hosted-readiness-artifacts";

// The readiness run owns its stack: no web server, no shared volumes. Trace and
// video stay off because they can contain session cookies and provider tokens.
export default defineConfig({
  testDir: "./e2e",
  testMatch: /pilot-readiness\.browser\.spec\.ts/,
  timeout: 10 * 60 * 1000,
  expect: { timeout: 15_000 },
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
