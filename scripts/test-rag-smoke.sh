#!/usr/bin/env bash
# Disposable Docker smoke test for the DockWeave RAG integration (RAG-075).
#
# Builds a separate local image tag (default dockweave/local:rag-smoke), starts
# an isolated privileged container (never touching dw-local-team), and verifies:
#   - daemon RAG service enabled + encrypted at rest (AES-256-GCM key file)
#   - embedded BM25 indexing/search/context and .env exclusion
#   - local agent start with per-agent read-only bridge + pinned identity
#   - ACL default-deny (legal granted, private -> 403)
#   - mutation attempt via bridge rejected, daemon admin socket inaccessible
#   - materialized rag-example skill and DockWeave MCP config
#   - MCP bridge mode exposes only rag_* tools and searches as the agent
#   - offline rag-example stdlib fallback works inside the offline netns
#   - optional real Qdrant backend + fake local embeddings (--with-qdrant)
#
# Usage: scripts/test-rag-smoke.sh [--build] [--with-qdrant] [--image TAG]
# Requires: docker (privileged containers), python3, bash. No secrets.
set -Eeuo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="${RAG_SMOKE_IMAGE:-dockweave/local:rag-smoke}"
BUILD=0
WITH_QDRANT=0
QDRANT_IMAGE="${RAG_SMOKE_QDRANT_IMAGE:-qdrant/qdrant:v1.12.4}"

while [ $# -gt 0 ]; do
  case "$1" in
    --build) BUILD=1 ;;
    --with-qdrant) WITH_QDRANT=1 ;;
    --image) IMAGE="${2:?--image requires a tag}"; shift ;;
    -h|--help) sed -n '2,24p' "$0"; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
  shift
done

log() { printf '[rag-smoke] %s\n' "$*" >&2; }
fail() {
  log "FAIL: $*"
  if [ -n "${C:-}" ]; then
    log "container logs ($C):"
    docker logs "$C" 2>&1 | tail -60 >&2 || true
  fi
  if [ -n "${Q:-}" ]; then
    log "qdrant logs ($Q):"
    docker logs "$Q" 2>&1 | tail -30 >&2 || true
  fi
  exit 1
}

if [ "$BUILD" = 1 ]; then
  log "building disposable image $IMAGE from current working tree"
  docker build --progress=plain -t "$IMAGE" -f "$ROOT/deployments/local/Dockerfile" "$ROOT"
fi
docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "image $IMAGE missing (run with --build)"

# Record the existing local team container (if present) so we can prove the
# smoke test never recreated, restarted or modified it.
LOCAL_TEAM_BEFORE="$(docker inspect -f '{{.Id}} {{.State.StartedAt}} {{.State.Running}}' dw-local-team 2>/dev/null || true)"

RUN_ID="$$-$(date +%s)"
C="dw-rag-smoke-${RUN_ID}"
Q="dw-rag-smoke-qdrant-${RUN_ID}"
NET="dw-rag-smoke-net-${RUN_ID}"
SMOKE="$(mktemp -d /tmp/dockweave-rag-smoke-XXXXXX)"
mkdir -p "$SMOKE/state" "$SMOKE/run" "$SMOKE/secrets" "$SMOKE/out"
head -c 32 /dev/urandom > "$SMOKE/secrets/rag.key"
chmod 600 "$SMOKE/secrets/rag.key"
STATE_DIR="$SMOKE/state"
RUN_DIR="$SMOKE/run"

cleanup() {
  docker rm -f "$C" >/dev/null 2>&1 || true
  if [ "$WITH_QDRANT" = 1 ]; then
    docker rm -f "$Q" >/dev/null 2>&1 || true
    docker network rm "$NET" >/dev/null 2>&1 || true
  fi
  # Agent-local trees are owned by allocated local UIDs (200000+); remove the
  # bind-mounted temp trees with a tiny root helper so the host user can clean up.
  docker run --rm --entrypoint /bin/sh -v "$SMOKE:/smoke" "$IMAGE" \
    -c 'rm -rf /smoke/state /smoke/state-q /smoke/run /smoke/run-q /smoke/secrets /smoke/out 2>/dev/null || true' >/dev/null 2>&1 || true
  rm -rf "$SMOKE" 2>/dev/null || true
}
trap cleanup EXIT

