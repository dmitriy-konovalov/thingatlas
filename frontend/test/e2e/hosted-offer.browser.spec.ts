import { expect, test } from "@playwright/test";

/**
 * Hosted deployment browser check.
 *
 * Run against the PostgreSQL/HTTPS stand in `stand/hosted-pilot` with
 * `stand/hosted-pilot/run-browser-check.sh`. It deliberately does not exercise
 * the commercial delivery or collection creation flow; those are covered by
 * the Go API tests. This scenario keeps the AGPL Corresponding Source offer
 * verified in the real browser and over the deployed TLS boundary.
 */

const baseURL = process.env.E2E_BASE_URL ?? "https://localhost:8543";

test.use({ baseURL, ignoreHTTPSErrors: true });

test("the deployed build offers its exact Corresponding Source", async ({ page }) => {
  const status = (await (await page.request.get("/api/v1/status")).json()) as {
    cloud?: boolean;
    build: { version: string; commit: string };
    correspondingSource?: { url: string; version: string; commit: string };
  };

  expect(status.cloud).toBe(true);
  expect(status.build.commit).toBeTruthy();
  expect(status.correspondingSource?.commit).toBe(status.build.commit);
  expect(status.correspondingSource?.version).toBe(status.build.version);
  expect(status.correspondingSource?.url).toContain(status.build.commit);

  await page.goto("/");
  await expect(page.getByTestId("corresponding-source")).toBeVisible();
  await expect(page.getByTestId("corresponding-source-link")).toHaveAttribute("href", status.correspondingSource!.url);

  // The anonymous sign-in screen of the client product keeps no upstream
  // community links or build diagnostics.
  for (const upstream of [
    "https://github.com/sysadminsmedia/homebox",
    "https://noc.social/@sysadminszone",
    "https://discord.gg/aY4DCkpNA9",
  ]) {
    await expect(page.locator(`a[href="${upstream}"]`), `no upstream link to ${upstream}`).toHaveCount(0);
  }
  await expect(page.locator("footer"), "no build footer on the hosted sign-in screen").toHaveCount(0);
});
