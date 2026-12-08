#!/usr/bin/env bash
# SPDX-License-Identifier: MPL-2.0
#
# Builds the favicon and PWA icons from assets/brand/icon-source.png.
# The source must be square with its figure centered; it is scaled as a
# whole and placed in the middle of each icon. Needs ImageMagick 7.
set -euo pipefail

cd "$(dirname "$0")/.."
src=assets/brand/icon-source.png
out=web/public
bg='#fbf6ef' # manifest background_color

# icon <file> <canvas> <scaled source size> <background>
icon() {
  magick "$src" -resize "$3x$3" -background "$4" -gravity center \
    -extent "$2x$2" -strip "$1"
}

icon "$out/favicon.png"                      64  64 none
icon "$out/icons/icon-192.png"              192 192 none
icon "$out/icons/icon-512.png"              512 512 none
icon "$out/icons/apple-touch-icon-180.png"  180 156 "$bg"
# Maskable: the figure stays inside the 80 % safe zone circle.
icon "$out/icons/maskable-512.png"          512 380 "$bg"
