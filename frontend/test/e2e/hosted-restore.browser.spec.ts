import fs from "node:fs";
import path from "node:path";
import {
  test,
  expect,
  request as playwrightRequest,
  type APIRequestContext,
  type BrowserContext,
} from "@playwright/test";

// One rehearsal phase per Playwright invocation. run.sh orchestrates the
// container lifecycle between phases; the browser state is written to disk so
// the "old session" survives the restore.
const phase = process.env.RESTORE_PHASE ?? "";
const base = process.env.E2E_BASE_URL ?? "https://localhost:9443";
const keycloakURL = process.env.THINGATLAS_KEYCLOAK_URL ?? "https://keycloak.localhost:9443";
const realm = process.env.THINGATLAS_IDENTITY_REALM ?? "thingatlas-identity-test";
const ownerEmail = process.env.THINGATLAS_IDENTITY_USER ?? "identity@example.test";
const owner2Email = process.env.THINGATLAS_RESTORE_OWNER2 ?? "restore-owner@example.test";
const inviteeEmail = process.env.THINGATLAS_INVITEE_USER ?? "invitee@example.test";
const password = required("THINGATLAS_IDENTITY_PASSWORD");
const adminPassword = required("THINGATLAS_KEYCLOAK_ADMIN_PASSWORD");
const issuer = required("THINGATLAS_ISSUER");
const cloudInstanceID = required("THINGATLAS_CLOUD_INSTANCE_ID");
const commercialToken = required("THINGATLAS_CLOUD_COMMERCIAL_TOKEN");
const stateFile = required("RESTORE_STATE_FILE");
const timingsFile = required("RESTORE_TIMINGS_FILE");
const ownerStateFile = required("RESTORE_OWNER_STATE");
const inviteeStateFile = required("RESTORE_INVITEE_STATE");

const SNAPSHOT_REVISION = 1;

type RestoreState = {
  ownerUserID: string;
  ownerSubject: string;
  owner2Subject: string;
  owner2UserID: string;
  inviteeUserID: string;
  collectionA: string;
  collectionB: string;
  collectionC: string;
  collectionD: string;
  itemA: string;
  itemC: string;
  attachmentA: string;
  attachmentC: string;
  invitationToken: string;
};

test.describe.configure({ mode: "serial" });

let admin: APIRequestContext;
let adminToken = "";

test.beforeAll(async () => {
  admin = await playwrightRequest.newContext({ ignoreHTTPSErrors: true });
  adminToken = await fetchAdminToken();
});

test.afterAll(async () => {
  await admin?.dispose();
});

test("prepare: sign in, create collections and a member", async ({ browser }) => {
  test.skip(phase !== "prepare", "not the prepare phase");

  const owner = await newContext(browser);
  try {
    await loginCore(owner, ownerEmail);
    const ownerUserID = await fetchUserID(ownerEmail);
    await deliverSnapshot(ownerUserID);

    const collectionA = await createCollection(owner, "Restore A");
    const collectionB = await createCollection(owner, "Restore B");
    const collectionC = await createCollection(owner, "Restore C");

    // A second owner keeps working while this owner's current snapshot is
    // still missing after the restore. Both are checked in the same run.
    const owner2 = await newContext(browser);
    await loginCore(owner2, owner2Email);
    const owner2UserID = await fetchUserID(owner2Email);
    await deliverSnapshot(owner2UserID);
    const collectionD = await createCollection(owner2, "Restore D without redelivery");
    await owner2.close();

    const itemA = await createEntity(owner, collectionA, "kept item in A");
    const itemC = await createEntity(owner, collectionC, "record keeps readable in C");
    await createEntity(owner, collectionB, "collection deleted after the copy");

    const attachmentA = await uploadAttachment(owner, collectionA, itemA, "manual-a.txt", "healthy attachment A");
    const attachmentC = await uploadAttachment(owner, collectionC, itemC, "manual-c.txt", "file lost by the restore");

    const invitationToken = await createInvitation(owner, collectionA, inviteeEmail);
    await acceptInvitation(browser, invitationToken, collectionA);

    await owner.storageState({ path: ownerStateFile });

    const state: RestoreState = {
      ownerUserID,
      ownerSubject: ownerUserID,
      owner2Subject: owner2UserID,
      owner2UserID,
      inviteeUserID: await fetchUserID(inviteeEmail),
      collectionA,
      collectionB,
      collectionC,
      collectionD,
      itemA,
      itemC,
      attachmentA,
      attachmentC,
      invitationToken,
    };
    fs.writeFileSync(stateFile, JSON.stringify(state, null, 2));
  } finally {
    await owner.close();
  }
});

