# ThingAtlas hosted deployment

Hosted mode is opt-in (`HBOX_CLOUD_ENABLED=true`). Run one ThingAtlas process
against a PostgreSQL database and private persistent storage, behind an HTTPS
reverse proxy. Self-hosted installations keep their existing configuration.

For the hosted identity integration profile, see the
[Hosted identity contract v1](hosted-identity-v1.md). Hosted identity sign-in
runs through the same OIDC login endpoints as self-hosted OIDC; the core applies
the hosted admission rules when cloud mode is enabled. A hosted profile starts
without a collection and may create its own once the instance has recorded a
fresh commercial snapshot for that identity. Member invitations flow is
unchanged.

## Deployment

Run the published core image from
[ThingAtlas container image](container-image.md). Pin it by digest; the same
image runs self-hosted and hosted mode.

Example environment for the ThingAtlas process. Supply secrets through your
deployment's secret manager and replace the example hosts and addresses.

```dotenv
HBOX_MODE=production
HBOX_AUTH_API_KEY_PEPPER=<random secret of at least 32 bytes>
HBOX_CLOUD_ENABLED=true
HBOX_CLOUD_INSTANCE_ID=<stable lowercase UUID for this logical instance>
HBOX_CLOUD_SERVICE_TOKEN=<unique random lifecycle token for this instance>
HBOX_CLOUD_COMMERCIAL_TOKEN=<unique random commercial delivery token>
HBOX_CLOUD_USAGE_TOKEN=<unique random read-only usage token>
# Optional private hosted MCP adapter channel. Leave empty to keep the private
# listener off. The credential must differ from every other cloud credential.
HBOX_CLOUD_MCP_CHANNEL_TOKEN=<unique MCP channel credential>
# Empty host binds loopback only; set the private interface/network address
# explicitly when the adapter runs in a separate process or container.
HBOX_CLOUD_MCP_INTERNAL_HOST=127.0.0.1
HBOX_CLOUD_MCP_INTERNAL_PORT=7746
# Hosted App-key account admission and current subscription reads. Both token
# values must differ from every other cloud credential. App-key working access
# fails closed when the account-status source is not configured; a partial
# subscription pair leaves the subscription read unavailable (503).
HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_URL=https://cabinet.example.com/api/service/v1/hosted-account/status
HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_TOKEN=<unique read-only account-status credential>
HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_LEASE_SECONDS=60
HBOX_CLOUD_SUBSCRIPTION_URL=https://billing.example.com/api/service/v1/current-subscription
HBOX_CLOUD_SUBSCRIPTION_TOKEN=<unique read-only subscription credential>
HBOX_CLOUD_CORRESPONDING_SOURCE_URL=https://github.com/dmitriy-konovalov/thingatlas/tree/{commit}
# Cabinet account screens. Signed-in hosted users open their email in the
# sidebar to reach the cabinet home and use the profile password action to open
# the cabinet's stable /account/password screen. Both are required absolute
# HTTPS URLs; the password address must point at that route.
HBOX_CLOUD_CABINET_HOME_URL=https://cabinet.example.com/account
HBOX_CLOUD_CABINET_PASSWORD_URL=https://cabinet.example.com/account/password
# Optional address of this deployment's own help site. When set, interface
# help links point here; unset keeps the upstream HomeBox links.
HBOX_CLOUD_DOCS_URL=https://help.example.com
# Repeat personal-data consent. Set all three to ask the cabinet whether a
# signed-in hosted identity may keep working; unset keeps the gate off, which
# is the only value in self-hosted mode. The token is shared with the cabinet's
# status endpoint and must differ from every other cloud credential. The lease
# bounds how long one cabinet answer may stand (default 30, maximum 300).
HBOX_CLOUD_PERSONAL_DATA_CONSENT_STATUS_URL=https://cabinet.example.com/api/service/v1/personal-data-consent/status
HBOX_CLOUD_PERSONAL_DATA_CONSENT_TOKEN=<shared consent-status credential>
HBOX_CLOUD_PERSONAL_DATA_CONSENT_URL=https://cabinet.example.com/consent/personal-data
HBOX_CLOUD_PERSONAL_DATA_CONSENT_LEASE_SECONDS=30
HBOX_CLOUD_REVOCATION_JOURNAL_URL=postgresql://revocation:<journal password>@revocation-postgres:5432/thingatlas_revocation?sslmode=require
HBOX_CLOUD_REVOCATION_WRITER_GENERATION=1
HBOX_OPTIONS_HOSTNAME=https://inventory.example.com
HBOX_OPTIONS_TRUST_PROXY=true
# Set false for hosted identity-only sign-in. Local login can stay enabled
# while existing local accounts remain usable.
HBOX_OPTIONS_ALLOW_LOCAL_LOGIN=true
HBOX_OIDC_ENABLED=true
HBOX_OIDC_ISSUER_URL=https://identity.example.com
HBOX_OIDC_CLIENT_ID=thingatlas
HBOX_OIDC_CLIENT_SECRET=<OIDC client secret>
HBOX_OIDC_SCOPE="openid email"
# Optional post-logout destination followed by the browser after the provider
# ends the SSO session. Unset keeps the core origin root.
HBOX_OIDC_POST_LOGOUT_REDIRECT_URL=https://landing.example.com/
# Optional addressed-invitation round trip. Set both or neither. The cabinet
# entry point receives only an opaque continuation handle; the resume URL is
# this instance's own HTTPS endpoint.
HBOX_OIDC_CABINET_REGISTRATION_URL=https://cabinet.example.com/register
HBOX_OIDC_INVITATION_RESUME_URL=https://inventory.example.com/api/v1/groups/invitations/resume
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
# Collection archive (ZIP) import limit in MiB. Match the reverse-proxy body
# limit and give the worker temporary space for the largest archive.
HBOX_WEB_MAX_IMPORT_SIZE=2048
# Ordinary upload and CSV import limit in MiB; multipart memory threshold in MiB.
HBOX_WEB_MAX_UPLOAD_SIZE=10
HBOX_WEB_MAX_PARSE_MEMORY=64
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
  requests at the edge. When hosted MCP is enabled, keep its private listener
  off the public origin and reachable only by the MCP adapter.
- Allow large collection archive uploads at the proxy: set
  `client_max_body_size` at least to `HBOX_WEB_MAX_IMPORT_SIZE` plus multipart
  overhead (2048 MiB by default), set `proxy_request_buffering off` so the
  archive streams to the core, and allow long `proxy_read_timeout` and
  `proxy_send_timeout` values; see the
  [Proxying guide](src/content/docs/en/quick-start/configure/proxy.mdx).
  Give the import worker enough free space in its temporary directory
  (`TMPDIR`, or the container temporary filesystem) for the largest staged
  archive with headroom, separate from persistent collection storage.
- Use an authenticated SMTP relay with STARTTLS. Verify by receiving a member
  invitation and a password-reset email on the deployed instance. The startup
  check validates SMTP settings; successful delivery is verified by the relay.
- Generate `HBOX_AUTH_API_KEY_PEPPER` and the other credentials per instance
  with `openssl rand -base64 48`. Keep the pepper stable across restarts;
  rotating it invalidates issued API keys. Keep the values on the operator side
  and in the matching ThingAtlas deployment.
  Replacing a configured token and restarting invalidates the previous one. The
  service token authorizes collection preparation, operator-initiated closure,
  final deletion and account deletion only; the commercial token authorizes
  snapshot delivery only; the usage token authorizes commercial usage reads
  only. None can act as a user.
- Keep `HBOX_CLOUD_INSTANCE_ID` unchanged across restarts and restores of the
  same logical instance. Use a different lowercase UUID only for an independent
  instance; snapshots delivered for another instance are rejected.

Cloud mode disables unaided registration, external search (including barcode
lookup), self-hosted user API keys, and third-party user notifications.
Hosted SaaS owners use separate hosted App keys described below. User sign-in
uses the hosted identity admission rules below; optional local login remains
available for migrating existing accounts. Existing self-hosted user API keys
are not accepted in this mode. Direct self-service collection deletion is
disabled; the owner closes the collection and may confirm early deletion
through the closure endpoints instead. Members who do not own collections can
delete their accounts from their profile. Owners must have their collections
closed first (`DELETE /api/v1/users/self` returns `409` while they still own a
collection).

Collection import follows [ADR 0023](adr/0023-collection-import-and-legacy-label-origins.md).
In hosted mode the collection owner may import a HomeBox or ThingAtlas
collection archive into an empty collection with `POST /api/v1/group/import`;
any collection member may import a CSV inventory with
`POST /api/v1/entities/import`, as in self-host. The archive job records its
origins and the worker rechecks access before running. `preserveIds=true`
opts in to keeping every original record identifier and rolls the whole import
back when any identifier already exists; import may exceed item, attachment
and storage limits and recalculates `attachments.size_bytes` and
`groups.attachment_bytes` afterwards. Hosted App keys use public REST import
per ADR 0020/0023 (CSV with `write` to any permitted key, archive only to the
owner's key with `write`); hosted MCP import remains excluded by ADR 0021.
The collection field `legacyLabelOrigins` (UI «Прежние адреса этикеток»)
lets old labels keep working and is included in the offline snapshot. Large
uploads use `HBOX_WEB_MAX_IMPORT_SIZE` (2048 MiB default), the proxy settings
and worker temporary space described above; see the [Configuration
guide](src/content/docs/en/quick-start/configure/index.mdx).

## Hosted identity sign-in

Cloud mode accepts the hosted user client from
[Hosted identity contract v1](hosted-identity-v1.md). The regular
`GET /api/v1/users/login/oidc` and callback endpoints start an authorization
code flow with `state`, `nonce`, and PKCE. An ID token is admitted only when it
passes issuer, audience and authorized-party validation, contains a nonempty
`email`, `email_verified` equal to JSON `true`, `registration_complete` in
`realm_roles`, and a `sid` for the provider browser session.

Opening the core without a core session, but with an active provider browser
session, starts one non-interactive attempt: `GET /api/v1/users/login/oidc`
with `silent=1` and an optional same-origin `redirect` adds `prompt=none` to
the authorization request. A successful attempt creates the normal core session
and opens the requested internal page, or the default home when no page was
requested. If the provider needs a password, MFA, consent, or other
interaction, or the attempt fails, the callback returns to the original
internal page with the `oidc_silent=blocked` marker. If the provider cannot be
reached, the core skips the attempt before sending the browser anywhere. In
either case the core login screen stays available for a manual sign-in and no
session or redirect loop is created. A cold start without a local cookie on
`/` or on a direct collection link does not suppress this single attempt because
of the expected anonymous `401`; after an explicit sign-out or a `401` from an
open app, the login screen waits for the user instead of starting another
silent attempt. Only same-origin paths are accepted as a return target; the
callback validates the stored value again.

A hosted core session has a built-in absolute lifetime of 90 days (7,776,000
seconds) from its creation in `HostedSession.CreatedAt`; no configuration is
needed. The OIDC callback and renewal issue the user and attachment tokens
with that shared deadline, and the persistent `hb.auth.token`,
`hb.auth.remember`, `hb.auth.session` and `hb.auth.attachment_token` cookies
all use the same `Expires`. Hosted renewal preserves `hb.auth.remember=true`
and the same hosted-session binding, refuses at or after the deadline, and
never extends it. A session started before this rule adopts the deadline on
its next successful renewal while within the deadline or on a fresh sign-in;
expired tokens and revoked sessions are not restored. Self-hosted OIDC, local
sign-in and tokens without a hosted session keep their previous lifetimes.

The provider still owns SSO timing: Remember Me gives 30 days idle and 90 days
maximum from the SSO session's creation, and sign-in without Remember Me
follows the provider's ordinary rules. A local cookie is not proof of access;
the access lease, introspection, refresh, back-channel logout and explicit
logout rules in [ADR 0009](adr/0009-hosted-session-revocation.md) still apply,
and an unavailable provider never extends the lease.

On the first eligible sign-in the core creates one local profile with a UUID and
no collection. Repeat sign-in, a verified email change, and credential recovery
for the same `(iss, sub)` keep that UUID. The core never looks up or links a
profile by email, so two identities that share an address stay separate; an
email uniqueness conflict denies the new profile and session. The empty profile
opens the normal no-collections state until the owner creates or joins a
collection.

Set `HBOX_OPTIONS_ALLOW_LOCAL_LOGIN=false` for hosted identity-only sign-in.
Leaving it enabled keeps local accounts usable during a migration, but it is
not the hosted identity path.

When `HBOX_OIDC_POST_LOGOUT_REDIRECT_URL` is set, RP-initiated logout asks the
provider to return the browser there after ending the SSO session. The hosted
deployment points it at the public landing so signing out of the core returns
to the landing instead of the core sign-in screen. The value must be an
absolute HTTPS URL without credentials, a fragment or whitespace; when unset,
logout keeps using the core origin root `/`, so self-hosted installations keep
their existing behavior.

## Cabinet account screens

The cabinet owns hosted credentials. Cloud mode requires
`HBOX_CLOUD_CABINET_HOME_URL` and `HBOX_CLOUD_CABINET_PASSWORD_URL`; both must
be absolute HTTPS URLs, and the password address must point at the cabinet's
stable `GET /account/password` route. The core publishes them in
`GET /api/v1/status` as `cabinet.homeUrl` and `cabinet.passwordUrl`.

A signed-in hosted user sees their email in the sidebar instead of the name
greeting; the email links to the cabinet home. The profile's password action
opens the cabinet password screen instead of the local password form, which a
hosted identity cannot use. Self-hosted installations ignore both settings and
keep the greeting and local password form.

## Repeat personal-data consent

The cabinet may ask existing users to repeat personal-data consent from the
effective date of a published edition. The core applies the same limit to the
same hosted identity, including to sessions opened before the request.

When `HBOX_CLOUD_PERSONAL_DATA_CONSENT_STATUS_URL`,
`HBOX_CLOUD_PERSONAL_DATA_CONSENT_TOKEN` and
`HBOX_CLOUD_PERSONAL_DATA_CONSENT_URL` are all set, the core asks the cabinet
for one identity on authenticated API calls:

```http
POST <status URL>
Authorization: Bearer <consent-status credential>

