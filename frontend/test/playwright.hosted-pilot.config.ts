import { defineConfig } from "@playwright/test";
import baseConfig from "./playwright.config";

// The regular E2E suite runs against the self-hosted test server and ignores
// this scenario. run-acceptance.sh uses this config to run it against the
// PostgreSQL/HTTPS stand in stand/hosted-pilot.
export default defineConfig({
  ...baseConfig,
  testIgnore: [],
  testMatch: "**/hosted-pilot.browser.spec.ts",
  retries: 0,
});
