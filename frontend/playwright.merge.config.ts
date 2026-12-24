import { defineConfig } from "@playwright/test";

// Blob reports record the workspace-absolute test directory. Shards run on
// different runners with different checkout paths, so merge-reports needs this
// config to use the merge job's checkout root while keeping test paths valid.
export default defineConfig({
  testDir: "./test/e2e",
});
