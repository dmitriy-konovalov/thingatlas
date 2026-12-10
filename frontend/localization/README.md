# SaaS localization overlays

See [ADR 0014](../../docs/adr/0014-saas-localization-overlay.md) for the decision.

`frontend/locales/` is owned by upstream and synchronized through Weblate. Do
not put SaaS copy there: an upstream update can replace those files at any
time. The `en.json` and `ru.json` files in this directory are the ThingAtlas
SaaS overlay. They are loaded after the upstream dictionaries in
`frontend/plugins/i18n.ts`, so their values win even when an upstream update
changes the same key.

- `en.json` holds English source strings that do not exist upstream yet.
- `ru.json` holds the agreed Russian copy, including corrections to strings
  that upstream also ships.
- User-created names are never translated. System entity types are localized
  only when displaying the two default types, in `frontend/lib/entity-type-name.ts`.
- The product name is not localized copy: `frontend/lib/product-name.ts`
  selects «Атлас вещей» for the Russian interface and `ThingAtlas` elsewhere.
  Sentences that name the product receive it as the `{product}` parameter, so
  the name itself is never stored in a dictionary.

## Pulling upstream

Merge or pull as usual, then run the locale checks:

```bash
cd frontend
pnpm exec vitest run localization/saas-locales.test.ts locales/locale-parity.test.ts
```

The checks fail when upstream adds a key that still lacks Russian copy, or when
an overlay key disappears upstream. Add the missing entry to `ru.json`; do not
resolve locale-file conflicts by accepting upstream values for a key the
overlay owns. If a conflict touches `frontend/plugins/i18n.ts`, keep both
`mergeLocaleMessage` calls after `createI18n`.

Do not copy the overlay into `frontend/locales/` to "keep it in one place".
That removes the protection against an upstream pull. An upstream
translation is displayed only after its overlay entry is removed deliberately.

## Moving to Weblate later

1. Add the keys from `en.json` to the upstream `frontend/locales/en.json` so
   Weblate can see them.
2. Enter the approved translation for an overridden key through Weblate.
3. Delete that key from `ru.json` only after the upstream dictionary carries
   the same value: the parity test then proves the overlay can shrink safely.
4. Continue until `ru.json` is empty. Keep the overlays in place while any
   SaaS-specific key remains outside upstream.
