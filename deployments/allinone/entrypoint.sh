#!/usr/bin/env bash
# Entry point for dockweave/allinone: starts a nested Docker daemon, the
# DockWeave control plane, the credential broker, the web UI and optionally
# Paperclip. Everything runs in this one container; agents are inner
# containers of the nested daemon.
set -Eeuo pipefail

log() { printf '[dockweave] %s\n' "$*" >&2; }

DATA_DIR="${DOCKWEAVE_ROOT:-/var/lib/dockweave}"
RUN_DIR="/run/dockweave"
BROKER_DIR="${DOCKWEAVE_BROKER_DATA_DIR:-$DATA_DIR/broker}"
CONF="/etc/dockweave/dockweaved.conf"
PIDS=()

cleanup() {
  local p
  for p in "${PIDS[@]:-}"; do
    kill "$p" 2>/dev/null || true
  done
}
trap cleanup TERM INT EXIT

start() {
  "$@" &
  PIDS+=("$!")
}

mkdir -p "$DATA_DIR" "$RUN_DIR" "$BROKER_DIR" /etc/dockweave
chmod 0770 "$RUN_DIR" 2>/dev/null || true
groupadd -f dockweave 2>/dev/null || true

# ---- nested Docker ---------------------------------------------------------
DOCKER_UP=0
wait_docker() {
  local i
  for i in $(seq 1 60); do
    if timeout 5 docker info >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 1
}

DOCKERD_PID=""
start_dockerd() {
  local driver="$1"
  mkdir -p /var/lib/docker
  log "starting dockerd (storage-driver=$driver)"
  dockerd \
    --host=unix:///var/run/docker.sock \
    --storage-driver="$driver" \
    --iptables=true \
    >>/var/log/dockerd.log 2>&1 &
  DOCKERD_PID=$!
  PIDS+=("$DOCKERD_PID")
}

if [ "${DOCKWEAVE_DIND:-1}" = "1" ]; then
  if timeout 5 docker info >/dev/null 2>&1; then
    DOCKER_UP=1
  else
    start_dockerd "${DOCKWEAVE_DIND_STORAGE:-overlay2}"
    if ! wait_docker; then
      log "dockerd did not become ready with the configured driver"
      if [ "${DOCKWEAVE_DIND_STORAGE:-overlay2}" != "vfs" ]; then
        kill "$DOCKERD_PID" 2>/dev/null || true
        wait "$DOCKERD_PID" 2>/dev/null || true
        log "retrying with vfs (slower, more disk)"
        start_dockerd vfs
        if ! wait_docker; then
          tail -80 /var/log/dockerd.log >&2 || true
          log "dockerd failed; is the container privileged?"
          exit 1
        fi
      else
        tail -80 /var/log/dockerd.log >&2 || true
        exit 1
      fi
    fi
    DOCKER_UP=1
  fi
fi

# ---- daemon configuration --------------------------------------------------
cat >"$CONF" <<EOF
ROOT=$DATA_DIR
SOCKET_PATH=$RUN_DIR/dockweaved.sock
MOUNTD_SOCKET=$RUN_DIR/mountd.sock
DB_PATH=$DATA_DIR/dockweave.db
ADMIN_UIDS=0
MONITOR_UIDS=0
AGENT_UID=${DOCKWEAVE_AGENT_UID:-1000}
AGENT_GID=${DOCKWEAVE_AGENT_GID:-1000}
ALLOW_ROOT_CONTAINER=${DOCKWEAVE_ALLOW_ROOT_CONTAINER:-false}
SOCKET_GROUP=dockweave
KNOWLEDGE_DIR=$DATA_DIR/knowledge
BROKER_ADMIN_SOCKET=$BROKER_DIR/admin.sock
ALLOWED_ROOTS=/srv:/home:/opt/projects:$DATA_DIR/shared:/workspace
EGRESS_NFTABLES=${DOCKWEAVE_EGRESS_NFTABLES:-false}
CHAT_CONTINUITY=${DOCKWEAVE_CHAT_CONTINUITY:-daemon}
EOF

# ---- privileged mount helper + daemon --------------------------------------
start dockweave-mountd --socket "$RUN_DIR/mountd.sock" --root "$DATA_DIR" --uid 0
for _ in $(seq 1 40); do
  [ -S "$RUN_DIR/mountd.sock" ] && break
  sleep 0.2
done
if [ ! -S "$RUN_DIR/mountd.sock" ]; then
  log "dockweave-mountd socket did not appear"
  exit 1
fi
start dockweaved --config "$CONF"

for _ in $(seq 1 40); do
  [ -S "$RUN_DIR/dockweaved.sock" ] && break
  sleep 0.5
done
if [ ! -S "$RUN_DIR/dockweaved.sock" ]; then
  log "dockweaved socket did not appear"
  exit 1
fi