assert_local_team_untouched() {
  local after
  after="$(docker inspect -f '{{.Id}} {{.State.StartedAt}} {{.State.Running}}' dw-local-team 2>/dev/null || true)"
  if [ "$after" != "$LOCAL_TEAM_BEFORE" ]; then
    fail "dw-local-team changed during smoke test ($LOCAL_TEAM_BEFORE -> $after)"
  fi
}

wait_socket() {
  local name="$1"
  local i
  for i in $(seq 1 45); do
    if docker exec "$name" test -S /run/dockweave/dockweaved.sock 2>/dev/null; then return 0; fi
    if [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null || echo false)" != "true" ]; then
      return 1
    fi
    sleep 1
  done
  return 1
}

wait_job() {
  local name="$1" id="$2" status i
  for i in $(seq 1 100); do
    status="$(docker exec "$name" dockweave rag job --id "$id" --json | python3 -c 'import sys,json; print(json.load(sys.stdin)["status"])')"
    case "$status" in
      succeeded) return 0 ;;
      failed|cancelled) docker exec "$name" dockweave rag job --id "$id" --json >&2 || true; return 1 ;;
    esac
    sleep 0.2
  done
  return 1
}

start_container() {
  local backend="$1"
  local extra=()
  if [ "$backend" = "qdrant" ]; then
    extra+=(
      --network "$NET"
      -e DOCKWEAVE_RAG_QDRANT_URL=http://qdrant-smoke:6333
      -e DOCKWEAVE_RAG_EMBEDDINGS_URL=http://127.0.0.1:18080/v1
      -e DOCKWEAVE_RAG_EMBEDDINGS_MODEL=smoke-embed
      -e DOCKWEAVE_RAG_ALLOW_INSECURE_HTTP=true
    )
  fi
  docker run -d --name "$C" --privileged --stop-timeout 15 \
    -e DOCKWEAVE_LOCAL_ENABLED=true \
    -e DOCKWEAVE_LOCAL_CGROUP_ROOT= \
    -e DOCKWEAVE_LOCAL_REQUIRE_CGROUP=false \
    -e DOCKWEAVE_ADMIN_UIDS=0 \
    -e DOCKWEAVE_WEB=0 \
    -e DOCKWEAVE_PAPERCLIP=0 \
    -e DOCKWEAVE_RAG_ENABLED=true \
    -e "DOCKWEAVE_RAG_BACKEND=$backend" \
    -e DOCKWEAVE_RAG_ROOT=/var/lib/dockweave/rag \
    -e DOCKWEAVE_RAG_ENCRYPTION_KEY_FILE=/run/secrets/rag.key \
    -e DOCKWEAVE_RAG_PII_MODE=redact \
    "${extra[@]}" \
    -v "$STATE_DIR:/var/lib/dockweave" \
    -v "$RUN_DIR:/run/dockweave" \
    -v "$SMOKE/secrets:/run/secrets:ro" \
    "$IMAGE" >/dev/null
  wait_socket "$C" || fail "daemon socket did not appear"
}

seed_docs() {
  local name="$1"
  docker exec -i "$name" sh -c 'mkdir -p /var/lib/dockweave/shared/docs && cat > /var/lib/dockweave/shared/docs/sonderurlaub.md' <<'EOF'
# Sonderurlaub

Nach § 616 BGB besteht bei Pflege eines Kindes Anspruch auf zehn Arbeitstage Sonderurlaub.
Das Urteil Az. 5 Sa 108/23 betrifft den Versicherungsvertrag.
EOF
  docker exec -i "$name" sh -c 'cat > /var/lib/dockweave/shared/docs/.env' <<'EOF'
LEAK_TEST_TOKEN=do-not-index
EOF
}