{"iss":"https://identity.example.com","sub":"customer-001"}
```

The cabinet answers `{"restricted":false}` or
`{"restricted":true,"revision":7,"effectiveAt":"..."}`. While restricted, every
authenticated API call except `POST /api/v1/users/logout`,
`POST /api/v1/users/logout/all`, `GET /api/v1/users/refresh` and the
interactive revocation of a known hosted App key
(`DELETE /api/v1/users/self/app-keys/{id}`) answers `403` with the ordinary
error envelope and a stable `code` `personal_data_consent_required` (or
`personal_data_consent_unavailable`). App-key issuance and all working App-key
routes keep the ordinary consent check. The
cabinet's single consent screen is in the `X-ThingAtlas-Consent-URL` response
header, and the interface sends the browser there. The core never revokes the session, changes a
collection or touches the commercial state for a pending or declined choice.

One answer is reused for at most
`HBOX_CLOUD_PERSONAL_DATA_CONSENT_LEASE_SECONDS` seconds, so an explicit grant
resumes the same session after at most the lease and a newly effective request
reaches an open session within it. A failed status call is never cached and
keeps hosted work closed, matching the cabinet's own rule. Local accounts and
self-hosted installations have no hosted identity key and are never gated. Set
all three values together, or none. The token is a separate credential and must
differ from the lifecycle, commercial and usage tokens.

## Hosted App keys

A signed-in hosted profile with an interactive session manages named App keys
for scripts and automations through the profile screen or directly through
`GET`/`POST /api/v1/users/self/app-keys` and
`DELETE /api/v1/users/self/app-keys/{id}`. Management routes accept only the
interactive session, never an App key. Creation names the key, chooses an
expiration (30 days by default, a future date, or `noExpiration: true`) and
lists at least one collection with `read` or `write` access; `write` includes
`read`. The core freshly rechecks the cabinet account status and every selected
collection's current membership and ordinary access before issuing the key,
and rejects the whole request if any selection is inaccessible. Collections and
access are fixed and cannot be edited later.

The secret is shown once at creation and only its keyed hash is stored. Send it
only as `Authorization: Bearer <secret>` over HTTPS. Single-collection routes
require the explicit `X-Tenant` UUID; there is no default collection or
`tenant` query switching. Only the documented method/path allowlist is
available: read inventory, statistics, label images (never `print=true`),
reports, exports and file downloads; write adds the listed inventory
mutations. Key/profile/session/membership/invitation/collection administration,
import, bulk actions, notifiers, WebSocket and service API are refused.
MCP is available only through the separate hosted MCP channel, the same App
key and a fresh, restore-valid enabled personal `mcp` capability; see the
[hosted MCP contract](hosted-mcp-v1.md) and
[ADR 0021](adr/0021-hosted-mcp-app-key-channel.md).
`GET /api/v1/users/self` returns only the owner's ID, name and email for an App
key; `GET /api/v1/users/self/commercial-usage` and the new
`GET /api/v1/users/self/subscription` return the owner-wide usage and the
billing-backed plan, state and current paid period end without a selected
collection.

Working App-key requests require the cabinet's read-only account status answer
for the exact `(iss, sub)` identity. A positive answer can be reused for at
most `HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_LEASE_SECONDS` (default and maximum 60)
seconds from the start of the check; a confirmed denial replaces it immediately
and failures are never cached. Timeout, malformed or unavailable answers close
access without revoking the key. Revoked and expired keys are rejected before
any IdP check. Browser sign-out, logout-all and global session revocation do
not revoke App keys; blocking the account closes them until a fresh positive
check after unblock. Deleting the profile removes its keys. A restored instance
deletes every App key from the backup, including indefinite ones.

Exports started by an App key remember the key ID and collection, recheck
access before building and before publishing, and delete an unpublished archive
when access is lost. In-flight attachment and archive downloads recheck access
and stop delivery when the key, account, membership or collection closes. The
configuration requires `HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_URL` and
`HBOX_CLOUD_HOSTED_ACCOUNT_STATUS_TOKEN`; an unconfigured status source fails
closed. `HBOX_CLOUD_SUBSCRIPTION_URL` and `HBOX_CLOUD_SUBSCRIPTION_TOKEN`
enable the current-subscription read; a partial pair leaves it unavailable.
Each token is dedicated and must differ from every other cloud credential.

## Morning maintenance email reminders

A hosted collection owner can enable a managed morning email summary of the
maintenance scheduled for today from the collection's Notifications screen
(«Уведомления») or through the API. The setting is stored per collection, is
off by default for new and existing collections, and has no separate plan
entitlement. Hosted mode accepts only this managed email setting: it has no
custom recipient addresses, no custom URLs and no tariff feature. Self-hosted
installations keep their existing third-party notifier screen unchanged.

Only the collection owner with ordinary access can read or change the setting:

```http
GET /api/v1/groups/notifications
Authorization: Bearer <session token>
X-Tenant: <collection UUID>