# ---- credential broker (optional) -----------------------------------------
if [ -n "${DOCKWEAVE_VAULT_PASSPHRASE:-}" ]; then
  mkdir -p "$BROKER_DIR"
  chmod 0700 "$BROKER_DIR"
  if [ ! -f "$BROKER_DIR/vault.json" ]; then
    log "initialising credential vault in $BROKER_DIR"
    dockweave-broker --init --data-dir "$BROKER_DIR" || log "vault init failed"
  fi
  start dockweave-broker \
    --data-dir "$BROKER_DIR" \
    --listen "${DOCKWEAVE_BROKER_LISTEN:-0.0.0.0:8787}" \
    --admin-uids 0 \
    --socket-mode 0660 \
    --socket-group dockweave
else
  log "DOCKWEAVE_VAULT_PASSPHRASE not set; credential broker disabled"
fi

# ---- agent runtime image (optional, first start) ---------------------------
if [ "$DOCKER_UP" = "1" ] && [ "${DOCKWEAVE_BUILD_AGENT_IMAGE:-auto}" != "0" ]; then
  AGENT_IMAGE="${DOCKWEAVE_AGENT_IMAGE:-dockweave/agent-runtime:local}"
  if ! docker image inspect "$AGENT_IMAGE" >/dev/null 2>&1; then
    log "building $AGENT_IMAGE in the background (first start, this takes a while)"
    # Not tracked in PIDS: a finished build must not stop the control plane.
    ( docker build -t "$AGENT_IMAGE" /opt/dockweave/agent-runtime \
        >>/var/log/agent-image.log 2>&1 \
        && log "agent image $AGENT_IMAGE ready" \
        || log "agent image build failed; see /var/log/agent-image.log" ) &
  fi
fi

# ---- web UI + Paperclip ----------------------------------------------------
if [ "${DOCKWEAVE_WEB:-1}" = "1" ]; then
  start dockweave --socket "$RUN_DIR/dockweaved.sock" web \
    --listen "${DOCKWEAVE_WEB_LISTEN:-0.0.0.0:8788}" \
    --paperclip-url "${DOCKWEAVE_PAPERCLIP_URL:-http://127.0.0.1:3100}"
fi

if [ "${DOCKWEAVE_PAPERCLIP:-0}" = "1" ]; then
  PC_UID="${DOCKWEAVE_PAPERCLIP_UID:-1001}"
  PC_DIR="${DOCKWEAVE_PAPERCLIP_DATA_DIR:-$DATA_DIR/paperclip}"
  export PAPERCLIPAI_BIN="${PAPERCLIPAI_BIN:-$(command -v paperclipai || true)}"
  export DOCKWEAVE_CLI="${DOCKWEAVE_CLI:-$(command -v dockweave)}"
  export DOCKWEAVE_SOCKET="$RUN_DIR/dockweaved.sock"
  export DOCKWEAVE_HOST_WORKSPACE="${DOCKWEAVE_HOST_WORKSPACE:-/workspace}"
  export DOCKWEAVE_PAPERCLIP_HELPER_DIR="${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-/opt/dockweave/deployments/paperclip}"

  if ! id -u paperclip >/dev/null 2>&1; then
    useradd -u "$PC_UID" -m -s /bin/bash paperclip || true
  fi
  usermod -aG dockweave paperclip 2>/dev/null || true
  mkdir -p "$PC_DIR" /var/log
  chown -R "$PC_UID:$PC_UID" "$PC_DIR"

  # Paperclip's embedded PostgreSQL refuses to run as root. Onboard and run
  # as the unprivileged paperclip user; state stays in the data volume.
  if [ ! -f "$PC_DIR/instances/default/config.json" ]; then
    log "onboarding Paperclip as uid $PC_UID (timeout ${DOCKWEAVE_PAPERCLIP_ONBOARD_TIMEOUT:-120}s)"
    timeout "${DOCKWEAVE_PAPERCLIP_ONBOARD_TIMEOUT:-120}" \
      setpriv --reuid="$PC_UID" --regid="$PC_UID" --init-groups \
      env HOME="$PC_DIR" "$PAPERCLIPAI_BIN" onboard --yes --data-dir "$PC_DIR" \
        --bind lan --no-install-service \
      >>/var/log/paperclip.log 2>&1 \
      || log "Paperclip onboarding stopped; see /var/log/paperclip.log"
  fi
  log "starting Paperclip as uid $PC_UID"
  ( setpriv --reuid="$PC_UID" --regid="$PC_UID" --init-groups \
      env HOME="$PC_DIR" "$PAPERCLIPAI_BIN" run --data-dir "$PC_DIR" \
      >>/var/log/paperclip.log 2>&1 \
      || log "Paperclip exited; see /var/log/paperclip.log" ) &
fi

log "DockWeave is up (data=$DATA_DIR, web=${DOCKWEAVE_WEB_LISTEN:-0.0.0.0:8788})"

# Keep the container alive and fail fast if a core process dies.
wait -n "${PIDS[@]}" || true
log "a managed process exited; shutting down"
