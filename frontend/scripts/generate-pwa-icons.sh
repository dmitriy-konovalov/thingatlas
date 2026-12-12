#!/usr/bin/env bash
# Regenerate the install PNGs from the committed SVG source.
#
# Requires rsvg-convert (librsvg) and ImageMagick 7. The maskable icon is saved
# as PNG24 (no alpha) so the launcher never draws its own background behind it;
# the unit and build checks enforce that. The Apple touch icon belongs to the
# SPA shell (#106) and is not generated here.
set -euo pipefail

frontend_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source_dir="$frontend_dir/assets/pwa"
public_dir="$frontend_dir/public"
temp_dir="$(mktemp -d)"
trap 'rm -rf "$temp_dir"' EXIT

rsvg-convert -w 192 -h 192 -o "$public_dir/pwa-192x192.png" "$public_dir/favicon.svg"
rsvg-convert -w 512 -h 512 -o "$public_dir/pwa-512x512.png" "$public_dir/favicon.svg"

rsvg-convert -w 512 -h 512 -o "$temp_dir/maskable.png" "$source_dir/atlas-pwa-maskable.svg"
magick "$temp_dir/maskable.png" -alpha off -strip PNG24:"$public_dir/pwa-maskable-512x512.png"
