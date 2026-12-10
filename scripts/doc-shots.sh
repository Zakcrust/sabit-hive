#!/usr/bin/env bash
# Screenshots for the user docs, from the feature's own screenshot specs.
#   make doc-shots ITEM=BL-004            run the specs, copy 1280 and 360 px shots
#   make doc-shots ITEM=BL-004 WIDTHS="1280 768 360"
#   make doc-shots ITEM=BL-004 SKIP_RUN=1 copy the shots that exist, do not run the specs
# Playwright starts and stops its own preview server (see frontend/playwright.config.ts),
# so this command always ends. Output: docs/user/assets/<page>-<state>-<width>.png, where
# <page> is the mockup folder name without its MK-### prefix.
set -euo pipefail
cd "$(dirname "$0")/.."

item="${ITEM:-}"
[ -n "$item" ] || { echo "usage: make doc-shots ITEM=BL-###" >&2; exit 2; }
widths="${WIDTHS:-1280 360}"
src="docs/design/screenshots/$item"
dest="docs/user/assets"

if [ -z "${SKIP_RUN:-}" ]; then
  (cd frontend && SHOTS=1 npm run test:e2e -- screenshots)
fi

[ -d "$src" ] || { echo "no screenshots for $item in $src: its frontend has no *.screenshots.e2e.ts spec. Add a Questions row for swarm-po." >&2; exit 1; }
mkdir -p "$dest"
n=0
for f in "$src"/MK-*.png; do
  [ -e "$f" ] || continue
  base="$(basename "$f" .png)"            # MK-006-no-match-1280
  mk="$(echo "$base" | grep -oE '^MK-[0-9]+')"
  rest="${base#"$mk"-}"                    # no-match-1280
  width="${rest##*-}"
  state="${rest%-*}"
  case " $widths " in *" $width "*) ;; *) continue ;; esac
  dir="$(ls -d docs/design/mockups/"$mk"-* 2>/dev/null | head -1 || true)"
  [ -n "$dir" ] || { echo "no mockup folder for $mk, skipped $f" >&2; continue; }
  page="$(basename "$dir")"; page="${page#"$mk"-}"
  cp "$f" "$dest/$page-$state-$width.png"
  echo "$dest/$page-$state-$width.png"
  n=$((n + 1))
done
[ "$n" -gt 0 ] || { echo "no screenshots copied for $item at widths: $widths" >&2; exit 1; }
