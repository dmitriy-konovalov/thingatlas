# Pick the first theme from the deployment mode

Status: Accepted for the hosted SaaS

A hosted core must open in Atlas, while a self-hosted core keeps HomeBox. The
theme is therefore a product of the deployment configuration, not of a plan,
subscription or commercial right. `HBOX_CLOUD_ENABLED=true` is the deployment
hosted mode; every other deployment, including an unset value, is self-hosted.

## Choice order

The pre-render bootstrap, application startup and preference sync share one
order: an explicit, selectable saved theme wins; without one the deployment
default applies. Hosted deployments default to `atlas`, self-hosted
deployments to `homebox`. Atlas remains selectable by hand in both modes.

The default is applied, not saved. The preferences keep `theme: null` until the
person picks a theme through the ordinary picker, and synchronized settings
omit the null value so one device cannot erase an explicit choice stored by
another. A theme found in synchronized settings counts as an explicit choice,
like a value in browser storage.

## Publishing the deployment mode before paint

The SPA is static and the same image runs in both modes, so the deployment
cannot be known from the build. Every response from the SPA fallback sets a
session cookie `thingatlas-deployment` with `hosted` or `self-hosted`. The head
script `frontend/public/set-theme.js` runs before the application bundle and
reads the saved theme and this cookie, so the first paint already matches the
deployment instead of showing HomeBox and switching. The cookie carries no
credential and only selects a visual default.

The application repeats the same order after `/api/v1/status` reports `cloud`.
That covers a missing cookie, a direct static-hosting setup and a changed
preference after startup. The status wait is bounded, so a slow backend falls
back to a resolved theme instead of an empty page.

## Consequences

The deployment hint is a cookie rather than a build-time value, so moving an
instance between hosted and self-hosted changes the default on its next SPA
response. The first paint for a person whose theme exists only in synchronized
settings still starts in the deployment default until the settings load; the
saved theme then wins. The implementation lives in
`backend/app/api/routes.go`, `frontend/public/set-theme.js`,
`frontend/plugins/theme.client.ts`, `frontend/composables/use-theme.ts` and
`frontend/lib/data/themes.ts`.
