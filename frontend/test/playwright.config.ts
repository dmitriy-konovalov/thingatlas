import { defineConfig, devices } from "@playwright/test";
import { fileURLToPath } from "node:url";

const standaloneStandTests = [
  "**/hosted-offer.browser.spec.ts",
  "**/hosted-identity.browser.spec.ts",
  "**/hosted-restore.browser.spec.ts",
  "**/pilot-readiness.browser.spec.ts",
];

const mobileOnlyTests = [
  "**/mobile-header.browser.spec.ts",
  "**/mobile-items-dock.browser.spec.ts",
  "**/mobile-template.browser.spec.ts",
];

const excludedFromDesktopProjects = [...standaloneStandTests, ...mobileOnlyTests];

export default defineConfig({
  testDir: "./e2e",
  // These checks need their own Compose stands and are run through their
  // dedicated configs: stand/hosted-pilot for the offer and
  // stand/hosted-identity for session revocation.
  testIgnore: standaloneStandTests,
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 1,
  reporter: process.env.CI ? "blob" : "html",
  use: {
    baseURL: process.env.E2E_BASE_URL || "http://localhost:3000",
    trace: "on-all-retries",
    video: "retry-with-video",
  },
  projects: [
    {
      name: "chromium",
      testIgnore: excludedFromDesktopProjects,
      use: { ...devices["Desktop Chrome"] },
    },
    {
      name: "firefox",
      testIgnore: excludedFromDesktopProjects,
      use: { ...devices["Desktop Firefox"] },
    },
    {
      name: "webkit",
      testIgnore: excludedFromDesktopProjects,
      use: { ...devices["Desktop Safari"] },
    },
    {
      // Phones need the touch viewport, mobile user agent, and WebKit engine
      // together; a desktop WebKit viewport alone does not reproduce Safari.
      name: "iphone-webkit",
      testMatch: mobileOnlyTests,
      use: { ...devices["iPhone 13"] },
    },
  ],
  globalTeardown: fileURLToPath(new URL("./playwright.teardown.ts", import.meta.url)),
});
