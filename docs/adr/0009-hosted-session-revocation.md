# Bind hosted sessions to provider state

Status: Accepted for the hosted MVP

The hosted identity contract requires application sessions to end when the
OpenID Provider ends the browser session or revokes the identity, even when a
logout notification is lost. ThingAtlas therefore stores one hosted session
row per application session, bound to `(iss, sub)` and `sid`, together with the
server-held access, refresh and ID tokens. Both the user token and its derived
attachment token reference that row. Ending the session marks it revoked and
deletes every derived token, so ordinary HTTP, refresh, direct attachment
delivery and open streams stop together.

## Access lease

A hosted session may grant access only inside a bounded lease. Before a lease
starts or renews, ThingAtlas asks the provider's introspection endpoint about
the server-held access token. The lease deadline starts when that check starts,
never later, and is capped at 300 seconds and at the access token's expiry. An
expired access token is renewed with the server-held refresh token first; a
definitive refresh refusal ends the session. A negative introspection result
ends the session immediately. If introspection is unavailable, the lease is not
extended and access is denied at its current deadline. A late successful
response does not move the deadline; the repository accepts only a check newer
than the one already recorded.

## Local session lifetime

A local hosted session has an absolute lifetime of **90 days (7,776,000
seconds)** from its `CreatedAt`. The hosted OIDC callback and every successful
renewal issue the user token and its attachment token with a shared `Expires`
at exactly that deadline. Renewal checks the access lease as before, computes
the remaining lifetime from the original deadline and refuses at or after it,
so rotating tokens never extends the session. The browser cookies
`hb.auth.token`, `hb.auth.remember`, `hb.auth.session` and
`hb.auth.attachment_token` are persistent with that same `Expires`; hosted
renewal keeps `hb.auth.remember=true`. Self-hosted OIDC, local login and tokens
without a hosted session keep their previous one-week or four-week TTLs.

The absolute deadline is enforced whenever a token bound to a hosted session is
validated, including tokens issued before this rule existed. It does not depend
on the result of the provider access check. A live session started before the
rule adopts the deadline on its next successful renewal while before that
deadline; a fresh OIDC sign-in starts a new hosted session. Expired tokens and
revoked sessions are never revived.

A persistent local cookie authorizes nothing by itself: ordinary requests,
renewals, direct attachment delivery, open streams and background effects still
require the bounded access lease above. The provider owns SSO timing; for
example Remember Me gives 30 days idle and 90 days maximum from the provider
SSO session's creation, while sign-in without Remember Me follows the
provider's ordinary lifetime. The core keeps no separate human-activity timer.

## Notifications

`POST /api/v1/users/login/oidc/backchannel-logout` validates the signed logout
token (signature, issuer, audience, lifetime, `iat`, the back-channel logout
event, no `nonce`, and `jti`) before changing anything. A `sid` token ends only
sessions bound to that provider browser session, filtered by the subject when
the token carries one. A subject-wide token ends sessions created before the
notification's `iat`; a newer session is never ended by an older notification.
When the notification and a local session fall in the same second, the
notification does not revoke it; instead the lease is shortened, so the next
access checks current status by introspection. `(iss, jti)` is stored so a
duplicate delivery has no further effect.

## RP-initiated logout

Normal sign-out ends the local session first and returns the provider's
`end_session_endpoint` address with the session's ID-token hint. The browser
follows that address, so the provider's own cookie participates and its
`sid`-scoped notification reaches both clients. If the provider cannot be
reached, the local session is already gone and the client does not claim that
SSO sign-out completed.

## Background effects

An export started from a hosted session records that session. Before the worker
commits the artifact or publishes its completion, it rechecks the session. A
revoked or expired session fails the job and removes the artifact instead of
publishing a protected result.

## Consequences

- Self-hosted installations keep their local sessions, optional OIDC and
  server-issued tokens unchanged: a null session reference skips every hosted
  check.
- Hosted App keys are separate credentials, not derived tokens and not bound to
  a `sid`. Browser sign-out, logout-all and global session revocation do not
  revoke them; their admission uses the bounded account-status lease in
  [ADR 0020](0020-hosted-app-keys.md), and an account block or deletion closes
  their working access.
- The provider must advertise `end_session_endpoint` and
  `introspection_endpoint`; a hosted deployment without them cannot satisfy the
  contract and logs a startup warning.
- With Keycloak, the client registration needs an audience mapper that puts the
  core client ID in the access token. Keycloak otherwise reports the token as
  inactive for that client even while the browser session is alive. The stand
  realm includes this mapper.
- Provider credentials are sensitive database fields and never leave the
  server. The stand collects diagnostics without tokens.
- The hosted test stand uses a shorter lease so CI can prove the protected route
  stops access without a five-minute wait; the Go suite verifies the exact
  300-second boundary with a controlled clock.
