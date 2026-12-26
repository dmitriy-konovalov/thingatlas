import {
  test,
  expect,
  request as playwrightRequest,
  type APIRequestContext,
  type BrowserContext,
  type Page,
} from "@playwright/test";

const base = process.env.E2E_BASE_URL ?? "https://localhost:9443";
const clientURL = process.env.THINGATLAS_TEST_CLIENT_URL ?? "https://client.localhost:9443";
const keycloakURL = process.env.THINGATLAS_KEYCLOAK_URL ?? "https://keycloak.localhost:9443";
const gatewayURL = process.env.THINGATLAS_GATEWAY_URL ?? "http://127.0.0.1:18081";
const realm = process.env.THINGATLAS_IDENTITY_REALM ?? "thingatlas-identity-test";
const user = process.env.THINGATLAS_IDENTITY_USER ?? "identity@example.test";
const invitee = process.env.THINGATLAS_INVITEE_USER ?? "invitee@example.test";
const issuer = required("THINGATLAS_ISSUER");
const cloudInstanceID = required("THINGATLAS_CLOUD_INSTANCE_ID");
const commercialToken = required("THINGATLAS_CLOUD_COMMERCIAL_TOKEN");
const password = required("THINGATLAS_IDENTITY_PASSWORD");
const adminPassword = required("THINGATLAS_KEYCLOAK_ADMIN_PASSWORD");
const leaseSeconds = Number.parseInt(process.env.THINGATLAS_SESSION_LEASE ?? "45s", 10);

const CONTRACT_LIMIT_MS = 300_000;

test.describe.configure({ mode: "serial" });

let admin: APIRequestContext;
let adminToken = "";
let userID = "";

test.beforeAll(async () => {
  expect(leaseSeconds, "the stand lease must stay within the contract ceiling").toBeLessThanOrEqual(300);
  admin = await playwrightRequest.newContext({ ignoreHTTPSErrors: true });
  adminToken = await fetchAdminToken();
  userID = await fetchUserID();
});

test.beforeEach(async () => {
  adminToken = await fetchAdminToken();
});

test.afterAll(async () => {
  await admin?.dispose();
});

test("sign-out in either client ends browser A and leaves browser B active", async ({ browser }) => {
  const browserA = await newContext(browser);
  const browserB = await newContext(browser);

  await loginCore(browserA);
  await loginTestClient(browserA);
  await loginCore(browserB);
  await loginTestClient(browserB);

  // Browser A signs out from the core.
  await logoutCore(browserA);
  await waitForStatus(() => coreSelf(browserA), 401, 15_000);
  await waitForStatus(() => clientMe(browserA), 401, 15_000);
  expect(await clientMe(browserB)).toBe(200);
  expect(statusOf(await coreSelf(browserB))).toBe(200);
  expect(statusOf(await coreRefresh(browserB))).toBe(200);

  // The provider SSO session in browser A ended too: a fresh sign-in attempt
  // must ask for credentials instead of silently reusing the old session.
  const ssoCheck = await browserA.newPage();
  await ssoCheck.goto(`${base}/api/v1/users/login/oidc`);
  await expect(ssoCheck.locator("#username")).toBeVisible({ timeout: 20_000 });
  await ssoCheck.close();

  const gateway = await (await admin.get(`${gatewayURL}/test/state`)).json();
  expect(gateway.targets.core.delivered, "Keycloak must actually deliver the core back-channel token").toBeGreaterThan(
    0
  );
  const clientState = await (await admin.get(`${clientURL}/test/state`)).json();
  expect(clientState.backchannel.applied, "the second client must apply its own back-channel token").toBeGreaterThan(0);

  // Browser A signs back in and signs out from the second client instead.
  await loginCore(browserA);
  await loginTestClient(browserA);
  const clientPage = await browserA.newPage();
  await clientPage.goto(clientURL + "/");
  await clientPage.getByRole("link", { name: "Log out" }).click();
  await clientPage.waitForURL(new RegExp(`^${escapeRegExp(clientURL)}/?$`));
  await clientPage.close();
  await waitForStatus(() => coreSelf(browserA), 401, 15_000);
  await waitForStatus(() => clientMe(browserA), 401, 15_000);
  expect(await clientMe(browserB)).toBe(200);
  const refreshed = await coreRefresh(browserB);
  expect(statusOf(refreshed)).toBe(200);

  await browserA.close();
  await browserB.close();
});

