# Hosted identity stand

A reproducible local and CI stand for the session-termination and addressed
invitation parts of
[`docs/hosted-identity-v1.md`](../../docs/hosted-identity-v1.md). It runs the
real ThingAtlas core from the checked-out commit, a pinned Keycloak, and a
second independent OIDC client that stands in for the hosted cabinet. It needs
no private checkout, external identity provider or production secret.

| Piece | Stand-in |
| --- | --- |
| Core | Production image built from this commit, hosted mode |
| Identity provider | `quay.io/keycloak/keycloak:26.8.2` (digest pinned), imported test realm |
| Second client | `stand/hosted-identity/testclient`, own client registration, local session, back-channel endpoint and registration return |
| Back-channel delivery control | `stand/hosted-identity/gateway`, a reverse proxy that can drop deliveries |
| HTTPS | Run-local CA and a certificate for `localhost`, `client.localhost` and `keycloak.localhost` |
| Data | Disposable PostgreSQL, revocation journal, Keycloak database and app volumes |
| Browser | Chromium through Playwright |

Everything listens on one HTTPS port (`9443` by default): Caddy routes
`https://localhost`, `https://client.localhost` and
`https://keycloak.localhost` to the core, the second client and the provider.
The provider's internal back-channel URL is HTTP to the gateway or the second
client, because it never leaves the Compose network.

Local runs use `THINGATLAS_IDENTITY_PROJECT=thingatlas-hosted-identity`,
`THINGATLAS_IDENTITY_PORT=9443` and `THINGATLAS_GATEWAY_PORT=18081` unless
overridden. CI assigns a unique Compose project, volumes and ports per job/run
with these same variables. Cleanup removes only that project's resources.

## Usage

Prerequisites: Docker with Compose, Node 24, pnpm, and Playwright's
Chromium with its system libraries (see
[`.github/SELF_HOSTED_RUNNER.md`](../../.github/SELF_HOSTED_RUNNER.md)).

```bash
cd frontend && pnpm install --frozen-lockfile --store-dir "$HOME/.pnpm-store"
stand/hosted-identity/run.sh
```

`run.sh` is the single entry point for local runs and PR CI. It:

1. removes earlier containers, volumes and generated credentials;
2. builds the core from `git rev-parse HEAD`, the second client and the
   delivery gateway;
3. renders a test-only realm with per-run client secrets and user password;
4. starts the stand behind the run-local HTTPS boundary;
5. runs `frontend/test/e2e/hosted-identity.browser.spec.ts` in Chromium;
6. on failure collects token-free diagnostics under `.runtime/artifacts`;
7. removes containers, volumes and temporary data.

For a persistent interactive stand:

```bash
stand/hosted-identity/up.sh
stand/hosted-identity/down.sh --volumes
```

`up.sh` reuses `.runtime/secrets.env` and `.data/certs` if present. Remove
volumes before changing generated credentials.

## What the scenario checks

1. **Sign-out of one browser.** Browser A signs in to the core and the second
   client. Logout from the core ends both A sessions and A's SSO session;
   browser B and its refresh keep working. The run repeats with logout started
   in the second client. Keycloak's actual back-channel delivery is required:
   the gateway and second-client counters must show applied notifications.
2. **Global revocation without notifications.** Back-channel delivery is
   dropped in both clients. Keycloak's Admin REST logs out all user sessions.
   The core must answer `401` on its protected route no later than the contract
   bound, through its introspection lease. A new sign-in is allowed afterwards,
   while the old cookie stays `401`.
3. **Block, separately.** Delivery is dropped again; the identity is disabled
   and all sessions are logged out. The protected route stops, a fresh sign-in
   is refused while blocked, and after unblocking an old cookie stays `401`
   while a fresh sign-in works.
4. **Commercial pause in an open tab.** The scenario delivers an enabled
   commercial snapshot for the test identity, creates a collection, and opens
   the collection in a browser tab. A disabled revision must make the open tab
   explain the denial and stop showing inaccessible content without a manual
   reload or a new sign-in. A short-lived revision that expires with no newer
   delivery must do the same. A fresh enabled revision restores the same tab.
   The hosted session stays active throughout.
5. **Addressed invitations.** The owner creates a hosted collection under a
   delivered owner snapshot and sends a one-use invitation to a second
   Keycloak identity. The recipient starts at the invitation link, passes
   through the cabinet's registration entry point, returns to the configured
   resume URL, completes SSO, and accepts the original invitation from the
   authenticated page. The scenario repeats with that now-existing local
   profile, proves a wrong addressed email is refused, proves a session revoked
   between the OIDC return and the acceptance cannot join, and proves the
   joined member cannot read another collection.
6. **Owner collection lifecycle.** The owner closes a hosted collection from
   the settings page, sees ordinary access stop while export stays available,
   cancels the closure and gets ordinary access back, then closes it again and
   confirms early deletion. The browser checks the controls and the API checks
   the closure state and the immediate export ban.
7. **Hosted App keys with real Keycloak admission.** The owner creates a
   read-only App key for one collection, uses it for the projected profile,
   current subscription and inventory read, proves cross-collection and
   management refusal, signs out the browser without ending the key, blocks
   and unblocks the Keycloak account (the key closes until a fresh positive
   check), and finally revokes the key from an interactive session.

The stand uses `THINGATLAS_SESSION_LEASE=45s` so CI does not wait five minutes.
The scenario asserts the observed interval is below 300 seconds, and the Go
suite verifies the exact 300-second boundary, unavailable introspection and
late notifications with a controlled clock.

Diagnostics contain Compose logs, container status and client counters. They
are redacted for JWTs, bearer values, authorization codes and secrets. Playwright
traces and videos are disabled because they can capture session cookies;
screenshots are kept only for failures.

## Trust and limitations

This is a local approximation, not a deployment. Caddy terminates HTTPS with a
CA generated for the run; the Go services trust it through `SSL_CERT_FILE`, and
the Playwright browser context trusts the run through `ignoreHTTPSErrors`.
Keycloak, PostgreSQL and the test client use disposable test credentials. The
second client implements the session, logout and invitation-continuation
behaviour the scenarios need; it is not the cabinet and does not compute a
commercial plan. The commercial pause scenario delivers a test-only snapshot
directly to the core's service route.

The core runs the standard hosted session and ordinary-access protection
routes. The stand supplies test-only `cloud.instance_id`,
`cloud.commercial_token` and `cloud.usage_token` values so the core can start,
accept the commercial scenarios' deliveries and serve usage reads. The test
client also implements the stand-in read-only account-status endpoint (backed
by the real Keycloak Admin API through a dedicated service account limited to
`view-users` and `query-users`) and a current-subscription projection, with
dedicated test-only credentials, so the App-key scenario exercises the real
provider block and unblock path. The imported identities are test-only.
