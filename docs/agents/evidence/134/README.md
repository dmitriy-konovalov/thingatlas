# Brand verification for #134

Screenshots collected while replacing the logo with the approved
«Свой адрес — Голубая заливка» artwork.

- `header-atlas-dark.png` — desktop header in the Atlas theme. The header
  surface is `--atlas-header` (`#304F73`), so the full-colour sign is paired
  with the inverse wordmark; the approved dark house fill (`#304F73`) would
  disappear into that surface.
- `header-wireframe-light.png` — desktop header on a light surface, using
  `logo-full.svg`.
- `header-atlas-mobile.png` — phone header with the compact full-colour
  `mark-inverse.svg`.
- `android-launcher-masks.png` — the generated `maskable` 512×512 icon cropped
  to the Android circle (left) and rounded square (middle) shapes, and the
  regular `any` 512×512 icon as delivered (right). The route stroke and the
  arrival dot stay inside the launcher mask in both cropped shapes.
- `docs-light.png`, `docs-dark.png` — the docs landing page after the Atlas
  branding, in the light and dark site themes. The navigation and hero use the
  new lockup and compact sign, and the palette is Atlas blue instead of the
  previous HomeBox green.

The header screenshots were captured with Playwright against a production Nuxt
build with mocked API responses; the docs screenshots were captured from
`pnpm --dir docs build` output. The launcher shapes were rendered locally with
ImageMagick from the committed PNGs; no physical Android device was available
for a real install in this environment.
