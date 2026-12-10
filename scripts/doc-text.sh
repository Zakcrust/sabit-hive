#!/usr/bin/env bash
# Read the text of a page on a running local build, for user docs. No screenshots, no mocks.
#   make doc-text URL=http://localhost:5202/findings            plain text (document.body.innerText)
#   make doc-text URL=http://localhost:5202/findings FORMAT=markdown   markdown with links
# Runs Moli in a locked-down container (read-only, no capabilities, 1 GB, no write access
# to the repo). Moli has no private-network guard, so only loopback URLs are accepted.
# --wait networkidle is required: Moli's default `done` returns pages that load data
# client-side while they still show "Loading".
set -euo pipefail
cd "$(dirname "$0")/.."

url="${URL:-}"
format="${FORMAT:-text}"
[ -n "$url" ] || { echo "usage: make doc-text URL=http://localhost:PORT/path [FORMAT=text|markdown]" >&2; exit 2; }
# Strict shape: loopback host, optional port, optional path with no "@" (userinfo would
# change the real host) and no backslash or whitespace.
re='^http://(localhost|127\.0\.0\.1|\[::1\])(:[0-9]{1,5})?(/[^[:space:]@\\]*)?$'
[[ "$url" =~ $re ]] || { echo "doc-text: only http://localhost, 127.0.0.1 or [::1] URLs are allowed, got: $url" >&2; exit 2; }
case "$format" in text|markdown) ;; *) echo "doc-text: FORMAT must be text or markdown" >&2; exit 2 ;; esac

image="$(./scripts/moli-image.sh)"
if [ "$format" = text ]; then mode=(--eval 'document.body.innerText'); else mode=(--dump markdown); fi
exec docker run --rm --network host --read-only --cap-drop ALL --security-opt no-new-privileges \
  --memory 1g --pids-limit 256 --tmpfs /tmp \
  "$image" fetch --wait networkidle --timeout-ms 30000 "${mode[@]}" "$url"