test("restrict: close, delete and revoke after the copy", async ({ browser }) => {
  test.skip(phase !== "restrict", "not the restrict phase");
  const state = readState();

  const owner = await newContext(browser);
  try {
    await loginCore(owner, ownerEmail);

    // Operator closure is journaled before the working rows change.
    const closed = await owner.request.put(`${base}/api/service/v1/collections/${state.collectionB}/closure`, {
      headers: { authorization: `Bearer ${serviceToken()}` },
      data: {
        revision: 1,
        notifiedAt: new Date().toISOString().replace(/\.\d{3}Z$/, "Z"),
      },
    });
    expect(closed.ok(), await closed.text()).toBeTruthy();

    // The owner gives up the export window, and the operator confirms the ban.
    const confirmed = await owner.request.post(`${base}/api/v1/groups/deletion-confirmation`, {
      headers: { "X-Tenant": state.collectionB },
      failOnStatusCode: false,
    });
    expect(confirmed.ok(), await confirmed.text()).toBeTruthy();
    const deleted = await owner.request.put(`${base}/api/service/v1/collections/${state.collectionB}/deletion`, {
      headers: { authorization: `Bearer ${serviceToken()}` },
      data: { operationId: crypto.randomUUID() },
      failOnStatusCode: false,
    });
    expect([200, 202]).toContain(deleted.status());

    // Membership removal is journaled with its idempotency key. The member
    // endpoint takes the local profile ID, not the provider subject.
    const member = await memberByEmail(owner, state.collectionA, inviteeEmail);
    const removed = await owner.request.delete(`${base}/api/v1/groups/members/${member}`, {
      headers: {
        "X-Tenant": state.collectionA,
        "Idempotency-Key": crypto.randomUUID(),
      },
      failOnStatusCode: false,
    });
    expect(removed.status(), await removed.text()).toBe(204);

    // The provider ends the identity too. The restored copy must not revive it.
    await setUserEnabled(state.inviteeUserID, false);
    fs.writeFileSync(
      path.join(path.dirname(stateFile), "restrict.json"),
      JSON.stringify({ revokedAt: new Date().toISOString() }, null, 2)
    );
  } finally {
    await owner.close();
  }
});

test("verify: old access stays closed and phases are separate", async ({ browser }) => {
  test.skip(phase !== "verify", "not the verify phase");
  const state = readState();

  // A restored cookie must not be accepted.
  const oldOwner = await browser.newContext({
    ignoreHTTPSErrors: true,
    baseURL: base,
    storageState: ownerStateFile,
  });
  expect(
    statusOf(
      await oldOwner.request.get(`${base}/api/v1/users/self`, {
        failOnStatusCode: false,
      })
    )
  ).toBe(401);
  await oldOwner.close();

  const oldInvitee = await browser.newContext({
    ignoreHTTPSErrors: true,
    baseURL: base,
    storageState: inviteeStateFile,
  });
  expect(
    statusOf(
      await oldInvitee.request.get(`${base}/api/v1/users/self`, {
        failOnStatusCode: false,
      })
    )
  ).toBe(401);
  await oldInvitee.close();

  const owner = await newContext(browser);
  const timings: Record<string, string> = {};
  try {
    await loginCore(owner, ownerEmail);

    // The snapshot copied from the backup grants nothing until the producer
    // reconciles it. A higher revision is the normal delivery; an exact replay
    // is covered by the Go tests.
    expect(await statusWithTenant(owner, state.collectionA)).toBe(403);
    await deliverSnapshot(state.ownerSubject, 2);
    expect(await statusWithTenant(owner, state.collectionA)).toBe(200);
    timings.readOpenAt = new Date().toISOString();

    // The second owner's copied snapshot is not redelivered: that collection
    // stays closed while the first owner's verified collection is readable.
    const owner2 = await newContext(browser);
    try {
      await loginCore(owner2, owner2Email);
      expect(await statusWithTenant(owner2, state.collectionD)).toBe(403);
      expect(await statusWithTenant(owner2, state.collectionA)).toBe(403);
    } finally {
      await owner2.close();
    }

    // The deleted collection and the revoked member do not come back.
    expect([403, 404]).toContain(await statusWithTenant(owner, state.collectionB));
    expect(await groupIDs(owner)).not.toContain(state.collectionB);

    // Records of C stay readable while its missing file is refused.
    expect(await statusWithTenant(owner, state.collectionC)).toBe(200);
    const blockedFile = await owner.request.get(
      `${base}/api/v1/entities/${state.itemC}/attachments/${state.attachmentC}`,
      { headers: { "X-Tenant": state.collectionC }, failOnStatusCode: false }
    );
    expect(statusOf(blockedFile)).toBe(503);

    // A verified collection delivers its file.
    const healthyFile = await owner.request.get(
      `${base}/api/v1/entities/${state.itemA}/attachments/${state.attachmentA}`,
      { headers: { "X-Tenant": state.collectionA }, failOnStatusCode: false }
    );
    expect(statusOf(healthyFile)).toBe(200);
    expect(await healthyFile.text()).toContain("healthy attachment A");
    timings.filesOpenAt = new Date().toISOString();

    // Writes stay closed until the shared reconciliation is confirmed.
    const blockedWrite = await owner.request.post(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": state.collectionA },
      data: { name: "must wait for reconcile" },
      failOnStatusCode: false,
    });
    expect(statusOf(blockedWrite)).toBe(503);

    // The disabled identity cannot sign in again.
    const disabled = await newContext(browser);
    const page = await disabled.newPage();
    await page.goto(`${base}/api/v1/users/login/oidc`);
    await page.fill("#username", inviteeEmail);
    await page.fill("#password", password);
    await page.click("#kc-login");
    await expect(page.locator("#input-error, .pf-v5-c-alert, .pf-c-alert, [role=alert]").first()).toContainText(
      /disabled|blocked/i,
      { timeout: 20_000 }
    );
    await page.close();
    await disabled.close();

    // Re-enabled, the identity signs in but the removed membership stays gone.
    await setUserEnabled(state.inviteeUserID, true);
    const invitee = await newContext(browser);
    try {
      await loginCore(invitee, inviteeEmail);
      expect(await groupIDs(invitee)).not.toContain(state.collectionA);
      expect(await statusWithTenant(invitee, state.collectionA)).toBe(403);
    } finally {
      await invitee.close();
    }

    fs.writeFileSync(timingsFile, JSON.stringify({ ...readTimings(), ...timings }, null, 2));
  } finally {
    await owner.close();
  }
});

