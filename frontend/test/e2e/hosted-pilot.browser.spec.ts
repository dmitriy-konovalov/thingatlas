import { readFileSync, writeFileSync } from "node:fs";
import { connect } from "node:tls";
import { expect, request as apiRequest, test, type APIRequestContext, type Page } from "@playwright/test";

/**
 * End-to-end acceptance for the hosted pilot (issue #10).
 *
 * Run against the stand in `stand/hosted-pilot`: PostgreSQL, Caddy with a real
 * TLS boundary, Mailpit as the SMTP relay and the application in cloud mode.
 * `run-acceptance.sh` executes the phase tagged `@before-restart`, restarts the
 * application, then executes `@after-restart`.
 */

const baseURL = process.env.E2E_BASE_URL ?? "https://localhost:8543";
const mailpitURL = process.env.HOSTED_PILOT_MAILPIT_URL ?? "http://localhost:8125";
const serviceToken = process.env.HOSTED_PILOT_SERVICE_TOKEN ?? "";
const ownerEmail = process.env.HOSTED_PILOT_OWNER_EMAIL ?? "owner@example.test";
const ownerName = process.env.HOSTED_PILOT_OWNER_NAME ?? "Pilot Owner";
const ownerPassword = process.env.HOSTED_PILOT_OWNER_PASSWORD ?? "Pilot-Owner-2026!";
const operationId = process.env.HOSTED_PILOT_OPERATION_ID ?? "acceptance-household";
const stateFile = process.env.HOSTED_PILOT_STATE_FILE;

test.use({ baseURL, ignoreHTTPSErrors: true });

// The scenario consumes a one-time owner invitation and mutates one collection.
// A retry would replay the same consumed invitation, so a failure must be
// investigated against a freshly reset stand instead.
test.describe.configure({ retries: 0 });

async function serviceClient(): Promise<APIRequestContext> {
  return apiRequest.newContext({
    baseURL,
    ignoreHTTPSErrors: true,
    extraHTTPHeaders: { Authorization: `Bearer ${serviceToken}` },
  });
}

async function provision(service: APIRequestContext): Promise<string> {
  const response = await service.post("/api/service/v1/collections", {
    data: { operationId, name: "First household", ownerEmail },
  });
  expect(response.status(), await response.text()).toBe(200);
  const body = (await response.json()) as { collectionId?: string };
  expect(body.collectionId).toMatch(/^[0-9a-f-]{36}$/);
  return body.collectionId!;
}

async function setActivity(
  service: APIRequestContext,
  collectionId: string,
  revision: number,
  active: boolean
): Promise<{ revision: number; active: boolean }> {
  const response = await service.put(`/api/service/v1/collections/${collectionId}/activity`, {
    data: { revision, active },
  });
  expect(response.status(), await response.text()).toBe(200);
  return (await response.json()) as { revision: number; active: boolean };
}

/**
 * Send an activity revision and read only the status line before closing the
 * connection. The write commits, but the operator never receives the
 * acknowledgement, which is the lost-response case from the acceptance
 * criteria.
 */
async function sendActivityWithoutAcknowledgement(
  collectionId: string,
  revision: number,
  active: boolean
): Promise<void> {
  const endpoint = new URL(baseURL);
  const path = `/api/service/v1/collections/${collectionId}/activity`;
  const body = JSON.stringify({ revision, active });
  await new Promise<void>((resolve, reject) => {
    let settled = false;
    const socket = connect({
      host: endpoint.hostname,
      port: Number(endpoint.port || 443),
      servername: endpoint.hostname,
      rejectUnauthorized: false,
    });
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      socket.destroy();
      reject(new Error("activity request received no response"));
    }, 20_000);

    socket.on("secureConnect", () => {
      socket.write(
        `PUT ${path} HTTP/1.1\r\n` +
          `Host: ${endpoint.host}\r\n` +
          `Authorization: Bearer ${serviceToken}\r\n` +
          `Content-Type: application/json\r\n` +
          `Content-Length: ${Buffer.byteLength(body)}\r\n` +
          `Connection: close\r\n\r\n${body}`
      );
    });
    socket.on("data", chunk => {
      if (settled) return;
      if (!chunk.toString("latin1").startsWith("HTTP/1.1 200")) return;
      settled = true;
      clearTimeout(timer);
      socket.destroy();
      resolve();
    });
    socket.on("error", error => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      reject(error);
    });
  });
}

async function waitForInvitationLink(): Promise<string> {
  const client = await apiRequest.newContext();
  const deadline = Date.now() + 30_000;
  try {
    while (Date.now() < deadline) {
      const response = await client.get(`${mailpitURL}/api/v1/messages`);
      const list = (await response.json()) as {
        messages?: Array<{ ID: string; To?: Array<{ Address?: string }> }>;
      };
      for (const message of list.messages ?? []) {
        const recipients = (message.To ?? []).map(to => to.Address?.toLowerCase());
        if (!recipients.includes(ownerEmail.toLowerCase())) continue;

        const detailResponse = await client.get(`${mailpitURL}/api/v1/message/${message.ID}`);
        const detail = (await detailResponse.json()) as { HTML?: string; Text?: string };
        const match = /https:\/\/[^"'\s<>]+#owner-invitation=owner_[A-Z2-7]{26}/.exec(
          `${detail.HTML ?? ""}\n${detail.Text ?? ""}`
        );
        if (match) return match[0];
      }
      await new Promise(resolve => setTimeout(resolve, 500));
    }
  } finally {
    await client.dispose();
  }
  throw new Error(`owner invitation email for ${ownerEmail} did not arrive`);
}

