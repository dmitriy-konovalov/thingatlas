import { defineConfig } from "@playwright/test";
import baseConfig from "./playwright.config";

// The regular E2E suite runs against the self-hosted test server and ignores
// this scenario. run-browser-check.sh uses this config against the
// PostgreSQL/HTTPS stand in stand/hosted-pilot.
export default defineConfig({
  ...baseConfig,
  testIgnore: [],
  testMatch: "**/hosted-offer.browser.spec.ts",
  retries: 0,
});
