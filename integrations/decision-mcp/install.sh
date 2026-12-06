#!/bin/sh
# Install decision-mcp into an agent: copy the script into the agent's memory (/memory in the container)
# and register it as MCP server "decision". Restart the agent afterwards to load it.
#
#   install.sh AGENT [URL] [MODEL]
#   URL    llama-server base URL (default http://172.17.0.1:8085)
#   MODEL  model alias (default inkling-2-mini-agent)
set -eu

[ $# -ge 1 ] || { echo "usage: $0 AGENT [URL] [MODEL]" >&2; exit 2; }
AGENT="$1"
URL="${2:-http://172.17.0.1:8085}"
MODEL="${3:-inkling-2-mini-agent}"
SOCK="${DOCKWEAVE_SOCKET:-/run/dockweave/dockweaved.sock}"
HERE="$(cd "$(dirname "$0")" && pwd)"

MEM="$(dockweave --socket "$SOCK" agent paths "$AGENT" --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["memory_dir"])')"
DEST="$MEM/.local/lib/decision-mcp"
if ! install -D -m644 "$HERE/decision-mcp.mjs" "$DEST/decision-mcp.mjs" 2>/dev/null; then
  echo "no write access to $DEST, retrying with sudo" >&2
  sudo install -D -m644 "$HERE/decision-mcp.mjs" "$DEST/decision-mcp.mjs"
fi

BODY=$(python3 - "$URL" "$MODEL" <<'EOF'
import json, sys
print(json.dumps({"name": "decision", "transport": "stdio", "command": "node",
                  "args": ["/memory/.local/lib/decision-mcp/decision-mcp.mjs", "--url", sys.argv[1], "--model", sys.argv[2]],
                  "enabled": True}))
EOF
)
API="http://dockweave/api/v1/agents/$AGENT/mcp"
ID="$(curl -fsS --unix-socket "$SOCK" "$API" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(next((m.get("id","") for m in (d if isinstance(d, list) else []) if m.get("name") == "decision"), ""))')"
if [ -n "$ID" ]; then
  curl -fsS --unix-socket "$SOCK" -X PATCH "$API/$ID" -H 'Content-Type: application/json' -d "$BODY" >/dev/null
  echo "updated MCP 'decision' of $AGENT"
else
  curl -fsS --unix-socket "$SOCK" -X POST "$API" -H 'Content-Type: application/json' -d "$BODY" >/dev/null
  echo "added MCP 'decision' to $AGENT"
fi
echo "restart the agent to load it: dockweave agent restart $AGENT"