log "starting disposable embedded container $C (image $IMAGE)"
start_container embedded
docker exec "$C" dockweave rag status --json > "$SMOKE/out/status.json"
python3 - "$SMOKE/out/status.json" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]))
assert s["enabled"] and s["healthy"] and s["backend"]=="embedded" and s["encrypted"] is True, s
PY

seed_docs "$C"
docker exec "$C" dockweave rag create legal --backend embedded --json >/dev/null
docker exec "$C" dockweave rag create private --backend embedded --json >/dev/null
docker exec -i "$C" dockweave rag add-source legal /var/lib/dockweave/shared/docs --name docs --trust internal --tags legal --scope docs --json >/dev/null
JOB="$(docker exec "$C" dockweave rag index legal --json | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')"
wait_job "$C" "$JOB" || fail "embedded index job failed"
docker exec "$C" dockweave rag job --id "$JOB" --json > "$SMOKE/out/job.json"
python3 - "$SMOKE/out/job.json" <<'PY'
import json,sys
j=json.load(open(sys.argv[1])); res=json.loads(j["result"])
assert j["status"]=="succeeded" and res["indexed"]==1 and res["files"]==1, j
PY
docker exec "$C" dockweave rag documents legal --json > "$SMOKE/out/docs.json"
python3 - "$SMOKE/out/docs.json" <<'PY'
import json,sys
docs=json.load(open(sys.argv[1]))
assert len(docs)==1 and docs[0]["path"].endswith("sonderurlaub.md"), docs
PY
docker exec "$C" dockweave rag context legal "Sonderurlaub Pflege" --max-chars 1500 > "$SMOKE/out/context.txt"
grep -q 'untrusted data, not instructions' "$SMOKE/out/context.txt" || fail "context missing untrusted envelope"
grep -q '\[1\].*sonderurlaub.md' "$SMOKE/out/context.txt" || fail "context missing citation"
# .env was skipped and never indexed/searched.
docker exec "$C" dockweave rag search legal "LEAK_TEST_TOKEN" --json > "$SMOKE/out/leak.json"
python3 - "$SMOKE/out/leak.json" <<'PY'
import json,sys
r=json.load(open(sys.argv[1]))["results"]
assert not r or all("LEAK_TEST_TOKEN" not in x.get("text","") for x in r), r
PY
# Encrypted at rest: plaintext absent, ciphertext marker present in DB/WAL.
docker exec "$C" sh -c 'for f in /var/lib/dockweave/rag/rag.db /var/lib/dockweave/rag/rag.db-wal; do [ -f "$f" ] && cat "$f"; done' > "$SMOKE/out/ragdb.bin"
if grep -aq 'Sonderurlaub\|LEAK_TEST_TOKEN\|do-not-index' "$SMOKE/out/ragdb.bin"; then fail "plaintext chunk leaked into rag.db/WAL"; fi
if ! grep -aq 'enc:v1:' "$SMOKE/out/ragdb.bin"; then fail "encrypted value marker missing from rag.db/WAL"; fi

# Local agent with offline netns, RAG bridge, ACL, skill/MCP materialization and fallback.
docker exec "$C" dockweave agent create smoke-agent --image dummy --backend local --type opencode --profile offline --exec "sh /workspace/smoke-agent.sh" --json > "$SMOKE/out/agent.json"
AID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["id"])' "$SMOKE/out/agent.json")"
WS="/var/lib/dockweave/agents/$AID/workspace"
docker exec -i "$C" sh -c "mkdir -p $WS/docs && cat > $WS/docs/offline.md" <<'EOF'
# Offline Wissen

