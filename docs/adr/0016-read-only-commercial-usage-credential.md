# Read commercial usage with a dedicated read-only credential

Status: Accepted for the hosted SaaS

The hosted cabinet shows a customer their factual usage and the limits the core
applies. The cabinet authenticates the customer itself and has no core session,
so the core exposes a server-to-server read instead of letting the browser call
the owner-facing route. That read is authorized by its own credential, separate
from lifecycle operations and snapshot delivery.

## Contract

`POST /api/service/v1/commercial-usage` carries the exact hosted identity key
`(issuer, subject)` that the cabinet obtained from a verified session. The
handler admits only the read-only usage credential over HTTPS. Lifecycle,
commercial, user, attachment and API-key credentials cannot read usage, and the
usage credential cannot deliver snapshots, prepare or close collections, or
delete accounts.

The response is the owner's summary with the same accounting and JSON shape as
`GET /api/v1/users/self/commercial-usage`, without the user envelope, and is
never cached. The read never creates a profile, collection or membership and
never changes data. An identity without a local profile returns `404` with
`profile_not_created`, even when a snapshot or preparation exists for it; a
storage failure returns `503` with `unavailable`, so the cabinet does not
present a failure as zero usage. The route exists only in hosted mode.

## Rationale and consequences

A shared credential would let a read client deliver snapshots or manage the
lifecycle, and a write client read another profile's usage. Separate values
keep each caller's authority to one direction. The cabinet supplies only the
identity pair from the verified session; the core does not accept a local
profile UUID, collection ID or browser-supplied identity, and the credential
and the response never reach the browser.

Limits are reported as the core currently applies them: absent while rights are
inactive, a real zero when the snapshot says zero, and absent while an active
snapshot leaves the guest allowance unlimited. The owner-facing route and its
selection-independent accounting are unchanged.
