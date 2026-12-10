# Keep SaaS localization outside upstream dictionaries

Status: Accepted for the hosted SaaS

The dictionaries in `frontend/locales/` are synchronized from upstream and
Weblate, so a routine upstream pull can replace any Russian wording changed
there or drop product-specific keys. The Russian launch copy and the new SaaS
labels therefore live in `frontend/localization/en.json` and
`frontend/localization/ru.json`. They are merged after the upstream
dictionaries in the i18n plugin, so their values win even when upstream changes
the same key. The upstream locale files are not edited by this work.

New upstream keys that lack Russian copy fail the locale test, which keeps the
gap visible instead of silently falling back to English. Moving to Weblate is a
later, explicit migration: add the new source keys upstream, enter the approved
translations there, and remove entries from `ru.json` only once the upstream
file carries the same value. Until then an upstream translation for an
overridden key is intentionally not displayed; accepting it means deleting that
overlay entry and rerunning the locale checks.

## Consequences

SaaS-specific source strings are not visible to Weblate until they are upstreamed,
and other interface languages fall back to the English overlay for those keys.
The overlay is the single place for approved deviations and must be reviewed on
upstream pulls. Scripts, product names and user-created inventory names stay
outside this mechanism.

The implementation is in `frontend/plugins/i18n.ts`,
`frontend/localization/README.md` and the locale tests in
`frontend/localization/saas-locales.test.ts`. The product name is selected by
`frontend/lib/product-name.ts` from the interface language, not from these
dictionaries; localized sentences receive it as the `{product}` parameter.
