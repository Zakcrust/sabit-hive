#!/usr/bin/env bash
# Build the Moli headless-browser image once. Pinned release, sha256 checked before use.
# Moli's Linux binary needs glibc 2.35 or newer, so it runs in a container, not on the host.
set -euo pipefail
VERSION=1.1.31
SHA256=53fdb093864b67a645225cedf95f91ffd0243b000984ab80a48ddbdb43828f8b # moli-x86_64-unknown-linux-gnu.tar.gz
IMAGE="sabit-moli:$VERSION"

if docker image inspect "$IMAGE" >/dev/null 2>&1; then echo "$IMAGE"; exit 0; fi
[ "$(uname -m)" = x86_64 ] || { echo "moli-image: only x86_64 is pinned (this host is $(uname -m))" >&2; exit 1; }

dir="$(mktemp -d)"; trap 'rm -rf "$dir"' EXIT
curl --proto '=https' --tlsv1.2 -fsSL -o "$dir/moli.tgz" \
  "https://github.com/lexmount/moli/releases/download/v$VERSION/moli-x86_64-unknown-linux-gnu.tar.gz"
echo "$SHA256  $dir/moli.tgz" | sha256sum -c - >&2
tar -xzf "$dir/moli.tgz" -C "$dir"
cp "$dir/moli-v$VERSION-x86_64-unknown-linux-gnu/moli" "$dir/moli"
cat > "$dir/Dockerfile" <<'D'
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends libfontconfig1 fonts-dejavu-core ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY moli /usr/local/bin/moli
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/moli"]
D
docker build -q -t "$IMAGE" "$dir" >&2
echo "$IMAGE"
