# 0013: Repeat personal-data consent gate in the hosted core

- Status: Accepted
- Date: 2026-12-10
- Issue: [#90](https://github.com/dmitriy-konovalov/thingatlas/issues/90)
- Related: [Hosted deployment: repeat personal-data consent](../hosted-pilot.md#repeat-personal-data-consent)

## Context

The hosted cabinet asks existing users to repeat personal-data consent when an
operator publishes an edition with that request, and keeps the only consent
journal. The same decision requires the hosted core to apply the limit: an
already open session must not keep working access, direct working API calls must
be refused, and self-hosted installations must not change.

The core has no legal registry and must not keep a second copy of the user's
choice. It also cannot ask the browser for the choice, because the single screen
lives in the cabinet.

## Decision

1. **Ask the cabinet on authenticated work.** When
   `cloud.personal_data_consent_status_url`,
   `cloud.personal_data_consent_token` and
   `cloud.personal_data_consent_url` are set, the core asks the cabinet's
   status endpoint with the hosted identity key `(iss, sub)`.
2. **One lease, not one call per request.** The answer is cached per identity
   for `cloud.personal_data_consent_lease_seconds` (default 30, maximum 300).
   This bounds how long an open session can outlive a newly effective request
   and how long a grant takes to restore access. A failed call is never cached.
3. **Refuse work, keep the session.** Every authenticated API route except
   sign-out, session renewal and the interactive revocation of a known hosted
   App key by ID (`DELETE /api/v1/users/self/app-keys/{id}`) answers `403` with
   the ordinary error envelope and the stable code
   `personal_data_consent_required` or
   `personal_data_consent_unavailable`. The narrow App-key revocation
   exception lets a user always withdraw a known credential; App-key issuance
   and all working App-key routes keep the ordinary consent check. The cabinet
   screen is in the `X-ThingAtlas-Consent-URL` response header. The interface
   redirects the browser; a direct API client receives the code. No session,
   profile, collection, membership or commercial state changes.
4. **Local and self-hosted accounts are out of scope.** The gate applies only
   to a profile carrying a hosted identity key. A deployment without the whole
   configuration keeps its previous behaviour, and self-hosted mode never
   enables it.

## Consequences

- Hosted work depends on the cabinet for the current answer. A cabinet outage
  keeps work closed after the lease, the same fail-closed choice the cabinet
  makes for its own pages.
- The core keeps no durable consent copy and at most one cabinet call per
  identity per lease.
- Enabling the gate is a deployment decision after both services have been
  checked together; the internal SaaS stand carries the configuration for that
  check.