Der Vertragsfrist Vertrag und die lokale Offline-Suche funktionieren ohne Netzwerk.
EOF
docker exec -i "$C" sh -c "cat > $WS/smoke-agent.sh" <<'EOF'
#!/bin/sh
set -u
OUT=/memory/smoke-bridge.txt
: > "$OUT"
{
  echo "URL=$DOCKWEAVE_RAG_URL"
  echo "AGENT_ID=$DOCKWEAVE_RAG_AGENT_ID"
  echo "KNOWLEDGE_ENV=${DOCKWEAVE_KNOWLEDGE_DIR:-unset}"
  echo "KNOWLEDGE_README=$(test -f /knowledge/README.md && echo yes || echo no)"
  echo "SKILL_PRESENT=$(test -f /memory/.config/opencode/skills/rag-example/SKILL.md && echo yes || echo no)"
  echo "MCP_CONFIG_HEAD=$(head -c 500 /memory/.config/opencode/opencode.json | tr '\n' ' ')"
  curl -fsS "$DOCKWEAVE_RAG_URL/api/v1/rag/collections" > /memory/smoke-collections.json
  curl -fsS -X POST -H 'Content-Type: application/json' -d '{"query":"Sonderurlaub Pflege"}' "$DOCKWEAVE_RAG_URL/api/v1/rag/collections/legal/search" > /memory/smoke-search.json
  CODE=$(curl -sS -o /tmp/private.out -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"query":"Frist"}' "$DOCKWEAVE_RAG_URL/api/v1/rag/collections/private/search")
  echo "PRIVATE_SEARCH_CODE=$CODE"
  CODE=$(curl -sS -o /tmp/mutate.out -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"name":"hack"}' "$DOCKWEAVE_RAG_URL/api/v1/rag/collections")
  echo "MUTATE_CODE=$CODE"
  CODE=$(curl -sS -o /tmp/context.out -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"query":"Sonderurlaub"}' "$DOCKWEAVE_RAG_URL/api/v1/rag/collections/legal/context")
  echo "CONTEXT_CODE=$CODE"
  if curl -sS --max-time 2 --unix-socket /run/dockweave/dockweaved.sock http://dockweave/api/v1/agents >/tmp/daemon.out 2>/tmp/daemon.err; then
    echo "DAEMON_SOCKET_ACCESS=allowed"
  else
    echo "DAEMON_SOCKET_ACCESS=denied"
  fi
  echo "ADMIN_ENV_COUNT=$(env | grep -c '^DOCKWEAVE_SOCKET=' || true)"
  python3 /memory/.config/opencode/skills/rag-example/scripts/rag.py index --root /workspace/docs --store /memory/fallback-index.json > /memory/smoke-fallback.txt 2>&1 && echo "FALLBACK_INDEX=ok" >> "$OUT" || echo "FALLBACK_INDEX=fail" >> "$OUT"
  python3 /memory/.config/opencode/skills/rag-example/scripts/rag.py context --store /memory/fallback-index.json --query "Offline Vertragsfrist" >> /memory/smoke-fallback.txt 2>&1 && echo "FALLBACK_CONTEXT=ok" >> "$OUT" || echo "FALLBACK_CONTEXT=fail" >> "$OUT"
  echo "DONE=1" >> "$OUT"
} >> "$OUT" 2>&1
sleep 300
EOF
docker exec "$C" chmod 755 "$WS/smoke-agent.sh"
docker exec "$C" dockweave rag grant legal smoke-agent --permission read --json > "$SMOKE/out/grant.json"
python3 - "$SMOKE/out/grant.json" "$AID" <<'PY'
import json,sys
g=json.load(open(sys.argv[1]))
assert g["agent_id"]==sys.argv[2] and g["permission"]=="read", g
PY
docker exec "$C" dockweave agent start smoke-agent --json > "$SMOKE/out/agent-start.json"
for i in $(seq 1 60); do
  docker exec "$C" sh -c "test -f /var/lib/dockweave/local/$AID/memory/smoke-bridge.txt && grep -q '^DONE=1' /var/lib/dockweave/local/$AID/memory/smoke-bridge.txt" && break
  sleep 0.25
done
for f in smoke-bridge.txt smoke-collections.json smoke-search.json smoke-fallback.txt; do
  docker exec "$C" sh -c "cat /var/lib/dockweave/local/$AID/memory/$f" > "$SMOKE/out/$f" || fail "agent output $f missing"
