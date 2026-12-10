#!/usr/bin/env bash
# Prepare a read-only base rootfs for the local execution backend (ADR 0004).
#
#   sudo ./scripts/prepare-local-rootfs.sh [IMAGE] [DEST]
#
# Defaults: IMAGE=dockweave/agent-runtime:local, DEST=/var/lib/dockweave/local/rootfs
# Set FORCE=1 to replace an existing DEST.
#
# The rootfs is exported from the image once; the local backend does not need
# a Docker daemon at agent runtime.
set -euo pipefail

IMAGE="${1:-dockweave/agent-runtime:local}"
DEST="${2:-/var/lib/dockweave/local/rootfs}"
FORCE="${FORCE:-0}"

if ! command -v docker >/dev/null 2>&1; then
  echo "error: docker is required to export the base rootfs" >&2
  exit 1
fi
if [ -e "$DEST" ] && [ "$FORCE" != "1" ]; then
  echo "error: $DEST already exists (set FORCE=1 to replace it)" >&2
  exit 1
fi

tmp="$(mktemp -d)"
cid=""
cleanup() {
  [ -n "$cid" ] && docker rm -f "$cid" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT

echo "==> creating container from $IMAGE"
cid="$(docker create "$IMAGE")"
echo "==> exporting rootfs to $tmp"
docker export "$cid" | tar -x -C "$tmp"

for p in bin/sh usr/local/bin; do
  if [ ! -e "$tmp/$p" ]; then
    echo "error: exported rootfs lacks $p" >&2
    exit 1
  fi
done

digest="$(docker image inspect -f '{{.Id}}' "$IMAGE" 2>/dev/null || echo unknown)"
mkdir -p "$(dirname "$DEST")"
rm -rf "$DEST"
mv "$tmp" "$DEST"
trap - EXIT
cleanup
mkdir -p "$DEST"
cat >"$DEST/.dockweave-rootfs.json" <<EOF
{"image":"$IMAGE","digest":"$digest","created":"$(date -u +%Y-%m-%dT%H:%M:%SZ)"}
EOF
chmod 0644 "$DEST/.dockweave-rootfs.json"

echo "==> rootfs ready: $DEST"
echo "    image:  $IMAGE"
echo "    digest: $digest"