{"maintenanceRemindersEnabled": false}
```

```http
PUT /api/v1/groups/notifications
Authorization: Bearer <session token>
X-Tenant: <collection UUID>
Content-Type: application/json

{"maintenanceRemindersEnabled": true}
```

The route is available only in cloud mode. A member of the collection, an
owner or member of another collection, and an owner whose ordinary access is
closed receive `403`; a missing or unauthorized tenant is refused. While a
restored instance awaits reconciliation, `GET` stays available when the
collection is otherwise accessible and `PUT` returns `503` because restore
writes are closed. A collection refused by the verification journal returns
`503` because its access cannot be verified.

The background worker runs for hosted collections whose owner enabled the
setting and makes its first attempt from **08:00 in one shared deployment
timezone**. It queries the existing scheduled maintenance entries for the
current deployment-local calendar day (the same scheduled predicate as the
maintenance log). If there are no scheduled entries, no email is sent. The
message contains only the local date, the number of scheduled works and a link
to that collection's maintenance screen
(`/maintenance?collection=<collection UUID>`). Maintenance entry names are
never included. The link contains no credential; when an unauthenticated user
opens it, the normal sign-in flow returns to it, and the web client selects the
collection named in the link instead of the previously selected collection.

Before every attempt the worker rechecks the setting, the current owner,
ordinary collection access, the verification journal and the restore/recovery
gate, reopening the state for each send. Disabling the setting, closing or
deleting the collection, losing ordinary access or changing the owner stops the
attempt. While an instance restore is not reconciled, or the journal cannot
verify the collection, no summary is sent. A summary is attempted at most once
per collection and deployment-local calendar day. The durable delivery row is
claimed before SMTP; an accepted summary or an outcome whose acceptance is
unknown is never retried, including after a restart or concurrent runs. Only a
confirmed temporary failure before the server accepts the message returns the
row to retryable for another attempt on the same local day. Old days are never
caught up.

### Deployment configuration contract

The email sender address is the existing core mailer `From` address. Set
`HBOX_MAILER_FROM` to the same address used by the billing service's
subscription-expiry service emails:

```dotenv
HBOX_MAILER_HOST=smtp.example.com
HBOX_MAILER_PORT=587
HBOX_MAILER_USERNAME=<SMTP user>
HBOX_MAILER_PASSWORD=<SMTP password>
HBOX_MAILER_FROM=noreply@thingatlas.ru
# Optional display name used in service mail From headers. When unset, existing
# defaults remain (for example ThingAtlas for maintenance summaries and Homebox
# for password resets).
HBOX_MAILER_FROM_NAME=Атлас Вещей
```

`HBOX_MAILER_FROM` is the bare envelope and header address shared with the
billing service. `HBOX_MAILER_FROM_NAME` sets the human-readable display name
in the `From` header, so the delivered header is
`Атлас Вещей <noreply@thingatlas.ru>` when both values are configured.

The shared deployment timezone is an IANA name. It decides both the 08:00
first attempt and the local calendar day used for the maintenance query and
the idempotency key. It defaults to `UTC`; production should set the shared
service timezone explicitly:

```dotenv
HBOX_CLOUD_MAINTENANCE_REMINDER_TIMEZONE=Europe/Moscow
```

Recipient addresses are read fresh from the identity provider before every
send through a **separate server-side read-only client**, never from the saved
profile email. Configure Keycloak's read-only user lookup contract with a
dedicated confidential service-account client in the same realm as the user
issuer, granted only the read-only `view-users` role (never `manage-users` or
realm administration). The core requests a client-credentials token with HTTP
Basic client authentication, then calls `GET <users URL>/<sub>` with that
bearer token. A complete group is required; partial configuration is a startup
error, and if the group is omitted reminders stay fail-closed with no email:

```dotenv
HBOX_CLOUD_IDENTITY_READ_ISSUER_URL=https://identity.example.com/realms/thingatlas
HBOX_CLOUD_IDENTITY_READ_TOKEN_URL=https://identity.example.com/realms/thingatlas/protocol/openid-connect/token
HBOX_CLOUD_IDENTITY_READ_USERS_URL=https://identity.example.com/admin/realms/thingatlas/users
HBOX_CLOUD_IDENTITY_READ_CLIENT_ID=thingatlas-reminder-reader
HBOX_CLOUD_IDENTITY_READ_CLIENT_SECRET=<read-only client secret>
```

The issuer must match the owner profile's exact `iss`. The users URL must be
the provider's users endpoint where appending `/<sub>` resolves the identity.
The client accepts only a response with `emailVerified: true` (or
`email_verified: true`) and a valid single address in `email`. A verified email
change is used on the next send without the owner signing in again. If the
address is not currently confirmed, is missing, or the read source is
unavailable or malformed, the core does not send and never falls back to the
stored profile email. This read-only user lookup is separate from the existing
account status contract, which continues to return only the access decision.
The production values and delivery of both billing expiry mail and these
reminders on the shared stand remain the deployment task.

Operational logs use the `hosted.maintenance_reminder` event with only stable
result codes such as `sent`, `smtp_retryable`, `delivery_unknown`,
`delivery_failed`, `identity_unavailable`, `identity_unverified`, `disabled`,
`ordinary_access_closed` and `restore_gate_closed`, plus the collection UUID.
Email addresses, message bodies, SMTP replies and secrets are never logged.
The state machine and failure classification are covered by focused tests:

```bash
cd backend && go test ./pkgs/mailer ./internal/core/services ./internal/sys/config ./app/api -run 'TestMailer|TestIdentityReadClient|TestMaintenanceReminder|TestCloudHostedNotification|TestSelfHostHasNoHostedNotification|TestValidateCloudMaintenanceReminder|Test_Config_FullMarshal' -count=1
cd backend && go test ./internal/data/migrations -run 'HostedMaintenanceReminderMigration' -count=1
```

`TestPostgresHostedMaintenanceReminderMigration` runs when `TEST_POSTGRES_URL`
points at a disposable PostgreSQL instance.

## Shared visitor analytics consent and Yandex Metrika

In hosted mode the core joins the landing's shared visitor analytics choice.
The landing, cabinet, Russian help and core use one signed cookie on the
deployment's parent domain and one Yandex Metrika counter. The landing remains
the only writer of the choice and the only owner of the consent journal; the
core only verifies the cookie and the current published revision on the server.

Set all four values to turn the feature on, and use the same counter and secret
as the SaaS deployment:

| Variable | Purpose |
| --- | --- |
| `HBOX_CLOUD_YANDEX_METRIKA_COUNTER_ID` | The one shared Yandex Metrika counter number (not a secret) |
| `HBOX_CLOUD_ANALYTICS_CONSENT_SECRET` (or `HBOX_CLOUD_ANALYTICS_CONSENT_SECRET_FILE`) | Shared cookie signing secret, at least 32 characters. The `_FILE` variant reads the trimmed secret from a mounted file and is used only when the direct value is empty |
| `HBOX_CLOUD_ANALYTICS_CONSENT_COOKIE_DOMAIN` | Parent-domain cookie `Domain` used for verification and cleanup, for example `.thingatlas.ru` |
| `HBOX_CLOUD_ANALYTICS_LANDING_URL` | Base URL of the landing for the current-revision contract, consent action and settings page |

Missing or invalid values never stop the core: they leave analytics and the
banner off (fail closed), and without a valid landing URL the interface shows
no analytics controls at all. Standalone mode ignores these settings and leaves
the SPA document unchanged. The secret is never logged or placed in the served
shell.

The core consumes the landing public contract:

- `GET <LANDING_URL>/analytics/consent/current` without caching returns
  `{revisionId, revision, publishedAt, legalRevisionPath}` for the current
  published `analytics-consent` revision. `404` (nothing published), `503`
  (registry unavailable), a timeout or a malformed answer keeps the banner and
  analytics off.
- The shared cookie is `__Secure-analytics-consent` on HTTPS and
  `analytics-consent` over HTTP, with value
  `v1.<base64url(payload)>.<HMAC-SHA256 signature>` and payload
  `{v:1, visitorId, decision, revisionId}`. The core accepts it only when the
  signature verifies, the fields are valid, `decision` is `granted` and
  `revisionId` matches the current published revision. On HTTPS only the
  `__Secure-` name is accepted.
- The SPA banner form posts `decision`, `revisionId` and the absolute current
  core page as `returnTo` to `<LANDING_URL>/analytics/consent`. The landing
  records the choice in billing, writes the shared cookie only after a
  confirmed write, and redirects back with the `analytics` notice
  (`saved`, `changed`, `unavailable`, `writeFailed`, `invalid`). The core
  shows the matching Russian notice. The profile page links «Настройки
  аналитики» to `<LANDING_URL>/analytics/?returnTo=<encoded profile URL>`.
  Closing the banner hides it only in the current page; it writes no cookie or
  storage.

When the server verifies a current `granted` choice it passes the consent state
into the SPA shell. Only on a non-sensitive route does it also inject the
Yandex Metrika loader and the counter number. The tag initializes with
`{defer: true, clickmap: true, trackLinks: true, accurateTrackBounce: true,
webvisor: false}`.
The core never emits the `<noscript>` `/watch/` pixel, `preload`, `preconnect`
or `dns-prefetch` to `mc.yandex.ru`, and never enables Webvisor, form recording,
`UserID`, visitor parameters or ecommerce. SPA route changes send `hit` with a
normalized path only: query, hash, emails, UUIDs, numeric ids and long hex ids
are removed or replaced by `:email` / `:id`.

Sensitive routes are fixed in code and tests: `/` (sign-in),
`/forgot-password`, `/reset-password`, `/consent`, `/personal-data-consent`,
`/profile` (account deletion and settings), `/collection/members`,
`/collection/invites`, `/auth`, `/maintenance`, `/api`, `/ws`, `/swagger`,
`/healthz` and `/readyz`. The tag is not loaded and `init`/`hit` are not called
there even with a valid grant. A sensitive initial document contains no tag or
counter parameters; if the SPA moves from a tracked page to a sensitive route,
it pauses the counter with `destruct` and sends no hit until returning to a
non-sensitive route.

When there is no current grant (declined, absent, stale, invalid or unavailable
revision), the core sends `Set-Cookie` expirations for accessible `_ym_*`
cookies on its own host and on the configured parent domain, injects no tag,
and the interface also clears Metrika keys from `localStorage` and
`sessionStorage` and any accessible `_ym_*` cookies. Cookies that Yandex sets on
its own domains (`yandexuid` and others) are not accessible to the site and
cannot be removed by the core; this limitation is documented for users and
operators. The owner must publish an `analytics-consent` revision mentioning
Yandex Metrika and all components (and the privacy policy) before deploying,
and add the core address to the counter's additional addresses.

## Help site

A hosted deployment can point the interface help link at its own documentation
with the optional `HBOX_CLOUD_DOCS_URL`. The address must be an absolute HTTPS
URL and is published in `GET /api/v1/status` as `docs.url`; the help icon on the
sign-in page links to `<address>/`.

Leave it unset to keep the upstream HomeBox documentation links. Help pages
that the deployment documentation does not cover yet (the tips pages and the
API reference) keep their upstream addresses in every mode, so they never
break. Self-hosted installations ignore the setting.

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
screens and on the profile page of the signed-in application. On the profile the
offer is the last block, after the account deletion action. The profile stays
reachable without a collection and while commercial access is inactive, so the
offer is available through ordinary core navigation even when the user signed in
directly through the identity provider. The signed-in footer does not repeat it.
It is not gated by commercial rights, so it remains available while ordinary
access is blocked.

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

Hosted membership removal, confirmed collection closure or cancellation, final
collection deletion and the owner's early confirmation, and one-time invitation
revocation, replacement and use are recorded in a separate PostgreSQL journal
before the working database changes. The journal is the durable authority for
these effects: after a working-database restore, startup replays both journal
streams and re-applies every operation the older copy is missing. Closure replay
restores the original notification and deadline. A replayed final deletion marks
the collection closed and the startup cleanup removes the restored rows again.
Invitation replay keeps a used, revoked or replaced link unacceptable; it never
stores a raw link secret. While serving collection data the application holds
the journal fence, so a writer whose generation has been superseded can no
longer authorize access, and a collection is served only when both its
revocation and lifecycle positions have been applied.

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
that collection, so recovery does not require a restart. Replay applies the
lifecycle stream before the revocation stream: a replayed invitation acceptance
may restore the membership it created, and the later revocation then removes
that exact membership incarnation, so an older backup cannot revive a removed
member. See
[the membership revocation ADR](adr/0008-durable-membership-revocations.md) and
the complete [instance restore procedure](hosted-restore.md).

## Service API

All service operations require HTTPS, a JSON request and the `Authorization:
Bearer` header with the credential that covers that operation. Snapshot
delivery uses the commercial token; commercial usage reads use the read-only
usage token; preparation, preparation cancellation, operator-initiated closure,
final collection deletion and account deletion use the lifecycle service token.
User sessions, attachment tokens, user API keys and the other service
credentials do not authorize an operation. Missing or incorrect credentials
return `401`; requests without HTTPS return `403`; invalid request data returns
`400`. Commercial validation and acknowledgement codes are defined in the
snapshot contract.

### Record a commercial snapshot

The commercial service delivers the owner's statement of rights with
`PUT /api/service/v1/commercial-snapshots`, authenticated by the separate
commercial credential for this instance. The complete wire contract, validation
and acknowledgement rules are in
[Hosted commercial snapshot contract v1](hosted-commercial-snapshot-v1.md).
ThingAtlas stores the revision and both scope outcomes atomically, acknowledges
a new revision only after it is durable, and returns the recorded result for an
exact replay, a stale revision or a conflicting same-revision delivery.

A delivery can arrive before the owner's first sign-in. It is matched to the
hosted identity key `(iss, sub)` and creates no profile, collection or
membership. Without a committed, fresh snapshot the owner's collections and
collection creation are closed.

### Read commercial usage

The trusted hosted client reads one profile's factual usage and the limits the
core applies with:

```http
POST /api/service/v1/commercial-usage
Authorization: Bearer <usage-read token>

