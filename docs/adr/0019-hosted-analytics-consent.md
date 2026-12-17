# 0019: Shared analytics consent and Yandex Metrika in the hosted core

- Status: Accepted
- Date: 2026-12-17
- Issue: [#142](https://github.com/dmitriy-konovalov/thingatlas/issues/142)
- Related: `thingatlas-saas` ADR 0021 (shared analytics consent and Yandex
  Metrika), which supersedes the landing-only decision in ADR 0015 there;
  [Hosted deployment: shared visitor analytics consent](../hosted-pilot.md#shared-visitor-analytics-consent-and-yandex-metrika)

## Context

The landing, cabinet, Russian help and hosted core share one visitor analytics
choice on the deployment's parent domain. The landing owns the legal registry
and records the choice in billing; the core must not keep its own consent
journal or account-linked copy. Yet the core decides which document it serves,
which third-party script may appear in that document and which SPA routes may
send hits.

The previous landing-only design used a `__Host-` cookie and a marker stub.
That cannot carry a parent `Domain`, does not cover the core's pages and does
not connect the real Yandex Metrika counter. The conflict with the
landing-only decision is deliberate and is recorded in the SaaS ADR 0015
replacement; the billing schema, journal retention and HMAC value format remain
unchanged.

## Decision

1. **The landing remains the only writer.** The core reads the current published
   `analytics-consent` revision from
   `GET <LANDING_URL>/analytics/consent/current` without caching and posts
   nothing to the landing itself. The banner form in the SPA posts directly to
   `<LANDING_URL>/analytics/consent` with `decision`, `revisionId` and the
   absolute current page as `returnTo`; the landing sets the shared cookie only
   after billing confirms the write. The core never sets that cookie.
2. **Server-side verification in the core.** On every hosted SPA document
   request the core verifies the shared cookie (`__Secure-analytics-consent` on
   HTTPS, `analytics-consent` over HTTP) with the shared HMAC-SHA256 secret,
   validates `v1.<base64url(payload)>.<signature>`, the UUID fields, the
   decision and the exact current revision. Any missing or invalid
   configuration, a failed/missing landing contract, an invalid/expired/foreign
   cookie, `declined` or an older revision keeps analytics and the banner off
   (fail closed). The core does not show a banner for an unknown revision.
3. **State enters the SPA shell.** The server injects the verified consent state
   into the served document. Only for a confirmed `granted` choice of the
   current revision on a non-sensitive route does it also inject the Yandex
   Metrika loader and counter parameters. Before that, the document contains no
   `tag.js`, `ym`, `init`, `mc.yandex.ru`, `<noscript>` pixel or preconnect
   hints. Standalone mode leaves the document byte-for-byte unchanged.
4. **One counter, privacy-limited.** The single configured counter initializes
   with `defer: true`, `clickmap: true`, `trackLinks: true`,
   `accurateTrackBounce: true` and `webvisor: false`. The core never enables
   Webvisor, form recording or form analysis, `UserID`, visitor parameters,
   ecommerce, goals or experiments; there is no `<noscript>` pixel, `preload`,
   `preconnect` or `dns-prefetch` to `mc.yandex.ru`. SPA route changes send
   `hit` with a normalized path only: query, hash, emails, UUIDs, numeric and
   long hex identifiers are removed or replaced by `:email` / `:id`.
5. **Fixed sensitive route list.** The core never loads the tag or sends `init`
   or `hit` on `/` (sign-in), password recovery/reset, OIDC and registration API
   routes, invitation continuation, the repeat personal-data consent route,
   invitations/shared access (`/collection/members`, `/collection/invites`),
   account deletion/profile (`/profile`), service maintenance, Swagger,
   WebSocket/API routes and health endpoints. On an SPA transition from a
   tracked page to a sensitive route the client pauses the counter with
   `destruct`, sends no hit and re-initializes only after returning to a
   non-sensitive route. The list is fixed in Go and TypeScript code and tested.
6. **Decline and withdrawal clean up what the site can reach.** On a decline or
   any missing current grant the server sends `Set-Cookie` expirations for
   `_ym_*` cookies on the host and configured parent domain, and the browser
   clears accessible `_ym_*` cookies plus Metrika keys in `localStorage` and
   `sessionStorage`. Cookies on Yandex's own domains (`yandexuid` and others)
   are not accessible to the site and cannot be removed by it; this limitation
   is documented for users and operators.
7. **Configuration is shared and fail-closed.** The core uses
   `HBOX_CLOUD_YANDEX_METRIKA_COUNTER_ID`,
   `HBOX_CLOUD_ANALYTICS_CONSENT_SECRET` (or `_FILE`),
   `HBOX_CLOUD_ANALYTICS_CONSENT_COOKIE_DOMAIN` and
   `HBOX_CLOUD_ANALYTICS_LANDING_URL`, with the same counter and secret as the
   SaaS components. Missing or invalid values never stop the instance; they
   leave analytics and the banner off, including the settings link when no
   landing URL is valid. Secrets and cookie values are never logged or exposed
   in the shell state.
8. **Nuxt owns the interface.** The hosted SPA shows the non-blocking Atlas
   banner with equal «Принять» / «Отказаться» actions, the exact revision link,
   the «Настройки аналитики» link to the landing settings page with `returnTo`,
   the shared Russian notices for `saved`/`changed`/`unavailable`/
   `writeFailed`/`invalid`, and hides the banner locally on close without
   writing anything. The standalone mode renders none of it.

## Consequences

- The core depends on the landing contract for the current revision and on the
  shared secret for cookie verification; a landing outage leaves pages readable
  with no banner and no analytics.
- Every core SPA document response in hosted analytics mode is `no-store` and
  varies on `Cookie`, so a cached shell cannot leak a consent state or load the
  tag after a decline.
- The owner must publish an `analytics-consent` revision (mentioning Yandex
  Metrika and all components) and the privacy policy before deployment, and add
  the core address to the Metrika counter's additional addresses.
- The site cannot delete Yandex-domain cookies; that limitation is explicit in
  the deployment guide and the counter cleanup cannot go beyond accessible
  `_ym_*` names.
- The standalone core, the operator console and the billing journal schema stay
  untouched by this decision.
