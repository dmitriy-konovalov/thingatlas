# Accept addressed invitations through a browser-bound OIDC transaction

Status: Accepted for the hosted SaaS

Addressed invitation acceptance follows the [hosted identity contract
v1](../hosted-identity-v1.md#addressed-invitations). ThingAtlas owns the
invitation, its recipient and its collection. It stores a hash of an opaque
continuation handle and sends only the raw handle to the cabinet's configured
registration entry point; the raw invitation credential stays in ThingAtlas.
The cabinet returns the same handle to ThingAtlas's configured resume URL, and
ThingAtlas consumes it once in the browser that opened the link.

The OIDC transaction started after the return carries only the invitation ID in
an HttpOnly cookie, never the raw credential or handle in OAuth `state` or the
URL. On a successful hosted sign-in for that transaction, ThingAtlas records a
short-lived binding of the invitation to the new hosted session together with
the fresh ID token's verified email. Acceptance then runs from the
authenticated page and rechecks the session's access lease before consuming the
binding and the invitation in one transaction. This preserves the contract's
rule that a session revoked between the cabinet return and the acceptance
cannot grant membership, and it lets an email-addressed invitation use a
current verified address rather than the local profile's mutable email.

An invitation grants the member role only; ownership remains with the
collection creator and cannot be delegated through a shared link. Reissuing an
invitation to the same recipient revokes the previous usable link in the same
transaction. Revoking an unused invitation marks it revoked instead
of deleting it on hosted collections, so the old link can never match again
while a revocation after acceptance still leaves the membership intact.
Self-hosted collections keep unaddressed multi-use invitations and the existing
local registration and join-dialog behavior.

## Consequences

The continuation and binding tables are ordinary working-database records; they
do not need the independent revocation journal. A binding is per hosted session,
so one browser cannot use another browser's fresh claims. An operator can
always revoke an unused invitation even when ordinary access is suspended, and
an inactive or closing collection still refuses acceptance. A failed accept
does not consume either the binding or the invitation, so the eligible
recipient can retry while the invitation remains valid.