async function login(page: Page): Promise<void> {
  await page.goto("/");
  await page.locator("#login-username").fill(ownerEmail);
  await page.locator("#login-password").fill(ownerPassword);
  await page.locator("#login-form button[type='submit']").click();
  await expect(page).toHaveURL(/\/home/, { timeout: 20_000 });
}

async function expectInventoryAccess(page: Page): Promise<void> {
  await expect(page.getByText("Quick Statistics")).toBeVisible({ timeout: 20_000 });
  await expect(page.getByText("Collection awaiting activation")).toHaveCount(0);
  await expect(page.getByText("Collection inactive")).toHaveCount(0);
}

async function expectBlocked(page: Page, title: string): Promise<void> {
  // Refresh once and let the collection status request settle. Reloading inside
  // a poll restarts that request before the banner can render on every attempt.
  await page.reload();
  await expect(page.getByText(title)).toBeVisible({ timeout: 30_000 });
}

test("@before-restart provisions, confirms, activates and replays safely", async ({ page }) => {
  test.setTimeout(300_000);

  const service = await serviceClient();
  try {
    let collectionId = "";
    await test.step("the deployed build offers its exact Corresponding Source", async () => {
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
      await expect(page.getByTestId("corresponding-source-link")).toHaveAttribute(
        "href",
        status.correspondingSource!.url
      );
    });

    await test.step("operator prepares one collection over HTTPS, twice", async () => {
      const first = await provision(service);
      const second = await provision(service);
      expect(second).toBe(first);
      collectionId = first;
      if (stateFile) writeFileSync(stateFile, collectionId);
    });

    await test.step("the invitation arrives through SMTP with a fragment link", async () => {
      const link = await waitForInvitationLink();
      expect(link.startsWith(`${baseURL}/#owner-invitation=owner_`)).toBe(true);
      await page.goto(link);
      await expect(page.locator("#register-email")).toBeVisible({ timeout: 60_000 });
    });

    await test.step("the owner registers and confirms the invitation", async () => {
      await page.locator("#register-email").fill(ownerEmail);
      await page.locator("#register-name").fill(ownerName);
      await page.locator("#register-password").fill(ownerPassword);
      await page.getByTestId("confirm-register-button").click();

      // The registration form leaves with a transition. Wait for the login
      // form itself, then use its specific fields instead of generic selectors
      // that still match the registration form during the transition.
      await expect(page.locator("#login-form")).toBeVisible({ timeout: 20_000 });
      await page.locator("#login-username").fill(ownerEmail);
      await page.locator("#login-password").fill(ownerPassword);
      await page.locator("#login-form button[type='submit']").click();
      await expect(page).toHaveURL(/\/home/, { timeout: 20_000 });
    });

    await test.step("ordinary access stays closed until activity is confirmed", async () => {
      await expectBlocked(page, "Collection awaiting activation");
      await expect(page.getByTestId("corresponding-source")).toBeVisible();
      const denied = await page.request.get("/api/v1/entities");
      expect(denied.status()).toBe(403);
    });

    await test.step("the first activity revision opens ordinary access", async () => {
      expect(await setActivity(service, collectionId, 1, true)).toEqual({ revision: 1, active: true });
      await page.reload();
      await expectInventoryAccess(page);
      expect((await page.request.get("/api/v1/entities")).status()).toBe(200);
    });

    await test.step("a revision whose acknowledgement is lost still commits", async () => {
      await sendActivityWithoutAcknowledgement(collectionId, 2, false);
      await expectBlocked(page, "Collection inactive");
      expect((await page.request.get("/api/v1/entities")).status()).toBe(403);
    });

    await test.step("the exact retry is safe and a stale revision changes nothing", async () => {
      expect(await setActivity(service, collectionId, 2, false)).toEqual({ revision: 2, active: false });
      expect(await setActivity(service, collectionId, 1, true)).toEqual({ revision: 2, active: false });
      await page.reload();
      await expectBlocked(page, "Collection inactive");
    });

    await test.step("reactivation restores ordinary access", async () => {
      expect(await setActivity(service, collectionId, 3, true)).toEqual({ revision: 3, active: true });
      await page.reload();
      await expectInventoryAccess(page);
    });
  } finally {
    await service.dispose();
  }
});

test("@after-restart keeps the confirmed state and does not duplicate the collection", async ({ page }) => {
  test.setTimeout(180_000);

  const service = await serviceClient();
  try {
    const collectionId = await provision(service);
    if (stateFile) {
      expect(collectionId).toBe(readFileSync(stateFile, "utf8").trim());
    }

    await login(page);
    await expectInventoryAccess(page);
    expect((await page.request.get("/api/v1/entities")).status()).toBe(200);

    const confirmed = await setActivity(service, collectionId, 3, true);
    expect(confirmed).toEqual({ revision: 3, active: true });
  } finally {
    await service.dispose();
  }
});