test("verify-write: reconciliation opens collection writes", async ({ browser }) => {
  test.skip(phase !== "verify-write", "not the verify-write phase");
  const state = readState();

  const owner = await newContext(browser);
  try {
    await loginCore(owner, ownerEmail);
    const allowed = await owner.request.post(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": state.collectionA },
      data: { name: "written after reconcile" },
      failOnStatusCode: false,
    });
    expect(allowed.status(), await allowed.text()).toBe(201);
    expect(await groupIDs(owner)).toContain(state.collectionA);

    const timings = readTimings();
    timings.writeOpenAt = new Date().toISOString();
    fs.writeFileSync(timingsFile, JSON.stringify(timings, null, 2));
  } finally {
    await owner.close();
  }
});

async function newContext(browser: import("@playwright/test").Browser): Promise<BrowserContext> {
  return browser.newContext({ ignoreHTTPSErrors: true, baseURL: base });
}

async function loginCore(context: BrowserContext, email: string): Promise<void> {
  const page = await context.newPage();
  await page.goto(`${base}/api/v1/users/login/oidc`);
  if (
    await page
      .locator("#username")
      .isVisible()
      .catch(() => false)
  ) {
    await page.fill("#username", email);
    await page.fill("#password", password);
    await Promise.all([
      page.waitForURL(new RegExp(`^${escapeRegExp(base)}/home`), {
        timeout: 60_000,
      }),
      page.click("#kc-login"),
    ]);
  } else {
    await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/home`), {
      timeout: 60_000,
    });
  }
  await page.close();
  expect(
    statusOf(
      await context.request.get(`${base}/api/v1/users/self`, {
        failOnStatusCode: false,
      })
    )
  ).toBe(200);
}

async function deliverSnapshot(subject: string, revision: number = SNAPSHOT_REVISION): Promise<void> {
  const issuedAt = new Date(Date.now() - 60_000).toISOString().replace(/\.\d{3}Z$/, "Z");
  const expiresAt = new Date(Date.now() + 30 * 60_000).toISOString().replace(/\.\d{3}Z$/, "Z");
  const response = await admin.put(`${base}/api/service/v1/commercial-snapshots`, {
    headers: { authorization: `Bearer ${commercialToken}` },
    data: {
      version: 1,
      instanceId: cloudInstanceID,
      customerKey: { iss: issuer, sub: subject },
      revision,
      issuedAt,
      expiresAt,
      ownedCollections: {
        status: "enabled",
        features: [],
        requiredRestrictions: {},
        collectionSlots: 10,
        limits: { items: 5000, attachmentBytes: 3_221_225_472 },
      },
      personalCapabilities: {
        status: "enabled",
        features: [],
        requiredRestrictions: {},
      },
    },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
}

async function createCollection(context: BrowserContext, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/groups`, {
    data: { name },
  });
  expect(response.status(), await response.text()).toBe(201);
  return ((await response.json()) as { id: string }).id;
}

