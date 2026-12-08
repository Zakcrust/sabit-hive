#!/usr/bin/env bash
# figcraft-cli for hosts whose glibc is older than the release needs (Ubuntu 20.04 has 2.31, v0.20.0 needs 2.35).
# Runs the real binary in ubuntu:22.04. No network. Only the folders named by --automation-*-root (and file
# arguments' folders) are mounted, at the same absolute paths, so paths mean the same inside and outside.
set -euo pipefail
real="${FIGCRAFT_REAL:-$HOME/.local/lib/figcraft/figcraft-cli}"
image="${FIGCRAFT_IMAGE:-ubuntu:22.04}"
mounts=()
add() { local d; d="$(cd "$1" 2>/dev/null && pwd -P)" || return 0; mounts+=(-v "$d:$d"); }
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  case "${args[i]}" in
    --automation-read-root|--automation-write-root) add "${args[i+1]:-}" ;;
    --automation-read-root=*|--automation-write-root=*) add "${args[i]#*=}" ;;
    -o|--out|--output) [ -n "${args[i+1]:-}" ] && add "$(dirname "${args[i+1]}")" ;;
  esac
done
# Plain file arguments (render, export, diff...) : mount their folders too.
for a in "${args[@]}"; do [ -f "$a" ] && add "$(dirname "$a")"; done
fonts=()
[ -d /usr/share/fonts ] && fonts+=(-v /usr/share/fonts:/usr/share/fonts:ro)
[ -d "$HOME/.fonts" ] && fonts+=(-v "$HOME/.fonts:$HOME/.fonts:ro")
exec docker run --rm -i --network none --user "$(id -u):$(id -g)" -e HOME=/tmp \
  -v "$real:/usr/local/bin/figcraft-cli:ro" "${fonts[@]}" "${mounts[@]}" -w /tmp "$image" figcraft-cli "$@"
