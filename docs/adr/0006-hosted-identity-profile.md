# Separate hosted identity from local authentication

Status: Accepted for the hosted MVP

The hosted MVP uses one user OpenID Provider and two independent OIDC clients:
the cabinet and ThingAtlas. The provider owns credentials, verified email,
recovery, and identity sessions. A trusted cabinet server records registration
completion after email verification. ThingAtlas owns the local profile UUID
and collection permissions. It maps the immutable, shared `(iss, sub)` pair
to one local profile; a verified email is an attribute and may address an
invitation, but cannot identify a profile on its own.

The [hosted identity contract v1](../hosted-identity-v1.md) defines admission,
sign-out and revocation, addressed invitations, and the operator boundary.
Operator sign-in uses a separate MFA-protected issuer; service credentials
are separate from user and operator sessions.

## Rationale and consequences

A shared immutable key lets the two clients recognize the same person
without sharing sessions or making a mutable email address an identity
credential. Back-channel logout shortens revocation latency, while a bounded
lease limits stale access when delivery fails. This trades continued access
during an identity-provider outage for a predictable revocation deadline.
Neither sign-in nor the lease establishes membership or commercial access.

The hosted MVP replaces the current pilot's local sign-in once the new
integration is implemented. For that profile it supersedes the OIDC-disabled
authentication decision in
[ADR 0001](0001-shared-hosted-instance-with-collection-isolation.md).
Autonomous self-host keeps its local authentication and optional
administrator-selected OIDC and does not need the hosted provider, cabinet,
or commercial services to build or run. The provider product, realm names,
credentials, and deployment settings are outside the published profile.