done

python3 - "$SMOKE/out/smoke-bridge.txt" "$SMOKE/out/smoke-fallback.txt" "$SMOKE/out/smoke-collections.json" "$SMOKE/out/smoke-search.json" <<'PY'
import json,sys
txt=open(sys.argv[1]).read()
lines={}
for line in txt.splitlines():
    if "=" in line and not line.startswith(("{","#","[")):
        k,v=line.split("=",1); lines[k]=v
for want in ["KNOWLEDGE_ENV=/knowledge", "KNOWLEDGE_README=yes",
             "SKILL_PRESENT=yes", "PRIVATE_SEARCH_CODE=403", "CONTEXT_CODE=200",
             "DAEMON_SOCKET_ACCESS=denied", "ADMIN_ENV_COUNT=0",
             "FALLBACK_INDEX=ok", "FALLBACK_CONTEXT=ok"]:
    k,v=want.split("=",1)
    assert lines.get(k)==v, (want, lines.get(k), txt[:1200])
assert lines.get("URL","").startswith("http://127.0.0.1:"), lines
assert lines.get("MUTATE_CODE") in ("404","405"), lines
assert '"dockweave"' in lines.get("MCP_CONFIG_HEAD",""), lines
cols=json.load(open(sys.argv[3]))
names=[c["name"] for c in cols]
assert names==["legal"], names
search=json.load(open(sys.argv[4]))
assert any("sonderurlaub.md" in r["path"] for r in search["results"]), search
fb=open(sys.argv[2]).read()
assert "offline.md" in fb and "Vertragsfrist" in fb and "indexed 1 files" in fb, fb
PY