{"issuer":"https://identity.example.com","subject":"customer-001"}
```

The request carries the two strings of the
[hosted identity key](hosted-identity-v1.md#hosted-identity-key) the client
obtained from a verified hosted session: `issuer` holds the key's issuer and
`subject` its subject. Both are compared exactly and case-sensitively, without
normalization; the selected collection, browser data and a core session play no
part. This is the only route the read-only usage
token authorizes: it cannot deliver snapshots, prepare, close or delete
collections or accounts, and the lifecycle, commercial and user credentials
cannot read usage.

The response is the owner-wide summary with the same quota accounting and JSON
shape as the owner-facing `GET /api/v1/users/self/commercial-usage` route,
without the user envelope, and carries `Cache-Control: no-store`:

```json
{
  "limitsActive": true,
  "collectionPlaces": {"used": 2, "limit": 3},
  "items": {"used": 10, "limit": 100},
  "attachmentBytes": {"used": 4096, "limit": 1048576},
  "guests": {"used": 1}
}
```

The read never creates a profile, collection or membership and never changes
data. A missing or malformed request returns `400 Bad Request` with
`{"code":"invalidRequest"}`. An identity whose profile has not been created
returns `404 Not Found` with `{"code":"profile_not_created"}`, even when a
snapshot or preparation already exists for it. A storage failure returns
`503 Service Unavailable` with `{"code":"unavailable"}`, so a client does not
mistake it for empty usage.

`limitsActive` is `true` only while a fresh enabled owned-collections snapshot
applies. Without current rights the factual counters stay visible, every
`limit` is absent and `limitsActive` is `false`. An active zero limit is a real
`"limit": 0`. An active snapshot that omits `guests` leaves guest membership
unlimited, so `guests.limit` is absent. The route exists only in hosted mode.

### Create a collection

A signed-in hosted owner creates their own collection with the ordinary user
endpoint:

```http
POST /api/v1/groups
Authorization: Bearer <session token>

