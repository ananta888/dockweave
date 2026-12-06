#!/bin/sh
# dockweave-herdr — herdr runtime entrypoint for DockWeave agents.
#
# Runs inside the DockWeave sandbox container. Starts the herdr headless
# server, creates a workspace pane and launches the harness as a
# herdr-managed agent. The container stays the security boundary; herdr owns
# the terminal/session inside it.
set -u

# herdr keeps config + session under $HOME/.config/herdr; DockWeave mounts
# long-term memory at /memory, so force HOME there to persist herdr and
# harness (codex) state across container recreates.
export HOME="/memory"
mkdir -p "$HOME/.config/herdr"

KIND="${DOCKWEAVE_HARNESS_KIND:-codex}"
NAME="${DOCKWEAVE_HARNESS_NAME:-agent}"
CWD="${DOCKWEAVE_HARNESS_CWD:-/workspace}"

# 1. Start the headless herdr server.
herdr server &
SERVER_PID=$!
trap 'herdr server stop >/dev/null 2>&1; kill "$SERVER_PID" 2>/dev/null' TERM INT

# 2. Wait for the server socket to become ready.
ready=0
for _ in $(seq 1 100); do
  if herdr status 2>/dev/null | grep -q 'status: running'; then ready=1; break; fi
  sleep 0.2
done
if [ "$ready" != 1 ]; then
  echo "dockweave-herdr: herdr server did not become ready" >&2
  exit 1
fi

# 3. Create the workspace and read the auto-created pane id.
out="$(herdr workspace create --cwd "$CWD" 2>/dev/null || true)"
pane="$(printf '%s' "$out" | grep -oE '"pane_id":"[^"]+"' | head -1 | cut -d'"' -f4)"
[ -z "$pane" ] && pane="w1:p1"

# 4. Launch the harness as a herdr-managed agent in the pane. Best-effort:
#    the harness may require interactive auth; herdr still owns and tracks
#    the pane in that case.
ARGS="${DOCKWEAVE_HARNESS_ARGS:-}"
if [ -n "$ARGS" ]; then
  # herdr agent start already launches the canonical binary for KIND; drop a
  # leading binary name from the agent command (e.g. "codex --flag").
  FIRST=${ARGS%% *}
  if [ "$(basename "$FIRST")" = "$KIND" ]; then
    if [ "$FIRST" = "$ARGS" ]; then ARGS=""; else ARGS=${ARGS#* }; fi
  fi
fi
# OpenCode: start its service and pin one session, so the TUI in the pane and
# DockWeave's native backend (HTTP API, /memory/.dockweave/opencode-session)
# work on the same conversation.
if [ "$KIND" = "opencode" ]; then
  opencode service set hostname 127.0.0.1 >/dev/null 2>&1 || true
  opencode service set port 4096 >/dev/null 2>&1 || true
  opencode service start >/dev/null 2>&1 || opencode service restart >/dev/null 2>&1 || true
  for _ in $(seq 1 100); do
    opencode api GET /api/session >/dev/null 2>&1 && break
    sleep 0.2
  done
  SID=""
  [ -f "$HOME/.dockweave/opencode-session" ] && SID=$(cat "$HOME/.dockweave/opencode-session")
  if [ -z "$SID" ]; then
    SID=$(opencode api POST /api/session --data "{\"title\":\"dockweave\",\"location\":{\"directory\":\"$CWD\"}}" \
      | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["id"])' 2>/dev/null || true)
    if [ -n "$SID" ]; then
      mkdir -p "$HOME/.dockweave"
      printf '%s' "$SID" > "$HOME/.dockweave/opencode-session"
    fi
  fi
  [ -n "$SID" ] && ARGS="--session $SID --auto${ARGS:+ $ARGS}"
fi

if [ -n "$ARGS" ]; then
  herdr agent start "$NAME" --kind "$KIND" --pane "$pane" --timeout 30000 -- $ARGS 2>/dev/null || true
else
  herdr agent start "$NAME" --kind "$KIND" --pane "$pane" --timeout 30000 2>/dev/null || true
fi

echo "dockweave-herdr: herdr server running, agent=$NAME kind=$KIND pane=$pane" >&2

# 5. Focus the agent pane, then attach the container's main TTY to the herdr
#    session. If the client detaches, reattach so the server and panes stay alive.
herdr agent focus "$NAME" >/dev/null 2>&1 || true
while true; do
  herdr || true
  sleep 1
done
