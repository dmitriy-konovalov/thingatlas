# ThingAtlas hosted pilot

Hosted mode is opt-in (`HBOX_CLOUD_ENABLED=true`). Run one ThingAtlas process
against a PostgreSQL database and private persistent storage, behind an HTTPS
reverse proxy. Self-hosted installations keep their existing configuration.

For the hosted identity integration profile, see the
[Hosted identity contract v1](hosted-identity-v1.md). Hosted identity sign-in
runs through the same OIDC login endpoints as self-hosted OIDC; the core applies
the hosted admission rules when cloud mode is enabled. The invitation flow is
unchanged, and a hosted profile starts without a collection.

## Deployment

Example environment for the ThingAtlas process. Supply secrets through your
deployment's secret manager and replace the example hosts and addresses.

```dotenv
HBOX_CLOUD_ENABLED=true
HBOX_CLOUD_SERVICE_TOKEN=<unique random token for this instance>
HBOX_CLOUD_CORRESPONDING_SOURCE_URL=https://github.com/dmitriy-konovalov/thingatlas/tree/{commit}
HBOX_CLOUD_REVOCATION_JOURNAL_URL=postgresql://revocation:<journal password>@revocation-postgres:5432/thingatlas_revocation?sslmode=require
HBOX_CLOUD_REVOCATION_WRITER_GENERATION=1
HBOX_OPTIONS_HOSTNAME=https://inventory.example.com
HBOX_OPTIONS_TRUST_PROXY=true
# Set false for hosted identity-only sign-in. Local login can stay enabled
# while existing pilot accounts are migrated.
HBOX_OPTIONS_ALLOW_LOCAL_LOGIN=true
HBOX_OIDC_ENABLED=true
HBOX_OIDC_ISSUER_URL=https://identity.example.com
HBOX_OIDC_CLIENT_ID=thingatlas
HBOX_OIDC_CLIENT_SECRET=<OIDC client secret>
HBOX_OIDC_SCOPE="openid email"
HBOX_DATABASE_DRIVER=postgres
HBOX_DATABASE_HOST=postgres
HBOX_DATABASE_PORT=5432
HBOX_DATABASE_DATABASE=thingatlas
HBOX_DATABASE_USERNAME=thingatlas
HBOX_DATABASE_PASSWORD=<database password>
HBOX_DATABASE_SSL_MODE=require
HBOX_DATABASE_PUBSUB_CONN_STRING="mem://{{ .Topic }}"
HBOX_STORAGE_CONN_STRING=file:///var/lib/thingatlas
HBOX_SEARCH_DRIVER=database
HBOX_MAILER_HOST=smtp.example.com
HBOX_MAILER_PORT=587
HBOX_MAILER_USERNAME=<SMTP user>
HBOX_MAILER_PASSWORD=<SMTP password>
HBOX_MAILER_FROM=invites@example.com
```

- Mount `/var/lib/thingatlas` on a private writable volume. A supported private
  object-storage bucket also works. Do not expose the volume or bucket through
  the proxy. The application authorizes attachment and export downloads.