{"name":"First household"}
```

ThingAtlas checks the owner's fresh enabled `ownedCollections` scope and
reserves one collection place in the same transaction as the insert. The
response is the usual collection object (`201 Created`). At the slot limit, or
without a fresh snapshot, creation returns `403 Forbidden` and leaves no
partial collection. Every owner collection occupies a place, including paused,
closing and over-limit collections; only deletion frees one. A self-hosted
instance keeps autonomous collection creation without snapshots.

### Prepare a collection for an owner

An authorized operator can reserve a place for a known hosted identity before
its owner signs in, including an identity without a local profile:

```http
POST /api/service/v1/collections
Authorization: Bearer <lifecycle service token>

{
  "operationId": "b3b2c0e8-93e5-4f0f-8122-7d0d6c7a8f01",
  "name": "Family archive",
  "identity": {"iss": "https://identity.example.com", "sub": "customer-001"}
}
```

The response is `201 Created` with the collection ID and a one-time
`token` for the preparation link. The place is counted with the identity's
owned collections in the same transaction, so preparation and self-service
creation share one allowance. The prepared collection is not usable until its
owner confirms. Repeating the same `operationId` returns `200 OK` with
`"alreadyPrepared":true` and the same collection without a new link; the
previously delivered link stays valid. Use
`POST /api/service/v1/collections/{collectionId}/preparation-invitation` to
explicitly replace the link for an existing preparation; that revokes the old
link.

The owner opens the link, signs in with the matching hosted identity and
explicitly confirms it with
`POST /api/v1/groups/invitations/{invitationId}/confirm`. The automatic
post-sign-in member-invitation acceptance does not confirm a preparation.
Opening the link or signing in alone does not confirm it either.
Confirmation rechecks the fresh enabled `ownedCollections` scope but does not
require another free place, so a reduced slot count does not invalidate the
reservation. A pause or expiry refuses confirmation without consuming the
link. Revocation, reissue or expiry of the link does not cancel the
preparation. Only
`DELETE /api/service/v1/collections/{collectionId}/preparation` cancels an
unconfirmed preparation and frees its place; pause and closure never do. The
cancellation is journaled, so a restore of an older working copy cannot
resurrect the reservation or its link.

### Grow item and attachment usage

The owner's `limits.items` and `limits.attachmentBytes` apply to the combined
usage of all their retained collections, including collections past their
place allowance. Every saved non-location entity counts as one item, archived
records included; locations do not count. Original attachment bytes count once
per distinct blob in one collection, and the same blob stored in another
collection counts again. Derived previews count only against the collection's
technical [attachment ceiling](adr/0005-per-collection-attachment-ceiling.md).

Creating, copying or instantiating a template item, converting a location into
an item, and uploading a new original reserve growth against the owner's
current snapshot in the same transaction as the write. The owner row serializes
concurrent growth in different collections, including requests from invited
members. A downgrade keeps existing collections
and data on the new terms: a write that would raise usage above a reduced
limit returns `403 Forbidden`, while reads, exports, deletes and writes that
reuse an already-counted blob continue. Self-hosted collections never consult
commercial limits.

### Accept a guest

The optional owner `limits.guests` bounds the number of distinct people who
are concurrently members of the owner's collections. A person in several of
those collections counts once; the owner, prepared collections and pending
invitations do not count, and issuing an invitation never consumes a place.
Accepting an ordinary member invitation (or registering through a legacy
invitation link) reserves a place for a new person in the same transaction as
the membership, serialized per owner across the journal write so acceptances
into different collections cannot exceed the allowance. A person
already counted may join another collection. At zero, at the limit or above
it, a new distinct guest receives `403 Forbidden` with
`"code":"guestLimitReached"` and both the invitation and the place stay
unchanged. Lowering the limit keeps existing memberships, and revoking the last
of a guest's memberships frees a place. Self-hosted collections keep autonomous
membership.

A snapshot without `guests` leaves guest membership unlimited. Because an
older core treats `guests` as an unknown mandatory limit and closes the owned
scope, upgrade every core before the commercial service starts sending the
field.

### Close a collection

The owner closes their own collection with:

```http
POST /api/v1/groups/closure
Authorization: Bearer <session token>
```

No request body is required. The owner's confirmation is the notification:
ordinary use stops immediately and the export window is thirty calendar days
from the moment of confirmation. A successful request returns `200 OK`:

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

Only the collection owner may call it. A member of the collection, a user of
another collection and the commercial credential are refused. The collection
settings page in the web client exposes the same close, cancel and early-delete
actions to the owner. Repeating the request while the closure is open returns
the recorded state and does not move the deadline. After the window has ended
or early deletion is confirmed, a new closure returns `409 Conflict`.

Closure is separate from commercial rights. Ordinary use stops immediately,
including inventory, search, attachments, live events, invitation creation, and
invitation acceptance. The owner keeps sign-in, collection management and
export. A later fresh snapshot, a renewal, a pause or a plan change does not
cancel the closure. The owner may create and download exports until the
deadline; an archive also keeps the ordinary seven-day retention and is refused
after the deadline.

An operator may also record a closure for account deletion or recovery with
`PUT /api/service/v1/collections/{collectionId}/closure`:

```json
{"revision":1,"notifiedAt":"2026-12-05T12:00:00Z"}
```

`revision` is a positive integer that orders closure and cancellation actions
for the collection. `notifiedAt` is the RFC 3339 time when the owner is
notified. It must not be more than a minute in the future; the allowance covers
clock skew between the operator and ThingAtlas. A successful request records
the closure, the notification, and a deadline thirty calendar days after the
notification.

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

The owner cancels their own closure while the export window is open and early
deletion has not been confirmed:

```http
DELETE /api/v1/groups/closure
Authorization: Bearer <session token>
```

No request body is required. Cancellation returns `200 OK` with the same
response shape and `"state":"cancelled"`, or `"closure":null` when there is
nothing to cancel. A repeated cancellation is safe. Only the owner may call it.
Cancelling after the export deadline or after early deletion is confirmed
returns `409 Conflict`; deletion is then the only remaining outcome. Ordinary
use returns when the current membership is valid and the owner's fresh enabled
scope allows it.

An operator may cancel with `DELETE /api/service/v1/collections/{collectionId}/closure`
and a positive revision:

```json
{"revision":2}
```

A lower revision is stale and returns the current state, and a repeated
cancellation at the same revision is safe.

### Confirm early deletion

`POST /api/v1/groups/deletion-confirmation`

The owner explicitly gives up the rest of an active export window. Ordinary
access, owner management and export creation or download stop immediately,
including for an archive already built. The confirmation records the durable
final ban; the background sweep then performs the cleanup within 24 hours, so
no operator call is required.

```json
{"collectionId":"e6d69985-23a9-4779-a00a-e239cb77f6a1","confirmedAt":"2026-12-07T12:00:00Z","status":"pending"}
```

Only the owner may confirm. A collection without an active closure, or one
whose deadline already passed, returns `409 Conflict`. An exact repeat is safe.

### Finalize collection deletion

`PUT /api/service/v1/collections/{collectionId}/deletion`

```json
{"operationId":"4b5d2e01-7a0b-4f38-a3a4-8b6cbf2e5e91"}
```

The operation is allowed after the export deadline or after the owner's early
confirmation. Before either, it returns `409 Conflict` with
`{"code":"notEligible"}`. The final ban is durable in the lifecycle journal
before a successful response. Cleanup then removes working rows, attachments,
thumbnails, export archives and staging files under the collection prefix. A
background sweep finalizes a collection whose window ended or whose owner
confirmed early, without waiting for the operator call, so the 24-hour cleanup
bound holds without an operator at all. Cleanup is retried automatically and by
a repeat; a failure returns `202 Accepted` with `"status":"pending"` or
`"status":"retry_required"` and `lastError`, while a completed operation returns
`200 OK` with `"status":"completed"`. The same operation ID returns the same
state, and a different ID for the same collection resolves to the recorded
operation; an ID already used for another collection returns `409 Conflict`
with `{"code":"operationConflict"}`.

### Delete an account

`PUT /api/service/v1/accounts/deletion`

```json
{
  "operationId":"b26dbb1a-4cc2-4e0f-bb8c-6b4d1f1a2f4e",
  "identity":{"iss":"https://identity.example.com","sub":"customer-001"},
  "identityDeleted": false
}
```

Without `identityDeleted`, the request blocks new owned collections,
preparations and preparation confirmations for the identity, cancels
unfinished preparations and starts the ordinary thirty-day closure for owned
collections that are not already closing. It never shortens an existing export
window. While own collections remain, the response is
`"status":"collections_pending"`. After they are gone it returns
`"status":"identity_pending"` and the operator removes the external identity in
the provider.

Repeat the same operation with `"identityDeleted": true` after the provider
identity is gone. The core ends every session and credential for the local
profile, then removes the profile and its memberships; the response is
`"status":"completed"`. Asking for the identity step while an owned collection
still exists returns `409 Conflict` with `{"code":"collectionsPending"}`. An
exact retry is safe, and a different operation ID for the same identity returns
`409 Conflict`. Other people's collections and their data are untouched.

### Restore an instance

The operator starts a restored working copy with
`HBOX_CLOUD_RESTORE_BACKUP_ID` and `HBOX_CLOUD_RESTORE_CONSISTENT_POINT` and a
higher writer generation. Startup ends restored sessions and derived tokens,
cancels unfinished work, verifies collection files and keeps writes closed.
`GET /api/service/v1/restore` reports the phase, per-collection file gate and
recomputed accounting; `POST /api/service/v1/restore/reconcile` opens writes
after the shared accounting and queue reconciliation. Commercial rights still
require the producer to redeliver its latest revision. See the
[instance restore procedure](hosted-restore.md).

## Additional collections and membership

Every owner creation adds one independent collection. The owner's allowance
`collectionSlots` is the number of places across all their collections, and one
fresh snapshot applies to every collection they own. Invitations belong to a
single collection.

The collection owner invites members from the collection's Invites screen and
shares the invitation link. A new recipient registers through that link and an
existing account signs in and accepts the same link; either way the account
joins the existing collection, receives no separate collection, and needs no
commercial rights of their own. If the owner's snapshot carries `limits.guests`,
a new distinct person also needs a free [guest place](#accept-a-guest). Only the
owner can create or revoke invitations and
remove members. Members may share an active collection's inventory but cannot
administer it.

For the hosted identity profile, invitations are addressed to one stable key or
verified email and follow the [browser-bound continuation and OIDC
acceptance](hosted-identity-v1.md#addressed-invitations) instead. The local
registration path above remains only for links issued before that profile was
enabled.

While a hosted owner has no fresh enabled scope, or a collection has an active
confirmed closure, ordinary use stops and the collection cannot create
new invitations; previously issued invitations cannot be accepted, including by
registration. The owner keeps access to collection management, invitation and
membership revocation, and export while a closure window is open. A fresh
snapshot restores ordinary access for current memberships only when no active
closure remains; a removed membership is not restored, another owner's
collections are unaffected, and non-revoked invitations keep their original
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

`cd backend && go test ./app/api -run TestCloudCommercialSnapshotDelivery -count=1`
checks the dedicated credential, HTTPS, instance scope, validation, replay,
stale and conflicting revisions, partial application and error bodies through
the real router.

`cd backend && go test ./app/api -run 'TestCloudServiceCommercialUsage|TestSelfHostHasNoServiceCommercialUsageEndpoint' -count=1`
checks the read-only service credential, HTTPS, exact identity matching,
profile isolation, inactive rights, real zero and unlimited limits, the
`profile_not_created` and `unavailable` outcomes, and that the route and its
credential do not exist outside hosted mode or beyond reading usage.

`cd backend && go test ./app/api -run TestCloudCollectionCreationFollowsSnapshot -count=1`
checks closed creation before confirmation, atomic slot reservation, expiry,
recovery by a fresh revision, and that another owner's snapshot does not change
this owner's rights.

`cd backend && go test ./app/api -run 'TestCloudCommercialRightChanges|TestCloudCommercialSnapshotExpiryAndReplay|TestCloudCommercialPartialApplication' -count=1`
checks one HTTP revision transition across every collection of one owner and
its members, an unaffected second owner, an active session during a pause, the
exclusive `expiresAt` boundary, expiry without a newer delivery, replay and
stale revisions that grant nothing, and partial application with an independent
scope result.

`cd backend && go test ./app/api -run TestCloudAttachmentTransferStopsWhenRightChanges -count=1`
checks that an attachment transfer already under way stops delivering when the
owner's ordinary access closes.

`cd backend && go test ./internal/core/services -run TestHostedExportBackgroundAccessFollowsCommercialScope -count=1`
checks that a member's queued export stops before publishing when ordinary
access closes, while the owner's basic export remains the documented exception.

`cd backend && go test ./app/api -run TestCloudAdditionalCollectionsAndMemberInvitations -count=1`
checks a hosted owner with several collections, member invitations for new and
existing accounts, owner-only management, blocked invitation creation and
acceptance while the scope is closed, allowed revocation, and membership and
invitation state after a fresh revision.

`cd backend && go test ./app/api -run TestCloudCollectionClosureThroughServiceAPI -count=1`
checks the operator closure procedure, idempotent close and cancel requests,
blocked ordinary and attachment access, the owner's bounded export window, and
refusal after the deadline.

`cd backend && go test ./app/api -run 'TestCloudOwnerClosesAndCancelsOwnCollection|TestCloudOwnerClosesCollectionWithoutActiveCommercialRights|TestCloudOwnerClosesAfterOperatorCancellationWithoutClosure|TestCloudOwnerClosureWindowAndEarlyDeletionClampTransitions' -count=1`
checks owner self-service close and cancel, idempotent repeats, owner-only
authorization across collections, commercial activity that does not change the
closure, continuation after an operator cancellation, ended-window and
early-deletion clamping, and cleanup without an operator.

`cd backend && go test ./app/api -run 'TestCloudCollectionExportWindowMatrix|TestHostedPreparation' -count=1`
checks the export permission matrix inside a closure window and the operator
preparation, confirmation, slot, pause, downgrade, reissue and cancel rules.

`cd backend && go test ./app/api -run 'TestCloudCollectionFinalDeletion|TestCloudAccountDeletion|TestCloudCollectionDeletion' -count=1`
checks the window and owner-confirmed deletion paths, immediate access and
archive closure, cleanup of rows and blobs, retry after a partial failure, the
owner/member account order, the creation and confirmation block, and that
another owner's collection survives.

`cd backend && go test ./app/api -run 'TestHostedClosureJournal|TestCloudOwnerClosureJournalReplaysAfterOlderCopy|TestCloudOwnerClosureRetryAfterLostApply|TestPreparationJournal|TestPreparationCancellationIsJournaled|TestAddressedInvitationJournal|TestInvitationJournalFailureKeepsAcceptanceClosed|TestLifecycleJournalUnavailableClosesAccess|TestCollectionDeletionJournalKeepsBanAfterOlderCopy' -count=1`
uses the independent journal and requires `TEST_POSTGRES_URL`. It checks replay
of owner and operator closure and cancellation without a deadline shift,
invitation use and revocation replay, preparation confirmation replay, local
apply failure, and unavailable journal behavior.

Set `TEST_POSTGRES_URL` to a disposable PostgreSQL instance with permission to
create test databases, then run
`cd backend && go test ./app/api -run '^TestCloudMembershipRevocation' -count=1`.
This checks retries, restart after interrupted apply, writer fencing, file and
event access, and scoped and journal-wide failure.

For a deployment smoke test, deliver a snapshot through the public HTTPS
endpoint, sign the owner in through the hosted identity provider, create a
collection, and verify that inventory reads and writes follow the recorded
scope and its expiry.

The hosted stand's browser check keeps the public `correspondingSource` offer
verified over the TLS boundary. Run `stand/hosted-pilot/up.sh`, then
`stand/hosted-pilot/run-browser-check.sh`.

Shared analytics consent is covered by focused Go and frontend checks:

```bash
cd backend && go test ./internal/sys/config ./internal/sys/analyticsconsent ./app/api -run 'Analytics|Consent|SPAHandler' -count=1
cd frontend && pnpm exec vitest --run --config ./test/vitest.config.ts lib/analytics components/App localization/saas-locales.test.ts
```

The browser scenario in `frontend/test/e2e/hosted-analytics.browser.spec.ts`
checks no `mc.yandex.ru` requests before consent or after a decline, the
non-blocking banner and exact revision/settings links, the central landing form,
the tagged counter with Webvisor off, normalized SPA hits, stopping hits on
sensitive routes, cleanup of `_ym_*` cookies and Metrika storage, and the
disabled incomplete/standalone state. It runs in the regular Playwright E2E
suite against the mocked API and a simulated hosted shell state; the server
shell injection, cookie verification and Set-Cookie cleanup are verified by the
Go handler tests against a mock landing contract.

For the whole pilot profile in one reproducible run, use
[`stand/hosted-readiness`](../stand/hosted-readiness/README.md). It covers the
hosted identity scenario, inventory search and photos, commercial delivery
retries, growth limits, closure and deletion, the load profile and the exact
source offer. See [Verify the hosted pilot profile](hosted-readiness.md).

The hosted identity stand also runs the identity, invitation and owner
collection lifecycle browser scenarios, including close, cancel and early
deletion from the collection settings page. Run
`stand/hosted-identity/run.sh`.