async function createEntity(context: BrowserContext, collection: string, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/entities`, {
    headers: { "X-Tenant": collection },
    data: { name },
  });
  expect(response.status(), await response.text()).toBe(201);
  return ((await response.json()) as { id: string }).id;
}

async function uploadAttachment(
  context: BrowserContext,
  collection: string,
  entity: string,
  name: string,
  body: string
): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/entities/${entity}/attachments`, {
    headers: { "X-Tenant": collection },
    multipart: {
      name,
      type: "attachment",
      file: { name, mimeType: "text/plain", buffer: Buffer.from(body) },
    },
  });
  expect(response.status(), await response.text()).toBe(201);
  const created = (await response.json()) as {
    attachments?: Array<{ id: string; path?: string }>;
  };
  const attachment = created.attachments?.find(item => item.id);
  expect(attachment?.id, "the entity must expose the new attachment").toBeTruthy();
  return attachment!.id;
}

async function createInvitation(context: BrowserContext, collection: string, recipientEmail: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/groups/invitations`, {
    headers: { "X-Tenant": collection },
    data: {
      uses: 1,
      expiresAt: new Date(Date.now() + 7 * 24 * 60 * 60 * 1000).toISOString(),
      recipientEmail,
    },
  });
  expect(response.status(), await response.text()).toBe(201);
  return ((await response.json()) as { token: string }).token;
}

async function acceptInvitation(
  browser: import("@playwright/test").Browser,
  token: string,
  collection: string
): Promise<void> {
  const context = await newContext(browser);
  const page = await context.newPage();
  await page.goto(`${base}/api/v1/groups/invitations/continue?token=${encodeURIComponent(token)}`);
  if (
    await page
      .locator("#username")
      .isVisible()
      .catch(() => false)
  ) {
    await page.fill("#username", inviteeEmail);
    await page.fill("#password", password);
    await page.click("#kc-login");
  }
  await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/home`), {
    timeout: 60_000,
  });
  // The one-time acceptance runs after the OIDC return; wait for the resulting
  // membership before closing the page so the request is not aborted.
  await expect
    .poll(async () => (await groupIDs(context)).includes(collection), {
      timeout: 30_000,
    })
    .toBe(true);
  await context.storageState({ path: inviteeStateFile });
  await page.close();
  await context.close();
}

async function groupIDs(context: BrowserContext): Promise<string[]> {
  const response = await context.request.get(`${base}/api/v1/groups/all`);
  expect(response.ok(), await response.text()).toBeTruthy();
  return ((await response.json()) as Array<{ id: string }>).map(group => group.id);
}

async function memberByEmail(context: BrowserContext, collection: string, email: string): Promise<string> {
  const response = await context.request.get(`${base}/api/v1/groups/members`, {
    headers: { "X-Tenant": collection },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
  const members = (await response.json()) as Array<{ id: string; email: string }>;
  const member = members.find(candidate => candidate.email.toLowerCase() === email.toLowerCase());
  expect(member?.id, "the invited member must be present").toBeTruthy();
  return member!.id;
}

async function statusWithTenant(context: BrowserContext, collection: string): Promise<number> {
  const response = await context.request.get(`${base}/api/v1/entities`, {
    headers: { "X-Tenant": collection },
    failOnStatusCode: false,
  });
  return statusOf(response);
}

async function fetchAdminToken(): Promise<string> {
  const response = await admin.post(`${keycloakURL}/realms/master/protocol/openid-connect/token`, {
    form: {
      client_id: "admin-cli",
      grant_type: "password",
      username: "admin",
      password: adminPassword,
    },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
  return ((await response.json()) as { access_token: string }).access_token;
}

async function fetchUserID(email: string): Promise<string> {
  const response = await admin.get(
    `${keycloakURL}/admin/realms/${realm}/users?exact=true&username=${encodeURIComponent(email)}`,
    { headers: { authorization: `Bearer ${adminToken}` } }
  );
  expect(response.ok(), await response.text()).toBeTruthy();
  const users = (await response.json()) as Array<{ id: string }>;
  expect(users[0]?.id, "the imported test identity must exist").toBeTruthy();
  return users[0]!.id;
}

async function setUserEnabled(userID: string, enabled: boolean): Promise<void> {
  const response = await admin.put(`${keycloakURL}/admin/realms/${realm}/users/${userID}`, {
    headers: {
      authorization: `Bearer ${adminToken}`,
      "content-type": "application/json",
    },
    data: { enabled },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
}

function serviceToken(): string {
  return required("THINGATLAS_CLOUD_SERVICE_TOKEN");
}

function readState(): RestoreState {
  return JSON.parse(fs.readFileSync(stateFile, "utf8")) as RestoreState;
}

function readTimings(): Record<string, string> {
  try {
    return JSON.parse(fs.readFileSync(timingsFile, "utf8")) as Record<string, string>;
  } catch {
    return {};
  }
}

function statusOf(response: { status: () => number } | number): number {
  return typeof response === "number" ? response : response.status();
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function required(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`${name} is required; run the scenario through stand/hosted-restore/run.sh`);
  }
  return value;
}
