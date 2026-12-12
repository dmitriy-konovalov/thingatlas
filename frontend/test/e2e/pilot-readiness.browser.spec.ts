import {
  test,
  expect,
  request as playwrightRequest,
  type APIRequestContext,
  type Browser,
  type BrowserContext,
} from "@playwright/test";
import type { CorrespondingSource } from "~~/lib/api/types/data-contracts";
import { expectCorrespondingSourceLast } from "./profile-source";

// Black-box readiness checks for the public hosted core. They run against the
// same stand as the hosted identity scenario: real Keycloak, PostgreSQL,
// private storage, the independent journal and the HTTPS boundary. Every call
// goes through a standard user session or a documented service credential.
const base = process.env.E2E_BASE_URL ?? "https://localhost:9443";
const keycloakURL = process.env.THINGATLAS_KEYCLOAK_URL ?? "https://keycloak.localhost:9443";
const realm = process.env.THINGATLAS_IDENTITY_REALM ?? "thingatlas-identity-test";
const user = process.env.THINGATLAS_IDENTITY_USER ?? "identity@example.test";
const issuer = required("THINGATLAS_ISSUER");
const cloudInstanceID = required("THINGATLAS_CLOUD_INSTANCE_ID");
const commercialToken = required("THINGATLAS_CLOUD_COMMERCIAL_TOKEN");
const serviceToken = required("THINGATLAS_CLOUD_SERVICE_TOKEN");
const password = required("THINGATLAS_IDENTITY_PASSWORD");
const adminPassword = required("THINGATLAS_KEYCLOAK_ADMIN_PASSWORD");

const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
  "base64"
);
// A distinct blob: a reduced byte limit must refuse a new original, but the
// core may reuse an already-counted blob under the same limit.
const pngAlt = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=",
  "base64"
);

test.describe.configure({ mode: "serial" });

let admin: APIRequestContext;
let adminToken = "";
let ownerID = "";
let revision = Date.now();

test.beforeAll(async () => {
  admin = await playwrightRequest.newContext({ ignoreHTTPSErrors: true });
  adminToken = await fetchAdminToken();
  ownerID = await fetchUserID();
});

test.afterAll(async () => {
  await admin?.dispose();
});

test("a hosted user finds the exact Corresponding Source in Profile without a collection", async ({ browser }) => {
  // A dedicated identity keeps the scenario independent from the collections
  // and commercial snapshots the identity scenario created. A fresh profile
  // also has no active subscription when it signs in directly to the core.
  const identity = `source-profile-${Date.now()}-${Math.random().toString(36).slice(2, 8)}@example.test`;
  const subject = await createIdentity(identity);
  const owner = await newOwner(browser, identity, "no-collections");
  try {
    const status = (await (await owner.request.get(`${base}/api/v1/status`)).json()) as {
      cloud?: boolean;
      build: { version: string; commit: string };
      correspondingSource?: CorrespondingSource;
    };
    expect(status.cloud).toBe(true);
    expect(status.correspondingSource, "a hosted build must publish its Corresponding Source").toBeTruthy();

    const collections = await owner.request.get(`${base}/api/v1/groups/all`, { failOnStatusCode: false });
    expect(collections.status(), await collections.text()).toBe(200);
    expect(await collections.json(), "the scenario needs an owner without collections").toEqual([]);

    const page = await owner.newPage();
    await page.goto(`${base}/home`);
    await expect(page, "a fresh hosted owner lands in the empty-collection state").toHaveURL(`${base}/no-collections`);

    // The signed-in footer no longer repeats the offer on this screen either.
    await expect(page.locator("footer").getByTestId("corresponding-source")).toHaveCount(0);

    // The offer must be discoverable through ordinary core navigation, not a
    // direct address: an owner without collections opens Profile from the menu.
    await page.locator('a[href="/profile"]:visible').first().click();
    await expect(page, "an owner without collections reaches Profile from the menu").toHaveURL(`${base}/profile`);

    const block = page.getByTestId("corresponding-source");
    await expect(block, "Profile must show the Corresponding Source offer").toBeVisible();
    await expectCorrespondingSourceLast(page);
    await expect(block).toContainText(status.correspondingSource!.version);
    await expect(block).toContainText(status.correspondingSource!.commit);

    const link = page.getByTestId("corresponding-source-link");
    await expect(link).toHaveAttribute("href", status.correspondingSource!.url);
    await expect(link).toHaveAttribute("href", new RegExp(status.build.commit));
    expect(status.correspondingSource!.version, "the offer must name the running version").toBe(status.build.version);
    expect(status.correspondingSource!.commit, "the offer must name the running commit").toBe(status.build.commit);

    // The signed-in footer no longer duplicates the offer.
    await expect(page.locator("footer").getByTestId("corresponding-source")).toHaveCount(0);

    // An inactive subscription must not hide the offer either: give this owner
    // a collection, then disable commercial access to it.
    await deliverSnapshot("enabled", ++revision, {}, subject);
    const collection = await createCollection(owner, "Source offer archive");
    await deliverSnapshot("disabled", ++revision, {}, subject);
    await expect
      .poll(
        async () => {
          const list = await owner.request.get(`${base}/api/v1/groups/all`);
          const groups = (await list.json()) as Array<{ id: string; commercialStatus?: string }>;
          return groups.find(group => group.id === collection)?.commercialStatus;
        },
        { timeout: 60_000, intervals: [500, 1_000, 2_000] }
      )
      .toBe("inactive");

    await page.reload();
    await expect(page, "an inactive subscription keeps Profile reachable").toHaveURL(`${base}/profile`);
    await expect(
      page.getByTestId("corresponding-source"),
      "the offer stays visible while ordinary access is blocked"
    ).toBeVisible();
    await expectCorrespondingSourceLast(page);
    await page.close();
  } finally {
    await owner.close();
  }
});

