#!/usr/bin/env bash
# Privileged rootful validation for the local execution backend.
# Run as root inside the all-in-one container (or on a privileged host) with
# LOCAL_ENABLED=true and a running dockweaved.
set -euo pipefail

dockweave local check --isolation rootful --strict

WORK="${DOCKWEAVE_TEST_ROOT:-/tmp/dw-local-rootful}"
rm -rf "$WORK"
mkdir -p "$WORK/outside"
chmod 777 "$WORK/outside"
OUTSIDE="$WORK/outside/pwn"

cleanup() {
  for n in "${AGENTS[@]:-}"; do
    dockweave agent stop "$n" >/dev/null 2>&1 || true
    dockweave agent remove "$n" --prune >/dev/null 2>&1 || true
  done
}
AGENTS=()
trap cleanup EXIT

suffix="$$"
name="dw-rootful-$suffix"
AGENTS+=("$name")
dockweave agent create "$name" --type custom --image unused \
  --backend local --local-isolation rootful \
  --exec "sh -c 'echo ok > /memory/ok; echo bad > $OUTSIDE 2>/dev/null || echo blocked > /memory/landlock; read x'"
dockweave agent start "$name"
aid=$(dockweave agent list --json | jq -r --arg n "$name" '.[] | select(.name==$n) | .id')
for _ in $(seq 1 50); do
  [ -f "/var/lib/dockweave/local/$aid/memory/landlock" ] && break
  sleep 0.1
done
grep -q ok "/var/lib/dockweave/local/$aid/memory/ok"
grep -q blocked "/var/lib/dockweave/local/$aid/memory/landlock"
[ ! -e "$OUTSIDE" ]

# Mounts and identity.
pid=$(dockweave agent inspect "$name" --json | jq -r '.container_id' | sed 's/^local://')
grep -q " /agent ro," "/proc/$pid/mountinfo"
grep -q " /memory " "/proc/$pid/mountinfo"
grep -q " /workspace " "/proc/$pid/mountinfo"
uid=$(awk '/^Uid:/{print $2}' "/proc/$pid/status")
[ "$uid" -ge 200000 ]

# Rootfs/overlay/chroot.
R="$WORK/rootfs"
mkdir -p "$R/bin" "$R/usr/local/bin"
cp /bin/sh /bin/sleep "$R/bin/"
for f in $(ldd /bin/sh /bin/sleep | awk '/=> \//{print $3} /ld-linux/{print $1}'); do
  cp --parents "$f" "$R" 2>/dev/null || true
done
rname="dw-rootfs-$suffix"
AGENTS+=("$rname")
dockweave agent create "$rname" --type custom --image unused \
  --backend local --local-isolation rootful --local-rootfs "$R" \
  --exec 'sh -c "echo rootfs-ok > /memory/rootfs; exec sleep 60"'
dockweave agent start "$rname"
raid=$(dockweave agent list --json | jq -r --arg n "$rname" '.[] | select(.name==$n) | .id')
for _ in $(seq 1 50); do
  [ -f "/var/lib/dockweave/local/$raid/memory/rootfs" ] && break
  sleep 0.1
done
grep -q rootfs-ok "/var/lib/dockweave/local/$raid/memory/rootfs"
rpid=$(dockweave agent inspect "$rname" --json | jq -r '.container_id' | sed 's/^local://')
grep -q "overlay" "/proc/$rpid/mountinfo"
[ -x "/proc/$rpid/root/bin/sh" ]

echo "rootful local backend validation: OK"
