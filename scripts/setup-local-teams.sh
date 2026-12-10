#!/bin/sh
# User-level setup for local agent teams (docs/local-teams.md): web UI service, Paperclip wrapper config,
# herdr image, benchmark project. Needs an installed DockWeave daemon (scripts/install.sh) and, for the
# local model, deployments/llama-decision/install.sh. Idempotent: existing files and services are kept.
#
#   BENCH_DIR   benchmark project (default ~/dockweave-bench/run1), registered as workspace BENCH_WS (bench-run1)
#   SKIP_BENCH=1 / SKIP_HERDR=1 / SKIP_WEB=1 skip a step
set -eu

REPO="$(cd "$(dirname "$0")/.." && pwd)"
CFG="$HOME/.config/dockweave"
UNIT_DIR="$HOME/.config/systemd/user"
SOCK="${DOCKWEAVE_SOCKET:-/run/dockweave/dockweaved.sock}"
DW="$REPO/bin/dockweave"
BENCH_DIR="${BENCH_DIR:-$HOME/dockweave-bench/run1}"
BENCH_WS="${BENCH_WS:-bench-run1}"

say() { printf '\n== %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing: $1 ($2)" >&2; exit 1; }; }

need docker "Docker Engine"
need python3 "Python 3"
[ -x "$DW" ] || (cd "$REPO" && make build)
[ -S "$SOCK" ] || { echo "DockWeave daemon socket $SOCK not found: run scripts/install.sh first" >&2; exit 1; }
mkdir -p "$CFG" "$UNIT_DIR"
chmod 700 "$CFG"

if [ "${SKIP_WEB:-0}" != 1 ]; then
  say "web UI (user service dockweave-web, 127.0.0.1:8790)"
  if [ ! -f "$CFG/web.env" ]; then
    (umask 077; printf 'DOCKWEAVE_WEB_TOKEN=%s\n' "$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')" > "$CFG/web.env")
    echo "token written to $CFG/web.env"
  fi
  if [ ! -f "$UNIT_DIR/dockweave-web.service" ]; then
    sed "s|@REPO@|$REPO|g" "$REPO/deployments/systemd/dockweave-web.user.service" > "$UNIT_DIR/dockweave-web.service"
    systemctl --user daemon-reload
    systemctl --user enable --now dockweave-web.service
  else
    echo "dockweave-web.service exists, kept"
  fi
fi

say "Paperclip"
PC="$(command -v paperclipai || true)"
[ -n "$PC" ] || [ ! -x "$HOME/.local/bin/paperclipai" ] || PC="$HOME/.local/bin/paperclipai"
if [ -z "$PC" ]; then
  echo "paperclipai not found: install it (deployments/paperclip/README.md), then run this script again"
else
  echo "CLI: $PC"
  curl -fsS -m 5 http://127.0.0.1:3100/api/health >/dev/null 2>&1 && echo "server: running on 127.0.0.1:3100" \
    || echo "server not reachable on 127.0.0.1:3100: paperclipai service install / paperclipai run"
  if [ ! -f "$CFG/paperclip.env" ]; then
    (umask 077; sed "s|^PAPERCLIPAI_BIN=.*|PAPERCLIPAI_BIN=$PC|; s|^DOCKWEAVE_CLI=.*|DOCKWEAVE_CLI=$DW|" \
      "$REPO/deployments/paperclip/paperclip.env.example" > "$CFG/paperclip.env")
    echo "wrote $CFG/paperclip.env"
  fi
fi

if [ "${SKIP_HERDR:-0}" != 1 ]; then
  say "herdr image (default runtime of template teams: codex + OpenCode)"
  if docker run --rm --network none --entrypoint opencode dockweave/herdr-agent --version >/dev/null 2>&1; then
    echo "dockweave/herdr-agent exists (with OpenCode)"
  elif [ -x "$REPO/deployments/herdr-agent/herdr" ] || command -v herdr >/dev/null 2>&1; then
    [ -x "$REPO/deployments/herdr-agent/herdr" ] || cp "$(command -v herdr)" "$REPO/deployments/herdr-agent/herdr"
    docker build -t dockweave/herdr-agent "$REPO/deployments/herdr-agent"
  else
    echo "!! dockweave/herdr-agent is missing and no herdr binary was found."
    echo "   Template teams default to herdr; starting them will fail with 'pull access denied'."
    echo "   Fix: install herdr and run 'make agent-images', or choose 'alle ohne herdr' in the team builder."
  fi
fi

say "local model server"
if curl -fsS -m 5 http://172.17.0.1:8085/health >/dev/null 2>&1; then
  echo "llama-decision: running on 172.17.0.1:8085"
else
  echo "not reachable: CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh"
fi

if [ "${SKIP_BENCH:-0}" != 1 ]; then
  say "benchmark project ($BENCH_DIR, workspace $BENCH_WS)"
  [ -f "$BENCH_DIR/check.py" ] || python3 "$REPO/deployments/paperclip/bench/bench.py" init "$BENCH_DIR"
  if "$DW" --socket "$SOCK" workspace list | awk 'NR>1{print $1}' | grep -qx "$BENCH_WS"; then
    echo "workspace $BENCH_WS exists"
  else
    "$DW" --socket "$SOCK" workspace register "$BENCH_WS" "$BENCH_DIR"
  fi
fi

say "next"
echo "open the web UI (token: $CFG/web.env) -> Integrations -> Teams (Vorlagen); see docs/local-teams.md"
