#!/usr/bin/env bash
# Rebuild the table between INDEX markers from each mockup's notes.md.
set -euo pipefail
root="docs/design/mockups"
tmp="$(mktemp)"
{
  echo "| ID | Title | Status | Requirement |"
  echo "|---|---|---|---|"
  for notes in "$root"/MK-*/notes.md; do
    [ -e "$notes" ] || continue
    dir="$(basename "$(dirname "$notes")")"
    id="${dir%%-*}-$(echo "$dir" | cut -d- -f2)"
    title="$(grep -m1 '^# ' "$notes" | sed 's/^# MK-[0-9]* *//')"
    status="$(grep -m1 -i '^Status:' "$notes" | sed 's/^[Ss]tatus: *//')"
    req="$(grep -m1 -i '^Requirement:' "$notes" | sed 's/^[Rr]equirement: *//')"
    link=""
    if [ -f "$root/$dir/index.html" ]; then
      link="[$id]($dir/index.html)"
      if [ -f "$root/$dir/preview.png" ]; then
        link="$link ([preview]($dir/preview.png))"
      fi
    elif [ -f "$root/$dir/preview.png" ]; then
      link="[$id]($dir/preview.png)"
    else
      link="[$id]($dir/notes.md)"
    fi
    echo "| $link | $title | ${status:-TBD} | ${req:-TBD} |"
  done
} > "$tmp"
[ "$(wc -l < "$tmp")" -le 2 ] && echo "_No mockups yet._" > "$tmp"
awk -v f="$tmp" '
  /<!-- INDEX:START -->/ {print; while ((getline l < f) > 0) print l; skip=1; next}
  /<!-- INDEX:END -->/ {skip=0}
  !skip {print}' "$root/INDEX.md" > "$root/INDEX.md.new"
mv "$root/INDEX.md.new" "$root/INDEX.md"
rm "$tmp"