test("hosted users open the configured cabinet account screens", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  const status = (await (await context.request.get(`${base}/api/v1/status`)).json()) as {
    cloud?: boolean;
    cabinet?: { homeUrl: string; passwordUrl: string };
  };
  expect(status.cloud).toBe(true);
  expect(status.cabinet?.homeUrl, "the core must publish the deployed cabinet home").toBe(`${clientURL}/account`);
  expect(status.cabinet?.passwordUrl, "the core must publish the deployed password screen").toBe(
    `${clientURL}/account/password`
  );

  // The sidebar leaves the inventory for the cabinet instead of greeting the
  // hosted user with a name whose settings the core cannot change.
  const home = await context.newPage();
  await home.goto(`${base}/home`);
  const homeLink = home.getByTestId("cabinet-home-link");
  await expect(homeLink).toBeVisible();
  await expect(homeLink).toHaveText(user);
  await expect(homeLink).toHaveAttribute("href", status.cabinet!.homeUrl);
  await Promise.all([home.waitForURL(status.cabinet!.homeUrl), homeLink.click()]);
  await expect(home.getByTestId("cabinet-account")).toBeVisible();

  // The profile keeps no local password form for a hosted identity and sends
  // the user to the cabinet's stable password route.
  const profile = await context.newPage();
  await profile.goto(`${base}/profile`);
  const passwordLink = profile.getByTestId("cabinet-password-link");
  await expect(passwordLink).toBeVisible();
  await expect(passwordLink).toHaveAttribute("href", status.cabinet!.passwordUrl);
  await expect(profile.locator("#current-password")).toHaveCount(0);
  await Promise.all([profile.waitForURL(status.cabinet!.passwordUrl), passwordLink.click()]);
  await expect(profile.getByTestId("cabinet-password")).toBeVisible();
  await context.close();
});

test("an active provider session opens a deep link without a new sign-in", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  // Model a later opening: the provider browser session stays, but the core
  // session is gone.
  await context.clearCookies({ name: /^hb\.auth\./ });
  expect(statusOf(await coreSelf(context)), "the core session must be gone before the opening").toBe(401);

  const page = await context.newPage();
  const silentRequest = page.waitForRequest(
    request => request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1"),
    { timeout: 30_000 }
  );

  const deepLink = "/profile?tab=details";
  await page.goto(`${base}${deepLink}`);
  const requestURL = new URL((await silentRequest).url());
  expect(requestURL.searchParams.get("silent")).toBe("1");
  expect(requestURL.searchParams.get("redirect"), "the original internal route is preserved").toBe(deepLink);
  await expect.poll(async () => statusOf(await coreSelf(context)), { timeout: 30_000 }).toBe(200);
  await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/(profile|no-collections)(\\?.*)?$`), { timeout: 60_000 });
  await context.close();
});

test("an active provider session opens the app root after losing the local cookie", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  // Model a cold start: the provider browser session survives, but the core
  // has no local cookie. The expected anonymous 401 must not suppress the one
  // silent attempt.
  await context.clearCookies({ name: /^hb\.auth\./ });
  expect(statusOf(await coreSelf(context)), "the core session must be gone before the opening").toBe(401);

  const page = await context.newPage();
  let silentAttempts = 0;
  page.on("request", request => {
    if (request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1")) {
      silentAttempts += 1;
    }
  });
  const silentRequest = page.waitForRequest(
    request => request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1"),
    { timeout: 30_000 }
  );

  await page.goto(`${base}/`);
  const requestURL = new URL((await silentRequest).url());
  expect(requestURL.searchParams.get("silent")).toBe("1");
  await expect.poll(async () => statusOf(await coreSelf(context)), { timeout: 30_000 }).toBe(200);
  await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/home`), { timeout: 60_000 });
  expect(silentAttempts, "a cold start may make exactly one silent attempt").toBe(1);
  await context.close();
});

test("a hosted session survives a browser restart and refresh keeps its absolute deadline", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);
  const deadline = await hostedSessionDeadline(context);

  const page = await context.newPage();
  await page.goto(`${base}/home`);
  const refreshStatus = await page.evaluate(async () => (await fetch("/api/v1/users/refresh")).status);
  expect(refreshStatus).toBe(200);
  await page.close();

  // Renew keeps a persistent hosted cookie set with the same absolute deadline.
  const refreshedExpiry = await hostedSessionDeadline(context);
  expect(Math.abs(refreshedExpiry - deadline), "refresh must not slide the deadline").toBeLessThanOrEqual(2);

  // A restarted browser profile keeps the local session cookie and opens the
  // app without another silent OIDC round trip.
  const storage = await context.storageState();
  await context.close();
  const restarted = await browser.newContext({ ignoreHTTPSErrors: true, baseURL: base, storageState: storage });
  try {
    const restartedPage = await restarted.newPage();
    let silentAttempts = 0;
    restartedPage.on("request", request => {
      if (request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1")) {
        silentAttempts += 1;
      }
    });
    await restartedPage.goto(`${base}/home`);
    await expect(restartedPage.getByTestId("logout-button")).toBeVisible({ timeout: 20_000 });
    expect(silentAttempts, "a persisted local session must not need a new silent sign-in").toBe(0);
    expect(statusOf(await coreSelf(restarted))).toBe(200);
  } finally {
    await restarted.close();
  }
});