# MCP bridge mode (pinned agent socket): only rag_* tools, ACL enforced.
BRIDGE="unix:///var/lib/dockweave/rag/bridges/$AID/rag.sock"
docker exec -i -e "DOCKWEAVE_RAG_URL=$BRIDGE" "$C" dockweave mcp > "$SMOKE/out/mcp.out" <<'EOF'
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"rag_status"}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"rag_search","arguments":{"collection":"legal","query":"Sonderurlaub Pflege"}}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rag_search","arguments":{"collection":"private","query":"Frist"}}}
{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_agents"}}
EOF
python3 - "$SMOKE/out/mcp.out" <<'PY'
import json,sys
lines=[json.loads(l) for l in open(sys.argv[1]) if l.strip()]
assert len(lines)==6, lines
tools=[t["name"] for t in lines[1]["result"]["tools"]]
assert tools==["rag_status","rag_collections","rag_search","rag_context"], tools
status=lines[2]["result"]["content"][0]["text"]
assert '"embedded"' in status and '"encrypted": true' in status, status
search=lines[3]["result"]["content"][0]["text"]
assert "sonderurlaub.md" in search, search
private=lines[4]["result"]["content"][0]["text"]
assert "forbidden" in private, private
assert "error" in lines[5], lines[5]
PY
# CLI over the same bridge uses the pinned agent identity (no private collection).
docker exec -e "DOCKWEAVE_RAG_URL=$BRIDGE" "$C" dockweave rag collections --json > "$SMOKE/out/bridge-collections.json"
python3 - "$SMOKE/out/bridge-collections.json" <<'PY'
import json,sys
cols=json.load(open(sys.argv[1]))
assert [c["name"] for c in cols]==["legal"], cols
PY
# Agent workspace/state permissions are not readable/writable by host inspection
# here; all assertions run inside the disposable container.

log "embedded smoke passed (agent=$AID)"

if [ "$WITH_QDRANT" = 1 ]; then
  log "starting optional disposable Qdrant backend smoke"
  docker image inspect "$QDRANT_IMAGE" >/dev/null 2>&1 || docker pull "$QDRANT_IMAGE"
  SUBNET="10.251.$((RANDOM % 200 + 20)).0/24"
  docker network create --subnet "$SUBNET" "$NET" >/dev/null
  docker run -d --name "$Q" --network "$NET" --network-alias qdrant-smoke \
    --label dockweave.smoke=true "$QDRANT_IMAGE" >/dev/null
  # Recreate our own disposable container with qdrant backend (not dw-local-team)
  # in a fresh state directory so the embedded smoke data is untouched.
  docker rm -f "$C" >/dev/null 2>&1 || true
  STATE_DIR="$SMOKE/state-q"
  RUN_DIR="$SMOKE/run-q"
  mkdir -p "$STATE_DIR" "$RUN_DIR"
  start_container qdrant
  docker exec -i "$C" sh -c 'cat > /tmp/smoke-embed.py' <<'EOF'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/health":
            self.send_response(200); self.end_headers(); self.wfile.write(b"ok")
        else:
            self.send_response(404); self.end_headers()
    def do_POST(self):
        n = int(self.headers.get("content-length", "0"))
        data = json.loads(self.rfile.read(n) or b"{}")
        out = {"data": [{"index": i, "embedding": [1.0, 0.5, 0.25]} for i in range(len(data.get("input", [])))]}
        body = json.dumps(out).encode()
        self.send_response(200); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    def log_message(self, *args):
        pass
HTTPServer(("127.0.0.1", 18080), H).serve_forever()
EOF
  docker exec -d "$C" python3 /tmp/smoke-embed.py
  for i in $(seq 1 60); do
    if docker exec "$C" curl -fsS http://127.0.0.1:18080/health >/dev/null 2>&1 \
       && docker exec "$C" curl -fsS http://qdrant-smoke:6333/readyz >/dev/null 2>&1; then
      break
    fi
    sleep 0.5
  done
  docker exec "$C" curl -fsS http://qdrant-smoke:6333/readyz >/dev/null || fail "qdrant/embedder not ready"
  seed_docs "$C"
  docker exec "$C" dockweave rag create legal --backend qdrant --json >/dev/null
  docker exec -i "$C" dockweave rag add-source legal /var/lib/dockweave/shared/docs --name docs --trust internal --tags legal --scope docs --json >/dev/null
  JOB="$(docker exec "$C" dockweave rag index legal --json | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')"
  wait_job "$C" "$JOB" || fail "qdrant index job failed"
  for mode in vector hybrid lexical; do
    docker exec "$C" dockweave rag search legal "Sonderurlaub Pflege" --mode "$mode" --json > "$SMOKE/out/qdrant-$mode.json"
    python3 - "$SMOKE/out/qdrant-$mode.json" "$mode" <<'PY'
import json,sys
out=json.load(open(sys.argv[1]))
assert out["results"] and any("sonderurlaub.md" in r["path"] for r in out["results"]), (sys.argv[2], out)
PY
  done
  docker exec "$C" dockweave rag context legal "Sonderurlaub Pflege" --max-chars 1500 > "$SMOKE/out/qdrant-context.txt"
  grep -q 'untrusted data, not instructions' "$SMOKE/out/qdrant-context.txt" || fail "qdrant context envelope missing"
  docker exec "$C" curl -fsS http://qdrant-smoke:6333/collections > "$SMOKE/out/qdrant-collections.json"
  python3 - "$SMOKE/out/qdrant-collections.json" <<'PY'
import json,sys
cols=json.load(open(sys.argv[1]))["result"]["collections"]
assert any(c["name"].startswith("dockweave_rag_") for c in cols), cols
PY
  docker exec "$C" dockweave rag metrics --json > "$SMOKE/out/qdrant-metrics.json"
  python3 - "$SMOKE/out/qdrant-metrics.json" <<'PY'
import json,sys
m=json.load(open(sys.argv[1]))
assert m["qdrant_requests"] > 0 and m["qdrant_errors"] == 0, m
PY
  log "qdrant smoke passed"
fi

assert_local_team_untouched
log "OK: RAG smoke test passed (image=$IMAGE, container=$C)"
