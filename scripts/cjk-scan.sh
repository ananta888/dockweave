#!/usr/bin/env bash
# cjk-scan.sh — scan an agent's OpenCode session (reasoning + answer text) for
# CJK characters (U+4E00–U+9FFF and extensions). Qwen models occasionally leak
# Chinese into the reasoning trace even when the answer is in another language;
# this detects it from the already-recorded session data (no new model run).
#
# Usage: cjk-scan.sh <agent-name> [--log FILE]
#   agent-name   DockWeave agent (default: ink-reviewer)
#   --log FILE   append one line per scan to FILE (default: none)
#
# Exit 0 = no CJK found, 1 = CJK found, 2 = could not scan.

set -u

AGENT="${1:-ink-reviewer}"
LOG=""
if [ "${2:-}" = "--log" ] && [ -n "${3:-}" ]; then
  LOG="$3"
fi

# Resolve the agent's container id. Use an explicit dockweave path so the scan
# also works from a minimal environment (e.g. an automation job without the
# login shell's PATH).
DW_CLI=""
if command -v dockweave >/dev/null 2>&1; then
  DW_CLI=dockweave
elif [ -x /usr/local/bin/dockweave ]; then
  DW_CLI=/usr/local/bin/dockweave
elif [ -x "$HOME/.local/bin/dockweave" ]; then
  DW_CLI="$HOME/.local/bin/dockweave"
fi
CID=""
if [ -n "$DW_CLI" ]; then
  CID=$("$DW_CLI" agent inspect "$AGENT" --json 2>/dev/null \
    | python3 -c 'import json,sys; print(json.load(sys.stdin).get("container_id") or "")' 2>/dev/null)
fi
if [ -z "$CID" ]; then
  echo "cjk-scan: could not resolve container for agent '$AGENT'" >&2
  exit 2
fi

# Fetch the session messages and scan them in one Python pass. The curl runs
# inside the container (the OpenCode server binds 127.0.0.1 there); the Python
# scanner reads the JSON from stdin.
RESULT=$(docker exec "$CID" sh -c '
P=$(python3 -c "import json;print(json.load(open(\"/memory/.local/state/opencode/service.json\"))[\"password\"])" 2>/dev/null)
A="Authorization: Basic $(printf "opencode:%s" "$P" | base64)"
SID=$(cat /memory/.dockweave/opencode-session 2>/dev/null)
curl -sS -m 5 "http://127.0.0.1:4096/api/session/$SID/message" -H "$A" 2>/dev/null
' | python3 -c '
import json, sys, re
try:
    d = json.load(sys.stdin)
except Exception:
    sys.stdout.write("scan_error")
    sys.exit(0)
msgs = d.get("data", [])
msgs.sort(key=lambda m: m.get("time", {}).get("created", 0))
cjk = re.compile(r"[\u4e00-\u9fff\u3400-\u4dbf\uf900-\ufaff]")
reasoning_chars = reasoning_cjk = text_chars = text_cjk = 0
examples = []
for m in msgs:
    if m.get("type") != "assistant":
        continue
    for c in m.get("content", []):
        t = c.get("type")
        s = c.get("text", "") or ""
        if t not in ("reasoning", "text"):
            continue
        hits = cjk.findall(s)
        if t == "reasoning":
            reasoning_chars += len(s)
            reasoning_cjk += len(hits)
        else:
            text_chars += len(s)
            text_cjk += len(hits)
        if hits and len(examples) < 5:
            examples.append("".join(hits))
sys.stdout.write(json.dumps({
    "reasoning_chars": reasoning_chars, "reasoning_cjk": reasoning_cjk,
    "text_chars": text_chars, "text_cjk": text_cjk,
    "examples": examples,
}, ensure_ascii=False))
')

if [ "$RESULT" = "scan_error" ]; then
  echo "cjk-scan: could not read session of agent '$AGENT'" >&2
  exit 2
fi

TS=$(date -u +%Y-%m-%dT%H:%M:%SZ)
SUMMARY=$(printf '%s' "$RESULT" | python3 -c '
import json, sys
d = json.load(sys.stdin)
print("reasoning_chars=%d reasoning_cjk=%d text_chars=%d text_cjk=%d" % (
    d["reasoning_chars"], d["reasoning_cjk"], d["text_chars"], d["text_cjk"]))
if d["examples"]:
    print("examples=" + " ".join(d["examples"]))
')

echo "[$TS] agent=$AGENT $SUMMARY"
if [ -n "$LOG" ]; then
  printf '%s\n' "[$TS] agent=$AGENT $SUMMARY" >> "$LOG"
fi

# Exit 1 when CJK was found (so a caller can alert on it), else 0.
printf '%s' "$RESULT" | python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(1 if (d["reasoning_cjk"] or d["text_cjk"]) else 0)'
