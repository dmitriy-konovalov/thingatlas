#!/usr/bin/env bash
# Regenerate the install PNGs from the committed SVG source.
#
# Requires rsvg-convert (librsvg) and ImageMagick 7. Every install image is
# saved as PNG24 (no alpha) so the launcher and iOS never draw their own
# background behind it; the unit and build checks enforce the maskable case.
# The Apple touch icon is rendered at 180x180 for the SPA shell (#106).
set -euo pipefail

frontend_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source_dir="$frontend_dir/assets/pwa"
public_dir="$frontend_dir/public"
temp_dir="$(mktemp -d)"
trap 'rm -rf "$temp_dir"' EXIT

rsvg-convert -w 192 -h 192 -o "$temp_dir/pwa-192.png" "$source_dir/atlas-pwa-icon.svg"
rsvg-convert -w 512 -h 512 -o "$temp_dir/pwa-512.png" "$source_dir/atlas-pwa-icon.svg"
rsvg-convert -w 512 -h 512 -o "$temp_dir/maskable.png" "$source_dir/atlas-pwa-maskable.svg"
rsvg-convert -w 180 -h 180 -o "$temp_dir/apple-touch-icon.png" "$source_dir/atlas-pwa-icon.svg"

magick "$temp_dir/pwa-192.png" -alpha off -strip PNG24:"$public_dir/pwa-192x192-address.png"
magick "$temp_dir/pwa-512.png" -alpha off -strip PNG24:"$public_dir/pwa-512x512-address.png"
magick "$temp_dir/maskable.png" -alpha off -strip PNG24:"$public_dir/pwa-maskable-512x512-address.png"
magick "$temp_dir/apple-touch-icon.png" -alpha off -strip PNG24:"$public_dir/apple-touch-icon.png"
