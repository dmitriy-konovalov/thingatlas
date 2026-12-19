# Hosted identity contract v1

This is the integration contract for the hosted cabinet and ThingAtlas as
separate OpenID Connect (OIDC) clients, and for the hosted OpenID Provider (OP).
It specifies interoperable behavior for registration, sign-in, session
termination, and addressed invitations. It does not describe the local sign-in
flow in the [hosted deployment](hosted-pilot.md).

Self-hosted ThingAtlas can build, start, and run without the hosted cabinet or
its OP. Its local accounts and optional administrator-configured OIDC are
outside this contract.

`v1` identifies this profile, not the version of a ThingAtlas release or of
OIDC. Incompatible changes to required claims or behavior need a new profile
version. Deployments supply their own issuer, client registrations, credentials,
and URLs. Examples in this document use fictional values.

## Hosted identity key

The shared key is the pair `(iss, sub)` from a validated user ID
token. The OP must issue the same nonempty, immutable `sub` to the cabinet
and ThingAtlas for the same user and must never reassign it within the issuer.
Pairwise subjects that differ for these two clients do not conform. Email
changes and credential recovery leave the pair unchanged.

In JSON interfaces that carry this key, its value is an object of two strings:

```json
{"iss":"https://identity.example.test","sub":"example-user-001"}
```

Compare both strings exactly and case-sensitively. JSON member order is
irrelevant; do not normalize the issuer or concatenate the strings into an
identifier. The audience identifies the receiving client and is checked
independently; it is not part of the key. When another service needs the key,
it obtains this pair through an authenticated server-to-server exchange with
a trusted source, never from an unverified browser parameter.

## Sign-in and client isolation