test("an active provider session opens a direct collection link after losing the local cookie", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);
  await context.clearCookies({ name: /^hb\.auth\./ });
  expect(statusOf(await coreSelf(context)), "the core session must be gone before the opening").toBe(401);

  const page = await context.newPage();
  let silentAttempts = 0;
  page.on("request", request => {
    if (request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1")) {
      silentAttempts += 1;
    }
  });
  const silentRequest = page.waitForRequest(
    request => request.url().includes("/api/v1/users/login/oidc?") && request.url().includes("silent=1")
  );

  const collectionLink = "/collection/members";
  await page.goto(`${base}${collectionLink}`);
  const requestURL = new URL((await silentRequest).url());
  expect(requestURL.searchParams.get("silent")).toBe("1");
  expect(requestURL.searchParams.get("redirect"), "the direct collection route is preserved").toBe(collectionLink);
  await expect.poll(async () => statusOf(await coreSelf(context)), { timeout: 30_000 }).toBe(200);
  await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/(collection/members|no-collections)`), {
    timeout: 60_000,
  });
  expect(silentAttempts, "a direct collection link may make exactly one silent attempt").toBe(1);
  await context.close();
});

test("without a provider session the login screen waits instead of looping", async ({ browser }) => {
  const context = await newContext(browser);
  const page = await context.newPage();
  let silentAttempts = 0;
  page.on("request", request => {
    if (request.url().includes("/api/v1/users/login/oidc?")) {
      silentAttempts += 1;
    }
  });

  await page.goto(`${base}/profile`);
  const manualSignIn = page.getByRole("button", { name: /sign in with your ThingAtlas account/i });
  await expect(manualSignIn).toBeVisible({ timeout: 60_000 });
  await expect.poll(() => silentAttempts, { timeout: 20_000 }).toBe(1);
  await page.waitForTimeout(2_000);
  expect(silentAttempts, "a failed silent attempt must not redirect again").toBe(1);
  await expect(manualSignIn).toBeVisible();
  expect(statusOf(await coreSelf(context)), "a failed silent attempt must not create a session").toBe(401);
  await context.close();
});

test("an explicit sign-out leaves the login screen waiting", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  const page = await context.newPage();
  let silentAttempts = 0;
  page.on("request", request => {
    if (request.url().includes("/api/v1/users/login/oidc?")) {
      silentAttempts += 1;
    }
  });

  await page.goto(`${base}/home`);
  await page.getByTestId("logout-button").click();
  await expect(page).toHaveURL(new RegExp(`^${escapeRegExp(base)}/?$`), { timeout: 60_000 });
  const manualSignIn = page.getByRole("button", { name: /sign in with your ThingAtlas account/i });
  await expect(manualSignIn).toBeVisible();
  await page.waitForTimeout(2_000);
  await expect(manualSignIn, "an explicit sign-out must not sign back in silently").toBeVisible();
  expect(silentAttempts, "an explicit sign-out must not start a silent attempt").toBe(0);
  expect(statusOf(await coreSelf(context)), "an explicit sign-out must not leave a core session").toBe(401);
  await context.close();
});

test("global revocation ends old sessions within the bound without back-channel delivery", async ({ browser }) => {
  const browserA = await newContext(browser);
  const browserB = await newContext(browser);
  await loginCore(browserA);
  await loginCore(browserB);

  const oldCookie = await sessionCookie(browserA);

  await controlDelivery(true);
  const started = Date.now();
  const revoke = await admin.post(`${keycloakURL}/admin/realms/${realm}/users/${userID}/logout`, {
    headers: { authorization: `Bearer ${adminToken}` },
  });
  expect(revoke.ok(), await revoke.text()).toBeTruthy();

  const timeout = Math.min(CONTRACT_LIMIT_MS, leaseSeconds * 1000 + 90_000);
  await waitForStatus(() => coreSelf(browserA), 401, timeout);
  await waitForStatus(() => coreSelf(browserB), 401, timeout);
  const elapsed = Date.now() - started;
  console.log(`global revocation stopped protected access after ${elapsed} ms (lease ${leaseSeconds}s)`);
  expect(elapsed, `revocation must stop access within ${CONTRACT_LIMIT_MS} ms`).toBeLessThan(CONTRACT_LIMIT_MS);

  const gateway = await (await admin.get(`${gatewayURL}/test/state`)).json();
  expect(gateway.targets.core.dropped, "the scenario must have dropped real back-channel delivery").toBeGreaterThan(0);

  // A new sign-in is allowed after revocation, but it never revives the old
  // session or its credentials.
  await loginCore(browserA);
  expect(await statusWithCookie(oldCookie)).toBe(401);

  await controlDelivery(false);
  await browserA.close();
  await browserB.close();
});

test("block denies sign-in until unblock and never revives an old session", async ({ browser }) => {
  const browserA = await newContext(browser);
  const browserB = await newContext(browser);
  await loginCore(browserA);
  await loginCore(browserB);
  const oldCookie = await sessionCookie(browserA);

  await controlDelivery(true);
  const started = Date.now();
  await setUserEnabled(false);
  const revoke = await admin.post(`${keycloakURL}/admin/realms/${realm}/users/${userID}/logout`, {
    headers: { authorization: `Bearer ${adminToken}` },
  });
  expect(revoke.ok(), await revoke.text()).toBeTruthy();

  const timeout = Math.min(CONTRACT_LIMIT_MS, leaseSeconds * 1000 + 90_000);
  await waitForStatus(() => coreSelf(browserA), 401, timeout);
  await waitForStatus(() => coreSelf(browserB), 401, timeout);
  const elapsed = Date.now() - started;
  console.log(`block stopped protected access after ${elapsed} ms (lease ${leaseSeconds}s)`);
  expect(elapsed).toBeLessThan(CONTRACT_LIMIT_MS);

  const blockedContext = await newContext(browser);
  const blockedPage = await blockedContext.newPage();
  await blockedPage.goto(`${base}/api/v1/users/login/oidc`);
  await blockedPage.fill("#username", user);
  await blockedPage.fill("#password", password);
  await blockedPage.click("#kc-login");
  await expect(blockedPage.locator("#input-error, .pf-v5-c-alert, .pf-c-alert, [role=alert]").first()).toContainText(
    /disabled|blocked/i,
    { timeout: 20_000 }
  );
  expect(statusOf(await coreSelf(blockedContext))).toBe(401);
  await blockedContext.close();

  await setUserEnabled(true);
  expect(await statusWithCookie(oldCookie)).toBe(401);

  const fresh = await newContext(browser);
  await loginCore(fresh);
  expect(statusOf(await coreSelf(fresh))).toBe(200);
  await fresh.close();

  await controlDelivery(false);
  await browserA.close();
  await browserB.close();
});

test("an App key reads its scoped data, survives sign-out and closes until the account is unblocked", async ({
  browser,
}) => {
  const owner = await newContext(browser);
  await loginCore(owner);
  await deliverSnapshot("enabled", Date.now(), 10 * 60_000, 10);
  const collection = await createCollection(owner, `App key household ${Date.now()}`);

  const created = await owner.request.post(`${base}/api/v1/users/self/app-keys`, {
    data: {
      name: "Stand automation",
      noExpiration: true,
      collections: [{ collectionId: collection, access: "read" }],
    },
  });
  expect(created.status(), await created.text()).toBe(201);
  const key = (await created.json()) as { id: string; token: string };
  expect(key.token).toBeTruthy();

  const appContext = await playwrightRequest.newContext({
    ignoreHTTPSErrors: true,
    extraHTTPHeaders: { authorization: `Bearer ${key.token}`, "x-tenant": collection },
  });
  try {
    const self = await appContext.get(`${base}/api/v1/users/self`, { failOnStatusCode: false });
    expect(self.status(), await self.text()).toBe(200);
    const profile = (await self.json()) as { item: Record<string, unknown> };
    expect(Object.keys(profile.item).sort()).toEqual(["email", "id", "name"]);

    const subscription = await appContext.get(`${base}/api/v1/users/self/subscription`, {
      failOnStatusCode: false,
    });
    expect(subscription.status(), await subscription.text()).toBe(200);
    const plan = (await subscription.json()) as { item: { plan: { name: string }; state: string } };
    expect(plan.item.plan.name).toBe("Stand plan");
    expect(plan.item.state).toBe("active");

    expect(await appKeyEntityStatus(appContext, "", collection)).toBe(200);
    expect(await appKeyEntityStatus(appContext, "", uuid())).toBe(403);
    // App keys cannot manage themselves or mutate a read-only collection.
    const manage = await appContext.get(`${base}/api/v1/users/self/app-keys`, { failOnStatusCode: false });
    expect(manage.status()).toBe(403);
    const write = await appContext.post(`${base}/api/v1/entities`, {
      data: { name: "Denied" },
      failOnStatusCode: false,
    });
    expect(write.status()).toBe(403);
  } finally {
    await appContext.dispose();
  }

  // Browser sign-out does not revoke the App key.
  await logoutCore(owner);
  await waitForStatus(() => appKeySelfWithToken(key.token), 200, 10_000);

  // Blocking the account closes the App key until a fresh positive check after unblock.
  await setUserEnabled(false);
  await waitForStatus(() => appKeySelfWithToken(key.token), 403, 20_000);
  await setUserEnabled(true);
  await waitForStatus(() => appKeySelfWithToken(key.token), 200, 20_000);

  // A fresh interactive session revokes the key, ending access permanently.
  await loginCore(owner);
  const revoked = await owner.request.delete(`${base}/api/v1/users/self/app-keys/${key.id}`, {
    failOnStatusCode: false,
  });
  expect(revoked.status(), await revoked.text()).toBe(204);
  expect(await appKeySelfWithToken(key.token)).toBe(401);
  await owner.close();
});

async function appKeySelfWithToken(token: string): Promise<number> {
  const context = await playwrightRequest.newContext({
    ignoreHTTPSErrors: true,
    extraHTTPHeaders: { authorization: `Bearer ${token}` },
  });
  try {
    return statusOf(await context.get(`${base}/api/v1/users/self`, { failOnStatusCode: false }));
  } finally {
    await context.dispose();
  }
}

async function appKeyEntityStatus(context: APIRequestContext, path: string, collection: string): Promise<number> {
  const response = await context.get(`${base}/api/v1/entities${path}`, {
    headers: { "x-tenant": collection },
    failOnStatusCode: false,
  });
  return statusOf(response);
}

function uuid(): string {
  return "00000000-0000-4000-8000-000000000000";
}

test("a commercial pause is explained in an already open tab without a reload", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  const revision = Date.now();
  await deliverSnapshot("enabled", revision);
  const created = await context.request.post(`${base}/api/v1/groups`, {
    data: { name: `Browser household ${revision}` },
  });
  expect(created.status(), await created.text()).toBe(201);

  const page = await context.newPage();
  await page.goto(`${base}/home`);
  const content = page.getByText("Quick Statistics", { exact: true });
  await expect(content).toBeVisible({ timeout: 20_000 });

  // Pause the owner's commercial scope through the service route. The open
  // tab's status poll must explain the denial and unmount unavailable content
  // without a reload or a new sign-in.
  await deliverSnapshot("disabled", revision + 1);
  const banner = page.getByRole("status").filter({ hasText: /Access suspended/i });
  await expect(banner).toBeVisible({ timeout: 25_000 });
  await expect(content).toBeHidden({ timeout: 5_000 });
  expect(statusOf(await coreSelf(context)), "the hosted session stays active while commercial access is closed").toBe(
    200
  );

  // A fresh revision reopens ordinary access in the same open tab.
  await deliverSnapshot("enabled", revision + 2);
  await expect(banner).toBeHidden({ timeout: 25_000 });
  await expect(content).toBeVisible({ timeout: 5_000 });

  // After a short-lived revision expires with no further delivery, the open
  // tab must explain the denial again on its own.
  await deliverSnapshot("enabled", revision + 3, 15_000);
  await expect(content).toBeVisible({ timeout: 5_000 });
  await expect(banner).toBeVisible({ timeout: 35_000 });
  await expect(content).toBeHidden({ timeout: 5_000 });
  await deliverSnapshot("enabled", revision + 4);
  await expect(banner).toBeHidden({ timeout: 25_000 });

  await context.close();
});

async function deliverSnapshot(
  status: "enabled" | "disabled",
  revision: number,
  expiresInMs = 10 * 60_000,
  collectionSlots = 5
): Promise<void> {
  const timestamp = (date: Date) => date.toISOString().replace(/\.\d{3}Z$/, "Z");
  const response = await admin.put(`${base}/api/service/v1/commercial-snapshots`, {
    headers: {
      authorization: `Bearer ${commercialToken}`,
      "content-type": "application/json",
    },
    data: {
      version: 1,
      instanceId: cloudInstanceID,
      customerKey: { iss: issuer, sub: userID },
      revision,
      issuedAt: timestamp(new Date(Date.now() - 60_000)),
      expiresAt: timestamp(new Date(Date.now() + expiresInMs)),
      ownedCollections: {
        status,
        features: [],
        requiredRestrictions: {},
        collectionSlots: collectionSlots,
        limits: { items: 5000, attachmentBytes: 3221225472 },
      },
      personalCapabilities: {
        status: "enabled",
        features: ["mcp"],
        requiredRestrictions: {},
      },
    },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
}

test("addressed invitations return the intended recipient after cabinet registration and SSO", async ({ browser }) => {
  const owner = await newContext(browser);
  await loginCore(owner);
  await loginTestClient(owner);
  const ownerIdentity = await clientIdentity(owner);
  const ownerSubject = ownerIdentity.sub as string;
  expect(ownerSubject, "the cabinet and core must share the hosted identity key").toBeTruthy();

  await deliverSnapshot("enabled", Date.now(), 10 * 60_000, 10);

  const joined = await createCollection(owner, "Addressed invitation household");
  const other = await createCollection(owner, "Other household");
  const existing = await createCollection(owner, "Existing member household");
  const manual = await createCollection(owner, "Manual invitation household");
  const revoked = await createCollection(owner, "Revoked session household");

  const joinedInvite = await createInvitation(owner, joined, invitee);
  const existingInvite = await createInvitation(owner, existing, invitee);
  const manualInvite = await createInvitation(owner, manual, invitee);
  const wrongInvite = await createInvitation(owner, other, "someone-else@example.test");
  const revokedInvite = await createInvitation(owner, revoked, invitee);

  // New local profile: cabinet registration, core SSO, then the original
  // invitation is accepted from the authenticated page.
  const recipient = await openInvitation(browser, joinedInvite.token, invitee);
  await waitForMembership(recipient, joined, true);
  expect((await groupIDs(recipient)).sort(), "no personal collection appears for a user who only joins").toEqual(
    [joined].sort()
  );

  // Existing local profile and an already signed-in browser: a fresh cabinet
  // round trip returns to the new invitation, not a previously consumed one.
  await openInvitationInContext(recipient, existingInvite.token);
  await waitForMembership(recipient, existing, true);
  expect((await groupIDs(recipient)).sort(), "the existing profile gains only this membership").toEqual(
    [joined, existing].sort()
  );

  // Entering the same invitation token manually in the hosted join dialog
  // must start the same continuation flow instead of the legacy accept call.
  const manualPage = await recipient.newPage();
  await manualPage.goto(`${base}/home`);
  await manualPage.getByRole("combobox", { name: "Select Collection" }).click();
  await manualPage.getByRole("option", { name: "Join Existing Collection" }).click();
  const manualDialog = manualPage.getByRole("dialog", { name: "Join Collection" });
  await manualDialog.getByRole("textbox", { name: "Collection Invite Code" }).fill(manualInvite.token);
  await manualDialog.getByRole("button", { name: "Join Collection" }).click();
  await waitForMembership(recipient, manual, true);
  expect((await groupIDs(recipient)).sort(), "manual token entry joins the intended collection").toEqual(
    [joined, existing, manual].sort()
  );
  await manualPage.close();

  // An invitation for another verified address is not substituted.
  const rejected = await openInvitation(browser, wrongInvite.token, invitee);
  await new Promise(resolve => setTimeout(resolve, 3_000));
  await waitForMembership(rejected, other, false);

  // Membership in one collection never reaches another collection's data.
  const denied = await recipient.request.get(`${base}/api/v1/entities`, {
    headers: { "X-Tenant": other },
    failOnStatusCode: false,
  });
  expect(denied.status()).toBe(403);

  // Revoke the local hosted session while the accepted page is between the
  // OIDC return and the acceptance request. The held request must be denied,
  // and the invitation must not create a membership.
  const holdPage = await recipient.newPage();
  let heldRoute: import("@playwright/test").Route | undefined;
  const held = new Promise<void>(resolve => {
    void holdPage.route("**/api/v1/groups/invitations/*/accept", route => {
      heldRoute = route;
      resolve();
    });
  });
  await startInvitation(recipient, revokedInvite.token, invitee, holdPage);
  await held;
  const logoutResponse = await recipient.request.post(`${base}/api/v1/users/logout`, { failOnStatusCode: false });
  expect(logoutResponse.status()).toBe(200);
  await heldRoute!.continue();
  await new Promise(resolve => setTimeout(resolve, 3_000));
  expect(
    await memberEmails(owner, revoked),
    "a session revoked before acceptance must not grant membership"
  ).not.toContain(invitee);

  await rejected.close();
  await recipient.close();
  await owner.close();
});

async function newContext(browser: import("@playwright/test").Browser): Promise<BrowserContext> {
  return browser.newContext({ ignoreHTTPSErrors: true, baseURL: base });
}

async function loginCore(context: BrowserContext, email: string = user): Promise<void> {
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
  expect(statusOf(await coreSelf(context)), "the core must accept the hosted session").toBe(200);
}

async function loginTestClient(context: BrowserContext): Promise<void> {
  const page = await context.newPage();
  await page.goto(`${clientURL}/login`);
  await page.waitForURL(new RegExp(`^${escapeRegExp(clientURL)}/?$`), {
    timeout: 60_000,
  });
  await page.close();
  expect(await clientMe(context)).toBe(200);
}

async function logoutCore(context: BrowserContext): Promise<void> {
  const page = await context.newPage();
  await page.goto(`${base}/home`);
  // Use the app sign-out so it clears the local session and follows the
  // RP-initiated logout address exactly as a person would.
  await page.getByTestId("logout-button").click();
  await expect(page).toHaveURL(new RegExp(`^${escapeRegExp(base)}/?$`), { timeout: 60_000 });
  await page.close();
}

async function coreSelf(context: BrowserContext) {
  return context.request.get(`${base}/api/v1/users/self`, {
    failOnStatusCode: false,
  });
}

async function coreRefresh(context: BrowserContext) {
  return context.request.get(`${base}/api/v1/users/refresh`, {
    failOnStatusCode: false,
  });
}

async function clientMe(context: BrowserContext): Promise<number> {
  const response = await context.request.get(`${clientURL}/api/me`, {
    failOnStatusCode: false,
  });
  return statusOf(response);
}

async function waitForStatus(read: () => Promise<unknown>, want: number, timeoutMs: number): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const response = await read();
    if (statusOf(response) === want) {
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 1000));
  }
  throw new Error(`status ${want} was not observed within ${timeoutMs} ms`);
}

function statusOf(response: unknown): number {
  if (typeof response === "number") {
    return response;
  }
  const candidate = response as { status?: (() => number) | number };
  if (typeof candidate.status === "function") {
    return candidate.status();
  }
  return Number(candidate.status);
}

async function sessionCookie(context: BrowserContext): Promise<string> {
  const cookies = await context.cookies(base);
  const token = cookies.find(cookie => cookie.name === "hb.auth.token");
  expect(token, "a session cookie must exist").toBeTruthy();
  return token!.value;
}

async function hostedSessionDeadline(context: BrowserContext): Promise<number> {
  const cookies = await context.cookies(base);
  const names = ["hb.auth.token", "hb.auth.remember", "hb.auth.session", "hb.auth.attachment_token"];
  const found = names.map(name => {
    const cookie = cookies.find(candidate => candidate.name === name);
    expect(cookie, `${name} cookie must exist`).toBeTruthy();
    return cookie!;
  });
  const expected = Math.floor(Date.now() / 1000) + 90 * 24 * 60 * 60;
  const remember = found.find(cookie => cookie.name === "hb.auth.remember")!;
  expect(remember.value).toBe("true");
  for (const cookie of found) {
    const expectedHttpOnly = cookie.name === "hb.auth.token" || cookie.name === "hb.auth.remember";
    expect(cookie.httpOnly, `${cookie.name} HttpOnly`).toBe(expectedHttpOnly);
    expect(cookie.secure).toBe(true);
    expect(cookie.path).toBe("/");
    expect(cookie.expires, `${cookie.name} must persist with a 90-day deadline`).toBeGreaterThan(expected - 300);
    expect(cookie.expires, `${cookie.name} must persist with a 90-day deadline`).toBeLessThan(expected + 300);
  }
  const expiries = found.map(cookie => cookie.expires);
  const minimum = Math.min(...expiries);
  const maximum = Math.max(...expiries);
  expect(maximum - minimum, "auth cookies must share one Expires value").toBeLessThanOrEqual(2);
  return found.find(cookie => cookie.name === "hb.auth.token")!.expires;
}

async function statusWithCookie(rawToken: string): Promise<number> {
  const context = await playwrightRequest.newContext({
    ignoreHTTPSErrors: true,
    extraHTTPHeaders: {
      cookie: `hb.auth.token=${rawToken}; hb.auth.remember=true`,
    },
  });
  try {
    const response = await context.get(`${base}/api/v1/users/self`, {
      failOnStatusCode: false,
    });
    return statusOf(response);
  } finally {
    await context.dispose();
  }
}

async function controlDelivery(drop: boolean): Promise<void> {
  const gateway = await admin.post(`${gatewayURL}/test/delivery`, {
    data: { core: drop, client: drop },
  });
  expect(gateway.ok(), await gateway.text()).toBeTruthy();
  const client = await admin.post(`${clientURL}/test/delivery`, {
    data: { drop },
  });
  expect(client.ok(), await client.text()).toBeTruthy();
}

async function setUserEnabled(enabled: boolean): Promise<void> {
  const response = await admin.put(`${keycloakURL}/admin/realms/${realm}/users/${userID}`, {
    headers: {
      authorization: `Bearer ${adminToken}`,
      "content-type": "application/json",
    },
    data: { enabled },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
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

async function fetchUserID(): Promise<string> {
  const response = await admin.get(
    `${keycloakURL}/admin/realms/${realm}/users?exact=true&username=${encodeURIComponent(user)}`,
    { headers: { authorization: `Bearer ${adminToken}` } }
  );
  expect(response.ok(), await response.text()).toBeTruthy();
  const users = (await response.json()) as Array<{ id: string }>;
  expect(users[0]?.id, "the imported test identity must exist").toBeTruthy();
  return users[0]!.id;
}

async function clientIdentity(context: BrowserContext): Promise<Record<string, unknown>> {
  const response = await context.request.get(`${clientURL}/api/me`);
  expect(response.ok(), await response.text()).toBeTruthy();
  return (await response.json()) as Record<string, unknown>;
}

async function createCollection(context: BrowserContext, name: string): Promise<string> {
  const response = await context.request.post(`${base}/api/v1/groups`, { data: { name } });
  expect(response.status(), await response.text()).toBe(201);
  const body = (await response.json()) as { id: string };
  expect(body.id).toBeTruthy();
  return body.id;
}

async function createInvitation(
  context: BrowserContext,
  collection: string,
  recipientEmail: string
): Promise<{ id: string; token: string }> {
  const response = await context.request.post(`${base}/api/v1/groups/invitations`, {
    headers: { "X-Tenant": collection },
    data: {
      uses: 1,
      expiresAt: new Date(Date.now() + 7 * 24 * 60 * 60 * 1000).toISOString(),
      recipientEmail,
    },
  });
  expect(response.status(), await response.text()).toBe(201);
  const body = (await response.json()) as { id: string; token: string };
  expect(body.id).toBeTruthy();
  expect(body.token).toBeTruthy();
  return body;
}

async function openInvitation(
  browser: import("@playwright/test").Browser,
  token: string,
  email: string
): Promise<BrowserContext> {
  const context = await newContext(browser);
  await startInvitation(context, token, email);
  return context;
}

async function openInvitationInContext(context: BrowserContext, token: string): Promise<void> {
  await startInvitation(context, token, invitee);
}

async function startInvitation(
  context: BrowserContext,
  token: string,
  email: string,
  existingPage?: import("@playwright/test").Page
): Promise<import("@playwright/test").Page> {
  const page = existingPage ?? (await context.newPage());
  await page.goto(`${base}/api/v1/groups/invitations/continue?token=${encodeURIComponent(token)}`);
  if (
    await page
      .locator("#username")
      .isVisible()
      .catch(() => false)
  ) {
    await page.fill("#username", email);
    await page.fill("#password", password);
    await page.click("#kc-login");
  }
  await page.waitForURL(new RegExp(`^${escapeRegExp(base)}/home`), { timeout: 60_000 });
  // Leave the page open: it performs the one-time acceptance after the OIDC
  // callback, and closing it would abort that request.
  return page;
}

async function memberEmails(context: BrowserContext, collection: string): Promise<string[]> {
  const response = await context.request.get(`${base}/api/v1/groups/members`, {
    headers: { "X-Tenant": collection },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
  const body = (await response.json()) as Array<{ email: string }>;
  return body.map(member => member.email);
}

async function groupIDs(context: BrowserContext): Promise<string[]> {
  const response = await context.request.get(`${base}/api/v1/groups/all`);
  expect(response.ok(), await response.text()).toBeTruthy();
  const body = (await response.json()) as Array<{ id: string }>;
  return body.map(group => group.id);
}

async function waitForMembership(context: BrowserContext, collection: string, present: boolean): Promise<void> {
  await expect.poll(async () => (await groupIDs(context)).includes(collection), { timeout: 30_000 }).toBe(present);
}

test("the owner closes, cancels and deletes a hosted collection from settings", async ({ browser }) => {
  const context = await newContext(browser);
  await loginCore(context);

  const revision = Date.now();
  await deliverSnapshot("enabled", revision, undefined, 10);
  const collection = await createCollection(context, `Lifecycle household ${revision}`);

  const page = await context.newPage();
  await page.goto(`${base}/home`);
  await page.evaluate(
    ({ key, id }) => {
      const prefs = JSON.parse(localStorage.getItem(key) ?? "{}") as Record<string, unknown>;
      prefs.collectionId = id;
      localStorage.setItem(key, JSON.stringify(prefs));
    },
    { key: "homebox/preferences/location", id: collection }
  );
  await page.goto(`${base}/collection/settings`);

  const closeButton = page.getByRole("button", { name: "Close collection" });
  await expect(closeButton).toBeVisible({ timeout: 20_000 });

  await closeButton.click();
  await confirmDialog(page);
  await expect(
    page.getByText(
      "The collection is closing. Ordinary access is blocked, but you can still export data until the deadline."
    )
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Cancel closure" })).toBeVisible();
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: /closing/i })
      .first()
  ).toBeVisible();
  await expect.poll(() => closureState(context, collection)).toBe("open");
  expect(await collectionAccess(context, collection), "ordinary access stops after closing").toBe(403);

  await page.getByRole("button", { name: "Cancel closure" }).click();
  await confirmDialog(page);
  await expect(closeButton).toBeVisible({ timeout: 15_000 });
  await expect.poll(() => closureState(context, collection)).toBe("cancelled");
  expect(await collectionAccess(context, collection), "cancellation restores ordinary access").toBe(200);

  await closeButton.click();
  await confirmDialog(page);
  const deleteButton = page.getByRole("button", { name: "Delete now" });
  await expect(deleteButton).toBeVisible();
  await deleteButton.click();
  await confirmDialog(page);
  await expect.poll(() => exportStatus(context, collection), "early deletion stops exports immediately").toBe(403);
  expect(await closureState(context, collection), "the final ban remains until cleanup").toBe("open");

  await context.close();
});

async function confirmDialog(page: Page): Promise<void> {
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Confirm" }).click();
}

async function closureState(context: BrowserContext, collection: string): Promise<string | null> {
  const response = await context.request.get(`${base}/api/v1/groups/all`);
  expect(response.ok(), await response.text()).toBeTruthy();
  const groups = (await response.json()) as Array<{ id: string; closure?: { state: string } }>;
  return groups.find(group => group.id === collection)?.closure?.state ?? null;
}

async function collectionAccess(context: BrowserContext, collection: string): Promise<number> {
  const response = await context.request.get(`${base}/api/v1/entities`, {
    headers: { "X-Tenant": collection },
  });
  return response.status();
}

async function exportStatus(context: BrowserContext, collection: string): Promise<number> {
  const response = await context.request.post(`${base}/api/v1/group/exports`, {
    headers: { "X-Tenant": collection },
  });
  return response.status();
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function required(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`${name} is required; run the scenario through stand/hosted-identity/run.sh`);
  }
  return value;
}