- Give the membership revocation journal its own PostgreSQL database in a
  separate failure domain. See [Membership revocation journal](#membership-revocation-journal)
  for startup and recovery.
- Publish only the HTTPS proxy. Restrict the upstream listener so only the
  proxy can reach it; overwrite client-supplied `X-Forwarded-*` and `X-Real-IP`
  headers with proxy-generated values. Set `X-Forwarded-Proto: https` on HTTPS
  requests and forward WebSocket upgrades. Terminate or redirect plaintext
  requests at the edge.
- Use an authenticated SMTP relay with STARTTLS. Verify by receiving an owner
  invitation and a password-reset email on the deployed instance. The startup
  check validates SMTP settings; successful delivery is verified by the relay.
- Generate a different operator token per instance with
  `openssl rand -base64 48`. Keep it on the operator side and in the matching
  ThingAtlas deployment. Replacing the configured token and restarting
  invalidates the previous token. The service token grants only the two
  operations below.

Cloud mode disables self-service collection creation, unaided registration,
bulk import, external search (including barcode lookup), user API keys, and
third-party user notifications. User sign-in uses the hosted identity admission
rules below; optional local login remains available for migrating pilot
accounts. Existing user API keys are not accepted in this mode. Self-service collection deletion is disabled. Members who do not
own collections can delete their accounts from their profile. Owners must have
their collections closed first (`DELETE /api/v1/users/self` returns `409` while
they still own a collection).

## Hosted identity sign-in

Cloud mode accepts the hosted user client from
[Hosted identity contract v1](hosted-identity-v1.md). The regular
`GET /api/v1/users/login/oidc` and callback endpoints start an authorization
code flow with `state`, `nonce`, and PKCE. An ID token is admitted only when it
passes issuer, audience and authorized-party validation, contains a nonempty
`email`, `email_verified` equal to JSON `true`, `registration_complete` in
`realm_roles`, and a `sid` for the provider browser session.

On the first eligible sign-in the core creates one local profile with a UUID and
no collection. Repeat sign-in, a verified email change, and credential recovery
for the same `(iss, sub)` keep that UUID. The core never looks up or links a
profile by email, so two identities that share an address stay separate; an
email uniqueness conflict denies the new profile and session. The empty profile
opens the normal no-collections state until the owner creates or joins a
collection.

Set `HBOX_OPTIONS_ALLOW_LOCAL_LOGIN=false` for hosted identity-only sign-in.
Leaving it enabled keeps local accounts usable while an existing pilot is
migrated, but it is not the hosted identity path.

## Corresponding Source offer

AGPLv3 section 13 requires the hosted instance to offer every remote user the
Corresponding Source of the exact deployed version, free of charge. Cloud mode
therefore requires `HBOX_CLOUD_CORRESPONDING_SOURCE_URL`; startup fails when it
is missing.

The value is an HTTPS URL template. `{commit}` is required and is replaced with
the full build commit. `{version}` is optional and is replaced with the build
version. Point the template at the published source archive or the repository
tree for the exact commit, for example:

```dotenv
HBOX_CLOUD_CORRESPONDING_SOURCE_URL=https://github.com/dmitriy-konovalov/thingatlas/tree/{commit}
```

The expanded link is part of the public `GET /api/v1/status` response as
`correspondingSource`, together with the version and commit it was expanded
from. The web client shows the offer on the sign-in and account-recovery
screens and in the application footer. It is not gated by a collection's
subscription activity, so it remains available while ordinary access is
blocked.

### Publish the source for a release

The `Publish Release Binaries` workflow builds and verifies the source archive
on every tag and uploads it to the GitHub release. To reproduce it locally:

```bash
./.github/scripts/corresponding-source.sh \
  --version v1.2.3 \
  --commit "$(git rev-parse v1.2.3)" \
  --output dist
```

The result is `thingatlas-corresponding-source-<version>-<commit>.tar.gz`, a
SHA-256 file, and a `SOURCE_MANIFEST.json` inside the archive that records the
full commit. The archive contains the complete repository at that commit,
including the hosted integration code, the Dockerfile, dependency lock files,
the Taskfile, and this document.

To check an existing archive against the deployed build:

```bash
./.github/scripts/corresponding-source.sh --verify \
  dist/thingatlas-corresponding-source-*.tar.gz \
  --status https://inventory.example.com
```

The script reads `GET /api/v1/status` from that instance and requires the
archive manifest, the running build's version and full commit, and the
`correspondingSource` offer to agree. It also checks the checksum, manifest,
commit identity, and the required build and installation material. Without
`--status`, pass `--commit <commit from GET /api/v1/status>` for an offline
comparison. A normal self-hosted build from the archive
uses only the public toolchain and pinned dependencies; it needs no ThingAtlas
commercial service. The landing page, subscription portal, billing, and
operator tooling are separate deployments. This archive does not determine
whether they are separate works or what their licensing status is.

## Membership revocation journal

Hosted membership removal is recorded in a separate PostgreSQL journal before
the working database changes. The journal is the durable authority for
revocations: after a working-database restore, startup replays the journal and
re-applies every removal the older copy is missing. While serving collection
data the application holds the journal fence, so a writer whose generation has
been superseded can no longer authorize access.

`HBOX_CLOUD_REVOCATION_JOURNAL_URL` names a database on a separate PostgreSQL
instance with independent storage, credentials and backups. The application
creates its own versioned journal tables and refuses a database with the
working `user_groups` table or with the working database's host and port. Keep
`fsync` enabled; journal writes use synchronous commits.

Stop or isolate the old application before a restart or switch. Set
`HBOX_CLOUD_REVOCATION_WRITER_GENERATION` to a strictly higher positive integer
on every start, including after a crash. Generation `1` is suitable for a new
journal. The journal refuses a reused generation and fences an older live
process once the new generation is claimed.

Restore the working database and files in isolation and keep the journal
current. If the journal itself needs recovery, keep the instance closed until
the complete committed journal tail and the last issued generation have been
verified. Replaying an older journal cannot recover missing revocations.
If journal verification is unavailable, the affected collection returns `503`;
if no collection can be independently verified, all collection access is closed.
A committed revocation whose local apply failed is retried on the next access to
that collection, so recovery does not require a restart. See
[the membership revocation ADR](adr/0008-durable-membership-revocations.md).

## Service API

All service operations require HTTPS, `Authorization: Bearer <instance token>` and a
JSON request. Use the service token only in the Authorization header. User
sessions, attachment tokens and user API keys do not authorize any operation.
Missing or incorrect credentials return `401`; requests without HTTPS return
`403`; invalid request data returns `400`.

### Prepare a collection

`POST /api/service/v1/collections`

```json
{"operationId":"household-001","name":"First household","ownerEmail":"owner@example.com"}
```

Successful response (`200 OK`):

```json
{"collectionId":"e6d69985-23a9-4779-a00a-e239cb77f6a1"}
```

Choose a stable operation ID (1–128 bytes). A retry with the same ID and
details returns the same collection UUID. The email address is trimmed and
case-folded; the collection name and operation ID are trimmed. The same ID
with different details returns `409 Conflict`. There is one ID namespace
per instance.

ThingAtlas emails the recipient a one-time confirmation link. They can register
or sign in with the addressed email and confirm in ThingAtlas. Confirmation
does not require activity, but ordinary use requires both a confirmed owner
and a confirmed active state. Sign-in and collection status remain available
when inactive. A collection starts with the standard Item and Location types.

The collection is saved before email delivery. On `503`, retry with the same
operation ID and details. Acknowledged delivery is not normally repeated;
simultaneous requests or an interrupted acknowledgement may resend the same
link. The link expires after seven days. Repeating the operation after expiry
replaces an unconfirmed invitation without creating a collection. Until SMTP
accepts the message, the pending delivery token is stored in the private
database; successful delivery clears the raw token.

### Set activity

This endpoint documents the legacy pilot. Hosted SaaS uses the
[commercial snapshot contract](hosted-commercial-snapshot-v1.md) instead;
the legacy route, credentials and stored activity cannot grant SaaS rights.

`PUT /api/service/v1/collections/{collectionId}/activity`

```json
{"revision":1,"active":true}
```

Revisions are positive signed 64-bit integers, increasing per collection.
Both `active: true` and `active: false` must be sent explicitly. A successful
request returns `200 OK` and the acknowledged `{ "revision": 1, "active": true }`.

- A higher revision is acknowledged after it commits.
- An exact repeat is acknowledged without rewriting the state. A lower
  revision is ignored and returns the current confirmed revision and activity.
- The same revision with the opposite activity returns `409 Conflict`;
  an unknown or unmanaged collection UUID returns `404 Not Found`.

If an acknowledgement is lost, retry the latest desired revision and compare
the response before marking it confirmed. During a delivery outage ThingAtlas
keeps the last confirmed state indefinitely. Without a first confirmation it
denies ordinary access. Keep pending deliveries and alerting in the external
operator system. ThingAtlas logs collection IDs, revisions, accepted activity
and errors; the interface does not carry billing data.

### Close a collection

`PUT /api/service/v1/collections/{collectionId}/closure`

```json
{"revision":1,"notifiedAt":"2026-12-05T12:00:00Z"}
```

`revision` is a positive integer that orders closure and cancellation actions
for the collection. `notifiedAt` is the RFC 3339 time when the owner is
notified. It must not be more than a minute in the future; the allowance covers
clock skew between the operator and ThingAtlas. A successful request records
the closure, the notification, and a deadline thirty calendar days after the
notification, then returns `200 OK`:

```json
{
  "collectionId": "e6d69985-23a9-4779-a00a-e239cb77f6a1",
  "closure": {
    "state": "open",
    "revision": 1,
    "requestedAt": "2026-12-05T12:00:01Z",
    "notifiedAt": "2026-12-05T12:00:00Z",
    "deadlineAt": "2027-01-04T12:00:00Z"
  }
}
```

Closure is separate from activity. Ordinary use stops immediately, including
inventory, search, attachments, live events, invitation creation, and invitation
acceptance. The owner keeps sign-in, collection management and export. A later
subscription renewal does not cancel the closure. The owner may create and
download exports until the deadline; an archive also keeps the ordinary
seven-day retention and is refused after the deadline.

Revisions must increase. A lower revision is stale and returns the current
state without changing the closure, so a delayed delivery cannot reopen a
cancelled collection. An exact retry at the same revision with the same
`notifiedAt` returns the recorded state without moving the deadline. The same
revision with a different notification or action returns `409 Conflict`. A
higher revision may close a cancelled collection again. It cannot reopen a
closure whose deadline has passed; that returns `409 Conflict` because deletion
is then the only remaining outcome. An unknown or unmanaged collection returns
`404 Not Found`.

### Cancel a closure

`DELETE /api/service/v1/collections/{collectionId}/closure`

```json
{"revision":2}
```

Cancellation returns `200 OK` with the same response shape and
`"state":"cancelled"`. It clears the closure only; ordinary use returns when the
owner is confirmed, the current membership is valid, and subscription activity
is confirmed active. A repeated cancellation at the same revision is safe, and
a lower revision is stale and returns the current state. Cancelling an active
closure after its export deadline returns `409 Conflict`; deletion is then the
only remaining outcome. Cancelling a collection that has no closure records the
revision and returns `200 OK` with `"closure": null`.

## Additional collections and membership

Every prepare operation creates one independent collection. An existing account
can own more than one: the operator prepares the next collection for the same
`ownerEmail`, the recipient confirms that one-time owner invitation, and the
account gets an additional owner membership. Repeating the prepare operation
returns the same UUID; activity revisions and invitations belong to a single
collection UUID, so paying for one collection never activates another. A
repeated or already confirmed owner invitation is rejected.

The collection owner invites members from the collection's Invites screen and
shares the invitation link. A new recipient registers through that link and an
existing account signs in and accepts the same link; either way the account
joins the existing collection, receives no separate collection, and needs no
personal subscription. Only the owner can create or revoke invitations and
remove members. Members may share an active collection's inventory but cannot
administer it.

While a hosted collection is inactive, has no confirmed active activity yet,
or has an active operator-confirmed closure, it cannot create new invitations
and previously issued invitations cannot be accepted, including by
registration. The owner keeps access to collection management, invitation and
membership revocation, and export while a closure window is open. Reactivating
the collection restores ordinary access for current memberships only when no
active closure remains; a removed membership is not restored, a second active
collection is unaffected, and non-revoked invitations keep their original
expiry.

### Remove a member

`DELETE /api/v1/groups/members/{userId}` removes a member from the current
collection. In hosted mode the request must carry an `Idempotency-Key` header
whose value is a UUID:

```http
DELETE /api/v1/groups/members/6e0e9d54-4d1a-4e8f-9b2d-7a0a6f4f5b21 HTTP/1.1
Authorization: Bearer <session token>
X-Tenant: <collection UUID>
Idempotency-Key: 3f2a6c1e-8b7d-4f0a-9c3e-2d1b5a6f7e80
```

The key identifies one removal request. The application records it in the
revocation journal before applying the removal to the working database, so a
retry after an uncertain failure resolves to the original outcome instead of
removing a different membership or reporting a misleading error.

- Reuse the same key with the same collection and member whenever the outcome
  is uncertain: `503 Service Unavailable`, a timeout, a connection reset, or
  another network error. A repeat of a request that already committed returns
  `204 No Content` like the original success.
- The same key with a different member or collection returns `409 Conflict`.
  An exact retry also returns `409 Conflict` when a new membership was granted
  after the original operation; the old key must not claim success over the new
  grant. Start a new removal with a fresh UUID in either case.
- A definitive answer ends the operation: `2xx`, `400 Bad Request`, `404 Not
  Found`, or `409 Conflict`. Keep the key on `401`, `403`, `408`, `425`, `429`,
  `5xx`, a timeout, a reset, or another network error because the earlier
  request may have committed. The web client stores the key locally so a reload
  during an uncertain failure retries the same request.
- A missing or non-UUID key is an invalid request (`400 Bad Request`).
  Self-hosted installations do not require the header and ignore it.

## Verification

`cd backend && go test ./app/api -run TestCloudProvisioningThroughHTTP -count=1`
runs the operator simulator against the real router and checks owner
confirmation, replay, stale and conflicting revisions, and ordinary access.

`cd backend && go test ./app/api -run TestCloudAdditionalCollectionsAndMemberInvitations -count=1`
checks an existing account owning a second collection, independent activity,
member invitations for new and existing accounts, owner-only management,
blocked invitation creation and acceptance while inactive, allowed revocation,
and membership and invitation state after reactivation.

`cd backend && go test ./app/api -run TestCloudCollectionClosureThroughServiceAPI -count=1`
checks the operator closure procedure, idempotent close and cancel requests,
blocked ordinary and attachment access while the subscription stays active,
the owner's bounded export window, and refusal after the deadline.

Set `TEST_POSTGRES_URL` to a disposable PostgreSQL instance with permission to
create test databases, then run
`cd backend && go test ./app/api -run '^TestCloudMembershipRevocation' -count=1`.
This checks retries, restart after interrupted apply, writer fencing, file and
event access, and scoped and journal-wide failure.

For a deployment smoke test, use the same operations through its public HTTPS
endpoint, read the actual SMTP invitation, confirm through the app, and verify
that inventory reads and writes track the last acknowledged state.

The hosted-pilot browser scenario also checks that the public status exposes a
`correspondingSource` whose version and full commit match the running build,
and that the offer is visible on the sign-in screen and while a collection is
awaiting activation or inactive. Run it with `stand/hosted-pilot/up.sh` and
`stand/hosted-pilot/run-acceptance.sh`.