The cabinet and ThingAtlas initiate separate
[OIDC Authorization Code](https://openid.net/specs/openid-connect-core-1_0.html#CodeFlowAuth)
transactions. Each uses its own client ID and a registered HTTPS callback.
An existing OP browser session can satisfy authentication for the second
client. Each client still exchanges its own code, validates its own ID token,
and issues its own application session. A client may request that reuse with
`prompt=none`; an OP that needs interaction returns an authentication error
instead, and the client shows its own sign-in rather than a login loop.

Bind each request to the initiating browser with a short-lived one-time
`state`, a `nonce`, and [PKCE with `S256`](https://www.rfc-editor.org/rfc/rfc7636).
Request the `openid email` scopes. The OP must require the exact registered
callback, and the client must consume the transaction once. A callback
without a valid matching transaction cannot create an application session.

Before trusting any claims, the client must perform
[OIDC ID token validation](https://openid.net/specs/openid-connect-core-1_0.html#IDTokenValidation):
verify the signature using allowed algorithms and trusted keys for the
configured OP, validate token lifetime and `nonce`, require an exact
case-sensitive `iss` match, and require its own client ID as the audience.
Reject an `aud` with any untrusted audience; if `aud` has multiple values,
require `azp` to name the receiving client. Check `azp` whenever it is
present. A token issued only to the cabinet cannot sign in to ThingAtlas,
or vice versa. An access token, a logout token, or claims from a browser
request cannot stand in for the ID token.

## Registration and local profile

The cabinet starts registration. The OP owns credentials, email verification
and changes, credential recovery, and identity sessions. After the OP
confirms the current email, only the cabinet's authorized server may record
registration completion at the OP. The registration page, a user token, or
an editable profile attribute must not be able to write that marker.

For an authenticated application session, both clients require a fresh,
validated ID token with a nonempty string `email`, `email_verified` equal
to JSON `true`, and `registration_complete` in `realm_roles` (an array of
strings).
The OP emits these claims to both clients from authoritative state.
`email_verified` refers to the email in the same token. Changing the email
requires verifying the new address; verification of the old address does
not carry over. An absent or malformed required claim does not grant access.
The cabinet may keep a pending registration transaction to finish its flow,
but that transaction is not an authenticated application session.

On the first eligible sign-in ThingAtlas creates one local profile with its
own UUID and no collection. Lookup and creation are unique on the hosted
identity key, including concurrent first sign-ins. Repeat sign-in, a newly
verified email, and recovery for the same key retain the local UUID. The
UUID identifies the local profile, not the person across services.
Never look up, merge, or bind another profile by email alone. If a local
email uniqueness rule prevents creation, reject it as a conflict without
reassigning either profile. A profile or sign-in does not convey a
membership, collection, subscription, or operator permission.

## Account screens

Personal account settings stay with the cabinet, which owns credentials and
identity sessions. ThingAtlas does not keep a local password for a hosted
profile, so the hosted interface does not show the local password form.

The cabinet exposes a stable password screen at `GET /account/password` and a
cabinet home. A hosted ThingAtlas deployment must configure both as absolute
HTTPS addresses (`cloud.cabinet_home_url` and `cloud.cabinet_password_url`),
with the password address pointing at that route; the core publishes them in
its public status and follows them rather than hardcoding cabinet addresses. A
signed-in hosted user reaches the cabinet home from the sidebar account label,
which shows the current email, and the profile's password action sends the
user to the configured password screen. The cabinet provides sign-in and
returns the user to the same password screen when a session is missing.
Self-hosted installations configure neither address: they keep the name
greeting and the local password form.

## Operator boundary

Operator sign-in uses a separate issuer (an operator realm) and requires MFA.
The cabinet and ThingAtlas accept only the user issuer for user access; the
operator client accepts only the operator issuer and its own audience.
Neither signing in as a user nor holding an operator token grants access to
a service interface.
Services use separate, scoped credentials: the credential that records
registration does not authorize revocation, and commercial credentials do
not authorize collection lifecycle operations.

An authorized operator can revoke sessions or block a user identity through
the OP. A block also denies new sign-in until the identity is unblocked.
Revocation alone allows a new sign-in. Neither action changes collection
membership, commercial rights, or another member's access.

## Session termination

Each application session is bound to the OP's browser session identifier
`sid` and the validated hosted identity key. The OP includes `sid` in both
clients' ID tokens. An identity may have more than one live browser session.
Each client registers its HTTPS back-channel logout URI and post-logout
redirect URI with the OP. The OP advertises `end_session_endpoint` and
`introspection_endpoint` in its discovery metadata.

### Local session lifetime

A client's local hosted session has an absolute maximum lifetime of **90 days
(7,776,000 seconds)** from its creation. Its user token and derived attachment
token share that deadline, and persistent browser cookies carrying the session
use the same expiry. Renewal computes the remaining lifetime from the original
deadline and never extends it; protected access and renewal are refused at or
after the deadline. The deadline applies to previously issued tokens as well
and is independent of provider status checks. The local cookie does not prove
continuity on its own: the bounded access lease and revocation rules above
still apply.

The OpenID Provider owns SSO session timing. With Remember Me it provides 30
days idle and 90 days maximum from the SSO session's creation; without Remember
Me the provider's ordinary session rules apply. Closing the browser or PWA and
opening it again within that lifetime may restore access through the surviving
local cookie or, when that cookie is lost, through one non-interactive
`prompt=none` OIDC attempt that confirms the live SSO session and creates a new
local session. An explicit sign-out or a `401` from an already open application
does not start another silent loop.

### Sign out of this browser

Sign-out in either client immediately ends its local session and initiates
[OIDC RP-Initiated Logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html)
at the OP, using a hint for the initiating session. The OP ends that browser
session, invalidates its tokens, and sends `sid`-scoped back-channel logout
to both clients. Both applications deny access for that browser, and an
immediate visit cannot silently sign back in through its old SSO session.
Another browser's sessions, including refresh, remain valid. If a logout
notification is lost, the other client's access lease below cannot be
renewed and must stop granting access no later than 300 seconds after the
OP ends that browser session. The OP only redirects after logout to a
registered post-logout URI. If the OP cannot be reached, local sign-out
still applies at the initiating client; the client must not report that
SSO sign-out has completed.

### Global revocation and fallback

Global revocation, including the session revocation part of blocking an
identity, invalidates all its existing user sessions and their access and
refresh tokens at the OP. The OP sends
[OIDC Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html)
to both clients. A logout token with `sid` targets only that session; a
subject-wide token has `sub` and no `sid`. Each client validates the token
under the back-channel specification (including signature, issuer, audience,
lifetime and logout event), checks the session binding, and invalidates only
the matching local sessions. Duplicate `jti` delivery is idempotent. A
subject-wide notification must not invalidate a newer OP session created
after the revocation event; if ordering cannot be established, check current
status by introspection before extending access.

Both clients must also enforce a bounded access lease with authenticated
[token introspection](https://www.rfc-editor.org/rfc/rfc7662) independent of
logout delivery. From the time the OP accepts a global revoke or block
command for execution, old sessions and their credentials must stop granting
access within **300 seconds**, even when neither client receives a
notification.

* Introspect the server-held access token bound to the specific local
  session and client. The OP must report it inactive once its token or
  underlying session is revoked or the identity is blocked. A valid JWT
  signature, local refresh, or cache hit does not establish current status.
* Before starting or renewing a lease, obtain an authoritative `active: true`
  result for that token and session. Bound the lease to at most 300 seconds
  from the start of that check and to the effective credential expiry. The
  bound includes delays and clock uncertainty; a late response does not
  extend it. A negative result ends the local session immediately.
* If checking is unavailable, times out, or returns an indeterminate result,
  require a fresh positive check before starting access or renewing a lease.
  An existing unrevoked lease can be used only until its current deadline.
  At that deadline, deny access until verified; do not extend it during an
  outage. A confirmed revoked session stays invalid after recovery, unblock,
  or new sign-in. Discard a successful introspection response if the local
  session was revoked while that check was in flight.
* Apply the same deadline to ordinary requests, direct attachment
  credentials, and already-open streams. Stop protected delivery when access
  ends even without a new browser request. Recheck before committing a
  session-authorized background effect or publishing its result. Logging
  out or revoking a session invalidates any derived credentials in its scope.

## Addressed invitations

For a member invitation, ThingAtlas is the authority for the invite,
recipient, role, and collection. Address it to the hosted identity key when
known; otherwise address it to an email. An invite has one use and expires
after seven days by default. A valid invitation lets its recipient join the
specified collection without a personal subscription.

1. On opening the link, ThingAtlas stores a short-lived, random continuation
   handle for the original invitation and binds it to the initiating browser.
   If registration is needed, ThingAtlas sends the handle as an opaque
   `continuation` query parameter to the cabinet's configured HTTPS
   registration entry point. The cabinet binds it to the registration flow,
   preserves it through email verification, and sends the same parameter
   back by top-level HTTPS navigation to the configured ThingAtlas resume URL.
   The cabinet does not resolve the handle or accept a return URL from the
   browser.
2. ThingAtlas verifies and consumes the handle from the original browser,
   then binds the original invitation to a fresh OIDC transaction. If the
   user can sign in directly, bind the invitation to that transaction without
   the cabinet round trip. Resolve it only after verifying the OIDC callback.
   Reject missing, expired, tampered, replayed, or wrong-browser
   continuations. The recipient can reopen the original link to start over.
   Keep both the handle and the raw invitation credential out of OAuth
   `state`, referrer headers, and logs; neither goes to the OP, and the raw
   credential never goes to the cabinet.
3. Return the user to that invitation for acceptance. At acceptance
   ThingAtlas rechecks the current authenticated identity, matching the exact
   key for a key-addressed invite. For an email-addressed invite it uses a
   fresh OP assertion of the current `email` and `email_verified: true` for
   the same identity. Use a fresh ID token obtained for this acceptance,
   without prompting again if the existing OP session can satisfy the OIDC
   request. If fresh claims cannot be obtained, do not accept the invitation.
   Compare the address after trimming and case folding, without alias or
   provider-specific rewriting.
4. Atomically recheck that the invitation is unused, unexpired, and not
   revoked, and that the collection permits ordinary access and is not
   closing. Create one membership in the invitation's collection with the
   invitation's member role and consume the invite in the same operation.
   Opening the link or signing in does not consume it. No more than one
   concurrent acceptance succeeds. If the user is already a member, reject
   acceptance without consuming the invite or changing their role.

Creating or reissuing an invitation requires the collection to permit
ordinary access and not be closing. The authorized collection owner can
revoke an unused invitation even while ordinary access is suspended.
Reissuing replaces the old link and revokes it atomically. A revocation
committed before acceptance prevents acceptance; revoking an invitation
after acceptance does not revoke the membership. Membership revocation is
a separate collection operation.
Unauthenticated, wrong-recipient, expired, revoked, consumed, or blocked
attempts issue no membership. A failed acceptance does not consume a valid
invitation. Error screens need not disclose recipient or collection details
to an unauthorized caller.

## Compatibility examples

These are decoded claim sets and observable outcomes, not signed tokens
or runtime configuration. Use a test OP and two separate client
registrations; validate with the test OP's signature and a matching nonce
for each request. For the fixtures below, set the validation clock to
`2000000060` (Unix seconds).

Cabinet ID token claims:

```json
{
  "iss": "https://identity.example.test",
  "sub": "example-user-001",
  "aud": "example-cabinet",
  "sid": "example-browser-a",
  "iat": 2000000000,
  "exp": 2000000300,
  "nonce": "example-cabinet-nonce",
  "email": "recipient@example.test",
  "email_verified": true,
  "realm_roles": ["registration_complete"]
}
```

ThingAtlas ID token claims from a separate flow, after SSO:

```json
{
  "iss": "https://identity.example.test",
  "sub": "example-user-001",
  "aud": "example-thingatlas",
  "sid": "example-browser-a",
  "iat": 2000000010,
  "exp": 2000000310,
  "nonce": "example-thingatlas-nonce",
  "email": "recipient@example.test",
  "email_verified": true,
  "realm_roles": ["registration_complete"]
}
```

Each client accepts only its own claims and resolves the same hosted identity
key. ThingAtlas creates one local profile with no collection. A repeat
sign-in with the same key, including after a verified email change or
credential recovery, resolves the same UUID.

| Case | Expected outcome |
| --- | --- |
| Use the cabinet `aud` in an otherwise valid ThingAtlas fixture, or change `iss` to a different user or operator issuer. | No ThingAtlas sign-in, new profile, or session. |
| Omit `sid`, return a different `nonce`, supply the wrong PKCE verifier, or replay a consumed OIDC `state`. | Deny that authentication transaction; no new application session or membership. |
| Remove `realm_roles`, omit `registration_complete`, omit `email`, or set `email_verified` to `false` or `"true"`. | No authenticated application session or ThingAtlas profile is created. |
| Try to set the registration marker with user credentials or editable profile data. | The OP does not grant the role; sign-in is still ineligible. |
| Issue valid ThingAtlas claims for `example-user-002` with the same verified email as `example-user-001`. | Cannot retrieve, reuse, or bind the first profile. A local uniqueness conflict, if any, denies creation. |
| Start from an invite to `recipient@example.test` for an active collection; complete cabinet registration and SSO, then accept. Repeat with an existing eligible user and a newly issued invite. | Each authorized recipient returns to their own original invitation. Each invite creates at most one membership; no personal subscription or new collection is created. |
| Address an invite to the example hosted identity key, then change and verify the user's email before acceptance. | It still matches the same key. A different key cannot accept, even with the same email. |
| Return with a different invite reference, use a state from another browser, or sign in with a different current verified address for the email invite. | No substituted return and no membership for the wrong recipient. The invite remains available to its eligible recipient until expiry, use, or revocation. |
| Resume after the configured continuation deadline, or replay an already redeemed continuation. | No resume. The original invitation can still be opened if it remains valid. |
| Race two accepts; test a replay, a revoked or replaced link, an expired link, and an inactive or closing collection. | Exactly one concurrent accept of a valid invite succeeds. All other cases deny membership. An inactive or closing collection also refuses reissue but allows the owner to revoke. |
| In browser A sign out from the cabinet, then repeat starting from ThingAtlas. Keep browser B signed in as the same user. | Both local A sessions and A's SSO end on each run; both B sessions remain usable. |
| Repeat the browser A sign-out with the other client's back-channel delivery dropped. | Only A's sessions are affected. The other client's A session denies access no later than 300 seconds after the OP ends A's session. |
| Drop both back-channel deliveries. Revoke all sessions, then in a separate run block the user. Also repeat with introspection unavailable. | By command time plus 300 seconds, old HTTP, attachment, stream, refresh, and background access has stopped. No lease is renewed on an outage. A fresh sign-in works after revocation or unblock but never revives an old session. |
| Try a user token at the operator sign-in boundary and try an operator password without MFA. | Neither establishes an operator session. |
