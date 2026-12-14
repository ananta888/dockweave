#!/usr/bin/env bash
# Entry point for dockweave/local: no Docker inside. The daemon runs local
# agents as processes (namespaces/Landlock/cgroups).
set -Eeuo pipefail

log() { printf '[dockweave] %s\n' "$*" >&2; }

DATA_DIR="${DOCKWEAVE_ROOT:-/var/lib/dockweave}"
RUN_DIR="/run/dockweave"
BROKER_DIR="${DOCKWEAVE_BROKER_DATA_DIR:-$DATA_DIR/broker}"
CONF="/etc/dockweave/dockweaved.conf"
PIDS=()

cleanup() {
  local p
  for p in "${PIDS[@]:-}"; do kill "$p" 2>/dev/null || true; done
}
trap cleanup TERM INT EXIT

start() { "$@" & PIDS+=("$!"); }

mkdir -p "$DATA_DIR" "$RUN_DIR" "$BROKER_DIR" /etc/dockweave /var/log /workspace
chmod 0770 "$RUN_DIR" 2>/dev/null || true
groupadd -f dockweave 2>/dev/null || true

cat >"$CONF" <<EOF
ROOT=$DATA_DIR
SOCKET_PATH=$RUN_DIR/dockweaved.sock
MOUNTD_SOCKET=$RUN_DIR/mountd.sock
DB_PATH=$DATA_DIR/dockweave.db
ADMIN_UIDS=${DOCKWEAVE_ADMIN_UIDS:-0}
MONITOR_UIDS=${DOCKWEAVE_MONITOR_UIDS:-0}
GATEWAY_UIDS=${DOCKWEAVE_GATEWAY_UIDS:-}
AGENT_UID=${DOCKWEAVE_AGENT_UID:-1000}
AGENT_GID=${DOCKWEAVE_AGENT_GID:-1000}
ALLOW_ROOT_CONTAINER=${DOCKWEAVE_ALLOW_ROOT_CONTAINER:-false}
SOCKET_GROUP=dockweave
KNOWLEDGE_DIR=$DATA_DIR/knowledge
BROKER_ADMIN_SOCKET=$BROKER_DIR/admin.sock
ALLOWED_ROOTS=/srv:/home:/opt/projects:$DATA_DIR/shared:/workspace
EGRESS_NFTABLES=${DOCKWEAVE_EGRESS_NFTABLES:-false}
LOCAL_ENABLED=${DOCKWEAVE_LOCAL_ENABLED:-true}
LOCAL_ROOT=${DOCKWEAVE_LOCAL_ROOT:-$DATA_DIR/local}
LOCAL_BASE_ROOTFS=${DOCKWEAVE_LOCAL_BASE_ROOTFS:-$DATA_DIR/local/rootfs}
LOCAL_HELPER_PATH=${DOCKWEAVE_LOCAL_HELPER_PATH:-/usr/local/bin/dockweave-local-init}
LOCAL_CGROUP_ROOT=${DOCKWEAVE_LOCAL_CGROUP_ROOT:-}
LOCAL_REQUIRE_CGROUP=${DOCKWEAVE_LOCAL_REQUIRE_CGROUP:-false}
LOCAL_BROKER_SOCKET=${DOCKWEAVE_LOCAL_BROKER_SOCKET:-$BROKER_DIR/broker.sock}
CHAT_CONTINUITY=${DOCKWEAVE_CHAT_CONTINUITY:-daemon}
EOF

start dockweave-mountd --socket "$RUN_DIR/mountd.sock" --root "$DATA_DIR" --uid 0
for _ in $(seq 1 40); do [ -S "$RUN_DIR/mountd.sock" ] && break; sleep 0.2; done
if [ ! -S "$RUN_DIR/mountd.sock" ]; then log "mountd socket did not appear"; exit 1; fi

start dockweaved --config "$CONF"
for _ in $(seq 1 40); do [ -S "$RUN_DIR/dockweaved.sock" ] && break; sleep 0.5; done
if [ ! -S "$RUN_DIR/dockweaved.sock" ]; then log "dockweaved socket did not appear"; exit 1; fi

if [ -n "${DOCKWEAVE_VAULT_PASSPHRASE:-}" ]; then
  mkdir -p "$BROKER_DIR"; chmod 0700 "$BROKER_DIR"
  FLAGS=()
  [ -f "$BROKER_DIR/vault.json" ] || FLAGS+=(--init)
  start dockweave-broker --data-dir "$BROKER_DIR" "${FLAGS[@]}" \
    --listen "${DOCKWEAVE_BROKER_LISTEN:-0.0.0.0:8787}" \
    --admin-uids 0 --socket-mode 0660 --socket-group dockweave
else
  log "DOCKWEAVE_VAULT_PASSPHRASE not set; credential broker disabled"
fi

if [ "${DOCKWEAVE_WEB:-1}" = "1" ]; then
  start dockweave --socket "$RUN_DIR/dockweaved.sock" web \
    --listen "${DOCKWEAVE_WEB_LISTEN:-0.0.0.0:8788}" \
    --paperclip-url "${DOCKWEAVE_PAPERCLIP_URL:-http://127.0.0.1:3100}"
fi

if [ "${DOCKWEAVE_PAPERCLIP:-1}" = "1" ]; then
  PC_UID="${DOCKWEAVE_PAPERCLIP_UID:-1001}"
  PC_DIR="${DOCKWEAVE_PAPERCLIP_DATA_DIR:-$DATA_DIR/paperclip}"
  export PAPERCLIPAI_BIN="${PAPERCLIPAI_BIN:-$(command -v paperclipai || true)}"
  export DOCKWEAVE_CLI="${DOCKWEAVE_CLI:-$(command -v dockweave)}"
  export DOCKWEAVE_SOCKET="$RUN_DIR/dockweaved.sock"
  export DOCKWEAVE_HOST_WORKSPACE="${DOCKWEAVE_HOST_WORKSPACE:-/workspace}"
  export DOCKWEAVE_PAPERCLIP_HELPER_DIR="${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-/opt/dockweave/deployments/paperclip}"
  id -u paperclip >/dev/null 2>&1 || useradd -u "$PC_UID" -m -s /bin/bash paperclip || true
  usermod -aG dockweave paperclip 2>/dev/null || true
  mkdir -p "$PC_DIR"; chown -R "$PC_UID:$PC_UID" "$PC_DIR"
  if [ ! -f "$PC_DIR/instances/default/config.json" ]; then
    timeout "${DOCKWEAVE_PAPERCLIP_ONBOARD_TIMEOUT:-120}" \
      setpriv --reuid="$PC_UID" --regid="$PC_UID" --init-groups \
      env HOME="$PC_DIR" "$PAPERCLIPAI_BIN" onboard --yes --data-dir "$PC_DIR" \
        --bind lan --no-install-service >>/var/log/paperclip.log 2>&1 \
      || log "Paperclip onboarding stopped; see /var/log/paperclip.log"
  fi
  ( setpriv --reuid="$PC_UID" --regid="$PC_UID" --init-groups \
      env HOME="$PC_DIR" "$PAPERCLIPAI_BIN" run --data-dir "$PC_DIR" \
      >>/var/log/paperclip.log 2>&1 || log "Paperclip exited; see /var/log/paperclip.log" ) &
fi

log "DockWeave local-only is up (data=$DATA_DIR, web=${DOCKWEAVE_WEB_LISTEN:-0.0.0.0:8788})"
wait -n "${PIDS[@]}" || true
log "a managed process exited; shutting down"