test("a hosted owner searches a collection and keeps a photo", async ({ browser }) => {
  const owner = await newOwner(browser);
  try {
    await deliverSnapshot("enabled", ++revision);

    const collection = await createCollection(owner, "Readiness archive");
    const typeID = await createEntityType(owner, collection, "Readiness device");
    const itemID = await createItem(owner, collection, typeID, "Readiness camera");

    const photo = await owner.request.post(`${base}/api/v1/entities/${itemID}/attachments`, {
      headers: { "X-Tenant": collection },
      multipart: {
        name: "readiness.png",
        type: "photo",
        primary: "true",
        file: { name: "readiness.png", mimeType: "image/png", buffer: png },
      },
    });
    expect(photo.status(), await photo.text()).toBe(201);
    const uploaded = (await photo.json()) as {
      attachments: Array<{ id: string }>;
    };
    expect(uploaded.attachments[0]?.id, "the upload must record an attachment").toBeTruthy();
    const attachmentID = uploaded.attachments[0]!.id;

    // Search is the ordinary inventory list query, not a private endpoint.
    const found = await owner.request.get(`${base}/api/v1/entities?q=Readiness`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(found.status(), await found.text()).toBe(200);
    expect(await found.text(), "search must return the saved item").toContain(itemID);

    const download = await owner.request.get(`${base}/api/v1/entities/${itemID}/attachments/${attachmentID}`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(download.status(), await download.text()).toBe(200);
    expect((await download.body()).length, "the stored photo must be delivered").toBeGreaterThan(0);
  } finally {
    await owner.close();
  }
});

test("commercial delivery is idempotent, rejects a user call and retires the old activity record", async ({
  browser,
}) => {
  const owner = await newOwner(browser);
  try {
    const snapshot = commercialSnapshot("enabled", ++revision);
    expect((await deliver(snapshot)).status()).toBe(200);

    const replay = await deliver(snapshot);
    expect(replay.status(), await replay.text()).toBe(200);
    expect((await replay.json()).delivery, "an exact retry must replay the recorded result").toBe("replay");

    const conflicting = await deliver({
      ...snapshot,
      ownedCollections: { ...snapshot.ownedCollections, collectionSlots: 1 },
    });
    expect(conflicting.status(), "the same revision with different content must conflict").toBe(409);
    expect((await conflicting.json()).code).toBe("revisionConflict");

    const stale = await deliver({
      ...commercialSnapshot("enabled", revision - 1),
      revision: revision - 1,
    });
    expect(stale.status(), await stale.text()).toBe(200);
    expect((await stale.json()).delivery, "a delayed revision must not replace the record").toBe("stale");

    // A lost response is retried with the same revision; it never creates a
    // second record or changes the applied rights.
    const next = commercialSnapshot("enabled", ++revision);
    expect((await deliver(next)).status()).toBe(200);
    const retry = await deliver(next);
    expect((await retry.json()).delivery).toBe("replay");

    // An unsupported version is a failed delivery; the latest intended
    // revision still applies afterwards.
    expect(
      (
        await deliver({
          ...commercialSnapshot("enabled", ++revision),
          version: 999,
        })
      ).status()
    ).toBe(422);
    const afterFailure = commercialSnapshot("enabled", revision + 1);
    revision += 1;
    expect((await deliver(afterFailure)).status(), "delivery must resume after a failure").toBe(200);

    // The commercial route is not a user path. A signed-in owner token cannot
    // deliver, even with the right body.
    const sessionToken = await sessionCookie(owner);
    const userCall = await owner.request.put(`${base}/api/service/v1/commercial-snapshots`, {
      headers: {
        authorization: `Bearer ${sessionToken}`,
        "content-type": "application/json",
      },
      data: commercialSnapshot("disabled", ++revision),
      failOnStatusCode: false,
    });
    expect(userCall.status(), "a user session must not declare commercial rights").toBe(401);

    // The pre-snapshot per-collection activity operation was retired. Its old
    // record must not be able to change current access.
    const legacy = await admin.put(`${base}/api/service/v1/collections/${ownerID}/activity`, {
      headers: {
        authorization: `Bearer ${serviceToken}`,
        "content-type": "application/json",
      },
      data: { revision: revision + 100, active: false },
      failOnStatusCode: false,
    });
    expect(legacy.status(), "the old activity record must no longer exist").toBe(404);
  } finally {
    await owner.close();
  }
});

test("a reduced commercial limit blocks growth without deleting existing data", async ({ browser }) => {
  const owner = await newOwner(browser);
  try {
    await deliverSnapshot("enabled", ++revision, { items: 100 });

    const collection = await createCollection(owner, "Limit archive");
    const typeID = await createEntityType(owner, collection, "Limit device");
    for (let i = 0; i < 3; i += 1) {
      await createItem(owner, collection, typeID, `Limit item ${i}`);
    }

    await deliverSnapshot("enabled", ++revision, { items: 2 });
    const blocked = await owner.request.post(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": collection },
      data: { name: "Limit item over quota", entityTypeId: typeID },
      failOnStatusCode: false,
    });
    expect(blocked.status(), "growth above a reduced limit must be refused").toBe(403);

    const readable = await owner.request.get(`${base}/api/v1/entities?pageSize=50`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(readable.status(), "reads must continue on reduced terms").toBe(200);
    const listed = (await readable.json()) as {
      items: Array<{ name: string }>;
    };
    expect(
      listed.items.map(item => item.name),
      "a downgrade must keep existing records"
    ).toEqual(expect.arrayContaining(["Limit item 0", "Limit item 1", "Limit item 2"]));

    await deliverSnapshot("enabled", ++revision, { items: 100 });
    const recovered = await owner.request.post(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": collection },
      data: { name: "Limit item after recovery", entityTypeId: typeID },
      failOnStatusCode: false,
    });
    expect(recovered.status(), "a fresh enabled revision must restore growth").toBe(201);
  } finally {
    await owner.close();
  }
});

test("a reduced attachment limit blocks new originals without hiding existing photos", async ({ browser }) => {
  const owner = await newOwner(browser);
  try {
    await deliverSnapshot("enabled", ++revision, { attachmentBytes: 10 * 1024 * 1024 });
    const collection = await createCollection(owner, "Attachment limit archive");
    const typeID = await createEntityType(owner, collection, "Attachment limit device");
    const itemID = await createItem(owner, collection, typeID, "Attachment limit camera");

    const upload = (buffer: Buffer = png) =>
      owner.request.post(`${base}/api/v1/entities/${itemID}/attachments`, {
        headers: { "X-Tenant": collection },
        multipart: {
          name: "limit.png",
          type: "photo",
          primary: "true",
          file: { name: "limit.png", mimeType: "image/png", buffer },
        },
        failOnStatusCode: false,
      });
    const first = await upload();
    expect(first.status(), await first.text()).toBe(201);
    const attachmentID = ((await first.json()) as { attachments: Array<{ id: string }> }).attachments[0]!.id;

    await deliverSnapshot("enabled", ++revision, { attachmentBytes: 1 });
    const blocked = await upload(pngAlt);
    expect(blocked.status(), "a reduced byte limit must refuse a new original").toBe(403);

    const existing = await owner.request.get(`${base}/api/v1/entities/${itemID}/attachments/${attachmentID}`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(existing.status(), "existing originals stay readable on reduced terms").toBe(200);

    await deliverSnapshot("enabled", ++revision, { attachmentBytes: 10 * 1024 * 1024 });
    const recovered = await upload(pngAlt);
    expect(recovered.status(), "a fresh enabled revision restores attachment growth").toBe(201);
  } finally {
    await owner.close();
  }
});

test("a fresh commercial revision restores ordinary access within one minute", async ({ browser }) => {
  const owner = await newOwner(browser);
  try {
    await deliverSnapshot("enabled", ++revision);
    const collection = await createCollection(owner, "Revision archive");

    await deliverSnapshot("disabled", ++revision);
    const denied = await owner.request.get(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(denied.status(), "a disabled revision closes ordinary use").toBe(403);

    // Owner exceptions stay open while ordinary use is closed: management and
    // an export remain available, and membership revocation is not blocked.
    const management = await owner.request.get(`${base}/api/v1/groups/members`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(management.status(), "the owner keeps collection management while paused").toBe(200);
    const exportRequest = await owner.request.post(`${base}/api/v1/group/exports`, {
      headers: { "X-Tenant": collection },
      failOnStatusCode: false,
    });
    expect(exportRequest.status(), "the owner keeps export access while paused").toBe(202);

    const started = Date.now();
    await deliverSnapshot("enabled", ++revision);
    await expect
      .poll(
        async () =>
          (
            await owner.request.get(`${base}/api/v1/entities`, {
              headers: { "X-Tenant": collection },
              failOnStatusCode: false,
            })
          ).status(),
        { timeout: 60_000, intervals: [500, 1_000, 2_000] }
      )
      .toBe(200);
    const elapsed = Date.now() - started;
    console.log(`a fresh commercial revision restored ordinary access after ${elapsed} ms`);
    expect(elapsed, "the ordinary target is application within one minute").toBeLessThan(60_000);
  } finally {
    await owner.close();
  }
});

test("closure keeps owner management and export, and final deletion leaves another collection", async ({ browser }) => {
  const owner = await newOwner(browser);
  try {
    await deliverSnapshot("enabled", ++revision);
    const closing = await createCollection(owner, "Closing archive");
    const surviving = await createCollection(owner, "Surviving archive");
    const closingType = await createEntityType(owner, closing, "Closing device");
    const survivingType = await createEntityType(owner, surviving, "Surviving device");
    await createItem(owner, closing, closingType, "Closing item");
    await createItem(owner, surviving, survivingType, "Surviving item");

    const closed = await admin.put(`${base}/api/service/v1/collections/${closing}/closure`, {
      headers: {
        authorization: `Bearer ${serviceToken}`,
        "content-type": "application/json",
      },
      data: { revision: 1, notifiedAt: timestamp(new Date()) },
      failOnStatusCode: false,
    });
    expect(closed.status(), await closed.text()).toBe(200);

    const ordinary = await owner.request.get(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": closing },
      failOnStatusCode: false,
    });
    expect(ordinary.status(), "ordinary use stops at closure").toBe(403);

    const management = await owner.request.get(`${base}/api/v1/groups/members`, {
      headers: { "X-Tenant": closing },
      failOnStatusCode: false,
    });
    expect(management.status(), "the owner keeps collection management").toBe(200);

    const exportRequest = await owner.request.post(`${base}/api/v1/group/exports`, {
      headers: { "X-Tenant": closing },
      failOnStatusCode: false,
    });
    expect(exportRequest.status(), "the owner keeps the export window").toBe(202);

    const confirmed = await owner.request.post(`${base}/api/v1/groups/deletion-confirmation`, {
      headers: { "X-Tenant": closing },
      data: {
        collectionId: closing,
        confirmedAt: timestamp(new Date()),
        status: "pending",
      },
      failOnStatusCode: false,
    });
    expect(confirmed.status(), await confirmed.text()).toBe(200);

    const operationID = crypto.randomUUID();
    const deleted = await finalizeCollection(closing, operationID);
    expect(["completed", "pending", "retry_required"]).toContain(deleted.status);

    const collections = await owner.request.get(`${base}/api/v1/groups/all`, {
      failOnStatusCode: false,
    });
    expect(collections.status()).toBe(200);
    const names = ((await collections.json()) as Array<{ id: string; name: string }>).map(group => group.id);
    expect(names, "the deleted collection must disappear").not.toContain(closing);
    expect(names, "another collection must survive").toContain(surviving);

    const survivingRead = await owner.request.get(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": surviving },
      failOnStatusCode: false,
    });
    expect(survivingRead.status(), "another collection keeps working").toBe(200);

    const deletedRead = await owner.request.get(`${base}/api/v1/entities`, {
      headers: { "X-Tenant": closing },
      failOnStatusCode: false,
    });
    expect([403, 404]).toContain(deletedRead.status());
  } finally {
    await owner.close();
  }
});

async function newOwner(
  browser: Browser,
  identity: string = user,
  landingPath: "home" | "no-collections" = "home"
): Promise<BrowserContext> {
  const context = await browser.newContext({
    ignoreHTTPSErrors: true,
    baseURL: base,
  });
  const page = await context.newPage();
  await page.goto(`${base}/api/v1/users/login/oidc`);
  const landing = new RegExp(`^${escapeRegExp(base)}/${landingPath}`);
  if (
    await page
      .locator("#username")
      .isVisible()
      .catch(() => false)
  ) {
    await page.fill("#username", identity);
    await page.fill("#password", password);
    await Promise.all([page.waitForURL(landing, { timeout: 60_000 }), page.click("#kc-login")]);
  } else {
    await page.waitForURL(landing, { timeout: 60_000 });
  }
  await page.close();
  expect(
    (
      await context.request.get(`${base}/api/v1/users/self`, {
        failOnStatusCode: false,
      })
    ).status()
  ).toBe(200);
  return context;
}

// Provision a throwaway provider identity for a scenario that needs an empty
// hosted profile. The readiness stand resets its volumes per run; the generated
// address also keeps repeated runs from colliding. `registration_complete`
// marks the identity as registered, as the hosted identity contract requires.
async function createIdentity(identity: string): Promise<string> {
  const token = await fetchAdminToken();
  const headers = { authorization: `Bearer ${token}` };
  const response = await admin.post(`${keycloakURL}/admin/realms/${realm}/users`, {
    headers,
    data: {
      username: identity,
      email: identity,
      emailVerified: true,
      enabled: true,
      firstName: "Source",
      lastName: "Reader",
      credentials: [{ type: "password", value: password, temporary: false }],
    },
    failOnStatusCode: false,
  });
  expect([201, 409], `creating a test identity returned ${response.status()}`).toContain(response.status());

  let userID = (response.headers()["location"] ?? "").split("/").pop() ?? "";
  if (!userID) {
    userID = await fetchUserID(identity, token);
  }
  expect(userID, "the created identity must have an id").toBeTruthy();

  const roleResponse = await admin.get(`${keycloakURL}/admin/realms/${realm}/roles/registration_complete`, { headers });
  expect(roleResponse.ok(), await roleResponse.text()).toBeTruthy();
  const role = (await roleResponse.json()) as { id: string; name: string };
  const mapping = await admin.post(`${keycloakURL}/admin/realms/${realm}/users/${userID}/role-mappings/realm`, {
    headers,
    data: [{ id: role.id, name: role.name }],
    failOnStatusCode: false,
  });
  expect(mapping.ok(), await mapping.text()).toBeTruthy();
  return userID;
}

function commercialSnapshot(
  status: "enabled" | "disabled",
  snapshotRevision: number,
  limits: { items?: number; attachmentBytes?: number } = {},
  subject: string = ownerID
) {
  return {
    version: 1,
    instanceId: cloudInstanceID,
    customerKey: { iss: issuer, sub: subject },
    revision: snapshotRevision,
    issuedAt: timestamp(new Date(Date.now() - 60_000)),
    expiresAt: timestamp(new Date(Date.now() + 50 * 60_000)),
    ownedCollections: {
      status,
      features: [],
      requiredRestrictions: {},
      // The identity scenario creates collections for the same stand owner
      // before this scenario runs; keep enough places for both.
      collectionSlots: 30,
      limits: {
        items: limits.items ?? 5000,
        attachmentBytes: limits.attachmentBytes ?? 3_221_225_472,
      },
    },
    personalCapabilities: {
      status: "enabled",
      features: [],
      requiredRestrictions: {},
    },
  };
}

async function deliverSnapshot(
  status: "enabled" | "disabled",
  snapshotRevision: number,
  limits: { items?: number; attachmentBytes?: number } = {},
  subject: string = ownerID
): Promise<void> {
  const response = await deliver(commercialSnapshot(status, snapshotRevision, limits, subject));
  expect(response.ok(), await response.text()).toBeTruthy();
}

async function deliver(body: unknown) {
  return admin.put(`${base}/api/service/v1/commercial-snapshots`, {
    headers: {
      authorization: `Bearer ${commercialToken}`,
      "content-type": "application/json",
    },
    data: body,
    failOnStatusCode: false,
  });
}

async function finalizeCollection(collection: string, operationID: string) {
  const deadline = Date.now() + 60_000;
  let last: { status: string } = { status: "pending" };
  while (Date.now() < deadline) {
    const response = await admin.put(`${base}/api/service/v1/collections/${collection}/deletion`, {
      headers: {
        authorization: `Bearer ${serviceToken}`,
        "content-type": "application/json",
      },
      data: { operationId: operationID },
      failOnStatusCode: false,
    });
    const body = (await response.json().catch(() => ({ status: "pending" }))) as { status?: string };
    last = { status: body.status ?? "pending" };
    if (response.ok() && last.status === "completed") {
      return last;
    }
    if (!response.ok() && response.status() !== 202) {
      throw new Error(`final deletion returned ${response.status()}: ${JSON.stringify(body)}`);
    }
    await new Promise(resolve => setTimeout(resolve, 1_000));
  }
  return last;
}

async function createCollection(context: BrowserContext, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/groups`, {
    data: { name },
  });
  expect(response.status(), await response.text()).toBe(201);
  const body = (await response.json()) as { id: string };
  expect(body.id).toBeTruthy();
  return body.id;
}

async function createEntityType(context: BrowserContext, collection: string, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/entity-types`, {
    headers: { "X-Tenant": collection },
    data: { name },
  });
  expect(response.status(), await response.text()).toBe(201);
  return ((await response.json()) as { id: string }).id;
}

async function createItem(context: BrowserContext, collection: string, typeID: string, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/entities`, {
    headers: { "X-Tenant": collection },
    data: { name, entityTypeId: typeID },
  });
  expect(response.status(), await response.text()).toBe(201);
  return ((await response.json()) as { id: string }).id;
}

async function sessionCookie(context: BrowserContext): Promise<string> {
  const cookies = await context.cookies(base);
  const token = cookies.find(cookie => cookie.name === "hb.auth.token");
  expect(token, "a session cookie must exist").toBeTruthy();
  return token!.value;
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
  const body = (await response.json()) as { access_token?: string };
  expect(body.access_token).toBeTruthy();
  return body.access_token!;
}

async function fetchUserID(identity: string = user, token: string = adminToken): Promise<string> {
  const response = await admin.get(
    `${keycloakURL}/admin/realms/${realm}/users?exact=true&username=${encodeURIComponent(identity)}`,
    { headers: { authorization: `Bearer ${token}` } }
  );
  expect(response.ok(), await response.text()).toBeTruthy();
  const users = (await response.json()) as Array<{ id: string }>;
  expect(users[0]?.id, "the imported test identity must exist").toBeTruthy();
  return users[0]!.id;
}

function timestamp(date: Date): string {
  return date.toISOString().replace(/\.\d{3}Z$/, "Z");
}

function required(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`${name} is required`);
  }
  return value;
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}
