#!/bin/sh
# dockweave-run — paperclip process-adapter entrypoint for DockWeave.
#
# Default mode (MODEL): the task is sent to the DockWeave OpenAI-compatible
# endpoint over the daemon's unix socket. The endpoint drives the live agent
# (native backend where available, TUI otherwise), so paperclip tasks are
# visible in the agent's TUI and return clean structured text.
#
# Orchestration mode (args: ["developer","orchestrate"]): the agent is the
# Lead/CEO. It returns a JSON work breakdown; this wrapper creates child
# issues, assigns them to the role agents, wakes them, and leaves the parent
# in_progress. That is the delegation step Paperclip expects from a CEO agent.
#
# Legacy mode (container starting with "dockweave-"): the old `docker exec`
# one-shot path is kept for backwards compatibility.
#
# Adapter config:
#   command: /path/to/dockweave-run.sh
#   args:    ["demo-opencode"]                     # normal worker
#   or args: ["developer", "orchestrate"]          # Lead/CEO
#   or args: ["dockweave-<cid>", "opencode", "/memory/.local/bin/opencode"]
#
# Configuration comes from the environment, optionally preloaded from
# ${DOCKWEAVE_PAPERCLIP_ENV:-~/.config/dockweave/paperclip.env} (KEY=VALUE
# lines). There are no user- or project-specific defaults; see README.md for
# every variable.
#
# Pipeline (ADR 0002): before a model turn the wrapper asks the daemon
# whether this agent may take pipeline work (fail-closed); a blocked agent is
# reported on the issue and no turn is spent. After a DONE the gates run with
# this agent as upstream and released downstream agents are woken (or a
# rework issue is opened).
set -u

ENV_FILE="${DOCKWEAVE_PAPERCLIP_ENV:-$HOME/.config/dockweave/paperclip.env}"
if [ -f "$ENV_FILE" ]; then
  # Team-specific values set by the process adapter (adapterConfig.env, e.g. a
  # team created from a template) win over the installation-wide file.
  _dw_keep=""
  for _dw_k in DOCKWEAVE_PAPERCLIP_ROLES DOCKWEAVE_PAPERCLIP_AGENT_MAP DOCKWEAVE_HOST_WORKSPACE DOCKWEAVE_PAPERCLIP_WORKSPACE DOCKWEAVE_PAPERCLIP_TEAM DOCKWEAVE_TIMEOUT; do
    if eval "[ -n \"\${$_dw_k+x}\" ]"; then
      eval "_dw_save_$_dw_k=\${$_dw_k}"
      _dw_keep="$_dw_keep $_dw_k"
    fi
  done
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  for _dw_k in $_dw_keep; do
    eval "$_dw_k=\${_dw_save_$_dw_k}"
    export "$_dw_k"
  done
fi

MODEL_OR_CONTAINER="${1:-${DOCKWEAVE_MODEL:-demo-opencode}}"
MODE="${2:-}"
HARNESS_BIN="${3:-/memory/.local/bin/codex}"
API_URL="${PAPERCLIP_API_URL:-http://127.0.0.1:3100}"
API_KEY="${PAPERCLIP_API_KEY:-}"
SOCKET="${DOCKWEAVE_SOCKET:-/run/dockweave/dockweaved.sock}"
TIMEOUT="${PAPERCLIP_PROCESS_TIMEOUT:-${DOCKWEAVE_TIMEOUT:-240}}"
if [ "$MODE" = "orchestrate" ] && [ -z "${PAPERCLIP_PROCESS_TIMEOUT:-}" ] && [ -z "${DOCKWEAVE_TIMEOUT:-}" ]; then
  TIMEOUT=540
fi
ROLES_FILE="${DOCKWEAVE_PAPERCLIP_ROLES:-$HOME/.config/dockweave/paperclip-roles.json}"
# Container-side path of the shared workspace (used in the Lead prompt).
WORKSPACE="${DOCKWEAVE_PAPERCLIP_WORKSPACE:-/workspace}"
# Host path of the project workspace for gates; required for the DONE gate.
HOST_WORKSPACE="${DOCKWEAVE_HOST_WORKSPACE:-}"
# Absolute CLI path: the process adapter's PATH is not the login shell PATH.
PAPERCLIPAI="${PAPERCLIPAI_BIN:-$(command -v paperclipai 2>/dev/null || true)}"
if [ -z "$PAPERCLIPAI" ]; then
  echo "[dockweave-run] paperclipai CLI not found: set PAPERCLIPAI_BIN" >&2
fi
export PAPERCLIPAI_BIN="$PAPERCLIPAI"
DW_CLI="${DOCKWEAVE_CLI:-$(command -v dockweave 2>/dev/null || true)}"
[ -n "$DW_CLI" ] && export DOCKWEAVE_CLI="$DW_CLI"
HDIR="${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-$(dirname "$0")}"

# Daemon dispatcher (ADR 0003 D-4): with DOCKWEAVE_DISPATCH=daemon (and
# TICKET_PROVIDER=paperclip in dockweaved.conf) the whole worker loop – also
# the Lead mode for agents in TICKET_LEADS – runs in dockweaved; this script
# only triggers one heartbeat. The legacy docker-exec path keeps the script.
if [ "${DOCKWEAVE_DISPATCH:-}" = "daemon" ]; then
  case "$MODEL_OR_CONTAINER" in
    dockweave-*) ;;
    *)
      if [ -z "$DW_CLI" ]; then
        echo "[dockweave-run] DOCKWEAVE_DISPATCH=daemon needs the dockweave CLI (DOCKWEAVE_CLI)" >&2
        exit 1
      fi
      "$DW_CLI" ticket run "$MODEL_OR_CONTAINER"
      RC=$?
      # 3 = pipeline blocked: handled and reported on the ticket by the daemon.
      [ "$RC" -eq 3 ] && exit 0
      exit "$RC"
      ;;
  esac
fi

# 1. Fetch the assigned task (first inbox item via the heartbeat inbox).
TASK=""
ISSUE_ID=""
if [ -n "$API_KEY" ]; then
  INBOX=$(curl -s --max-time 15 -H "Authorization: Bearer $API_KEY" \
    "$API_URL/api/agents/me/inbox-lite" 2>/dev/null || true)
  TASK=$(printf '%s' "$INBOX" | python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
except Exception:
    sys.exit(0)
items = d.get("items") if isinstance(d, dict) else d
if not items:
    sys.exit(0)
it = items[0]
ident = it.get("identifier") or ""
title = it.get("title") or ""
desc = it.get("description") or ""
if not desc and it.get("summary"):
    desc = it.get("summary") or ""
head = (ident + ": " + title) if ident else title
print(head + ("\n\n" + desc if desc else ""))
' 2>/dev/null)
  ISSUE_ID=$(printf '%s' "$INBOX" | python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
except Exception:
    sys.exit(0)
items = d.get("items") if isinstance(d, dict) else d
if items:
    print(items[0].get("id") or "")
' 2>/dev/null)
fi
# Paperclip review stages (issue executionPolicy): an issue whose pending
# review stage is assigned to this agent comes first. Paperclip's inbox-lite
# does not list in_review issues, so the helper asks for them explicitly
# (also blocked ones: a run that ended without a decision leaves them blocked).
REVIEW_MODE=""
if [ -n "$API_KEY" ] && [ "$MODE" != "orchestrate" ] && [ "${DOCKWEAVE_REVIEW_STAGES:-1}" != 0 ]; then
  RS_LINE=$(PAPERCLIPAI_BIN="$PAPERCLIPAI" python3 "$HDIR/review-stage.py" find 2>/dev/null || true)
  case "$RS_LINE" in
    REVIEW*)
      REVIEW_MODE=1
      ISSUE_ID=$(printf '%s' "$RS_LINE" | cut -f2)
      TASK=$(PAPERCLIPAI_BIN="$PAPERCLIPAI" python3 "$HDIR/review-stage.py" brief "$ISSUE_ID" 2>/dev/null || true)
      [ -n "$TASK" ] || TASK="Review-Auftrag: $(printf '%s' "$RS_LINE" | cut -f3-5)"
      echo "[dockweave-run] review stage: $(printf '%s' "$RS_LINE" | cut -f3,4)" >&2
      ;;
    ERR*) echo "[dockweave-run] review stage lookup: $RS_LINE" >&2 ;;
  esac
fi

if [ -z "$TASK" ]; then
  if [ -n "${DOCKWEAVE_DEFAULT_TASK:-}" ]; then
    TASK="$DOCKWEAVE_DEFAULT_TASK"
  else
    echo "[dockweave-run] no assigned task; heartbeat no-op" >&2
    exit 0
  fi
fi

# Issue title (first line without the identifier): selects issue-scoped gates
# (gates[].issues.title) in the gate runner and in the acceptance text below.
ISSUE_TITLE=$(printf '%s' "$TASK" | head -n 1 | sed 's/^Review-Auftrag ([a-z]*-Stufe) fuer //; s/^[A-Z][A-Z0-9]*-[0-9][0-9]*: //')
export DOCKWEAVE_ISSUE_TITLE="$ISSUE_TITLE"

echo "[dockweave-run] task: $TASK" >&2

# First touch: a workspace that requires review gets Paperclip's review stage
# on the issue (only when it has no execution policy; Paperclip's own wins).
if [ -z "$REVIEW_MODE" ] && [ "$MODE" != "orchestrate" ] && [ -n "$ISSUE_ID" ] && [ -n "$HOST_WORKSPACE" ] \
  && [ -n "$API_KEY" ] && [ "${DOCKWEAVE_REVIEW_STAGES:-1}" != 0 ]; then
  RS_ENSURE=$(PAPERCLIPAI_BIN="$PAPERCLIPAI" DOCKWEAVE_PAPERCLIP_ROLES="$ROLES_FILE" \
    python3 "$HDIR/review-stage.py" ensure "$ISSUE_ID" "$HOST_WORKSPACE" 2>/dev/null || true)
  case "$RS_ENSURE" in OK*|ERR*) echo "[dockweave-run] review stage: $RS_ENSURE" >&2 ;; esac
fi

# Execution-time dependency gate: Paperclip wakes assignees on creation, so an
# issue with open blockers must not consume a model turn.
if [ "$MODE" != "orchestrate" ] && [ -n "$ISSUE_ID" ]; then
  if ! python3 "$HDIR/blocked-check.py" "$ISSUE_ID"; then
    echo "[dockweave-run] blockers open (or blocker check failed); issue queued again" >&2
    exit 0
  fi
fi

# Pipeline admission (ADR 0002): a downstream agent only works while every
# incoming gate passed on the current workspace. Unreachable daemon or an
# invalid answer = blocked. The daemon enforces the same rule at the endpoint.
case "$MODEL_OR_CONTAINER" in
  dockweave-*) ;; # legacy docker exec path: not a DockWeave agent name
  *)
    if ! python3 "$HDIR/pipeline.py" precheck "$MODEL_OR_CONTAINER" --issue "$ISSUE_ID" >&2; then
      echo "[dockweave-run] pipeline blocked for $MODEL_OR_CONTAINER; no model turn" >&2
      exit 0
    fi
    ;;
esac

# pre_run gates run before the agent; a failing pre_run gate prevents the
# run (fail-closed). Skipped when no pre_run gate is configured.
if [ "$MODE" != "orchestrate" ] && [ -n "$HOST_WORKSPACE" ]; then
  case "$MODEL_OR_CONTAINER" in
    dockweave-*) ;;
    *)
      PRE_JSON=$(DOCKWEAVE_ISSUE_ID="$ISSUE_ID" python3 "$HDIR/gates.py" run "$HOST_WORKSPACE" --phase pre_run 2>/dev/null || true)
      PRE_OK=$(printf '%s' "$PRE_JSON" | python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
    print("yes" if d.get("ok") else "no")
except Exception:
    print("no")' 2>/dev/null)
      if [ "$PRE_OK" != "yes" ]; then
        echo "[dockweave-run] pre_run gate failed; agent not started" >&2
        if [ -n "$ISSUE_ID" ] && [ -n "$PAPERCLIPAI" ]; then
          "$PAPERCLIPAI" issue update "$ISSUE_ID" --status todo \
            --comment "pre_run-Gate fehlgeschlagen; der Agent wurde nicht gestartet.

$(printf '%s' "$PRE_JSON" | cut -c1-1500)" --json >/dev/null 2>&1 || true
        fi
        exit 0
      fi
      ;;
  esac
fi

case "$MODEL_OR_CONTAINER" in
  dockweave-*)
    # Legacy one-shot docker exec path. It bypasses the daemon entirely: no
    # pipeline admission, no gates, no endpoint enforcement, no routing.
    echo "[dockweave-run] WARNING: legacy target $MODEL_OR_CONTAINER uses docker exec and is NOT pipeline-protected (no admission, no gates). Migrate: use the agent id '${MODEL_OR_CONTAINER#dockweave-}' or its name as first argument." >&2
    case "$MODE" in
      codex)
        printf '%s' "$TASK" | docker exec -i "$MODEL_OR_CONTAINER" "$HARNESS_BIN" exec \
          --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox
        ;;
      opencode)
        printf '%s' "$TASK" | docker exec -i "$MODEL_OR_CONTAINER" "$HARNESS_BIN" run
        ;;
      *)
        printf '%s' "$TASK" | docker exec -i "$MODEL_OR_CONTAINER" \
          sh -c 'read p; echo "harness@$(hostname) processed: $p"'
        ;;
    esac
    exit $?
    ;;
esac

# Guard: a Lead issue that already has children only settles its gates.
if [ "$MODE" = "orchestrate" ] && [ -n "$ISSUE_ID" ]; then
  HELPER_DIR_EARLY="${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-$(dirname "$0")}"
  HAS_KIDS=$(python3 -c 'import json,subprocess,sys
parent, company = sys.argv[1], sys.argv[2]
p = subprocess.run([sys.argv[3], "issue", "list", "-C", company, "--json"], capture_output=True, text=True)
try:
    items = json.loads(p.stdout)
except Exception:
    items = []
if isinstance(items, dict):
    items = items.get("issues") or items.get("data") or []
print(sum(1 for i in items if i.get("parentId") == parent and (i.get("status") or "") != "cancelled"))' "$ISSUE_ID" "${PAPERCLIP_COMPANY_ID:-}" "$PAPERCLIPAI" 2>/dev/null)
  if [ "${HAS_KIDS:-0}" != "0" ]; then
    echo "[dockweave-run] parent already delegated (${HAS_KIDS} children); settling gates only" >&2
    python3 "$HELPER_DIR_EARLY/parent-close.py" "$ISSUE_ID" "$HOST_WORKSPACE" 2>/dev/null || true
    exit 0
  fi
fi

PROMPT="$TASK"
if [ "$MODE" = "orchestrate" ]; then
  PROMPT=$(python3 - "$TASK" "$WORKSPACE" "$ROLES_FILE" "${DOCKWEAVE_PAPERCLIP_TEAM:-DockWeave-Engineering}" <<'EOF'
import json, sys
task, ws, roles_file, team = sys.argv[1:5]
# the roles come from the team's roles file (role -> Paperclip agent id);
# meta entries starting with "_" describe coordination/review rules.
try:
    data = json.load(open(roles_file))
except Exception:
    data = {}
if not isinstance(data, dict):
    data = {}
roles = [r for r, v in data.items() if isinstance(r, str) and isinstance(v, str) and v.strip() and not r.startswith("_")]
if not roles:
    roles = ["backend", "frontend", "reviewer", "platform"]
listed = ", ".join(roles[:-1]) + " und " + roles[-1] if len(roles) > 1 else roles[0]
info = data.get("_role_info") if isinstance(data.get("_role_info"), dict) else {}
role_lines = []
for r in roles:
    desc = info.get(r) if isinstance(info.get(r), str) else ""
    role_lines.append("- `%s`%s" % (r, (": " + desc) if desc else ""))
try:
    max_coord = int(data.get("_max_coordination_rounds", 2))
except Exception:
    max_coord = 2
try:
    max_review = int(data.get("_max_review_rounds", 2))
except Exception:
    max_review = 2
dev_roles = [r for r in roles if "developer" in r or r.startswith("dev")]
rev_roles = [r for r in roles if "reviewer" in r or r == "qa"]
print(task + """

Du bist der Lead/CEO des """ + team + """-Teams.
Rollen:
""" + "\n".join(role_lines) + """

Gemeinsames Arbeitsverzeichnis: """ + ws + """

Verbindliche Team-Regeln (Dual-Model, begrenzte Runden):
- Zerlege das Goal in kleine, klar abgegrenzte Child-Issues (title, description, role, depends_on).
- Zwei Entwickler arbeiten PARALLEL: verteile unabhaengige Tickets auf """ + (", ".join(dev_roles) or "die Entwicklerrollen") + """. Setze depends_on nur fuer echte Abhaengigkeiten; unabhaengige Tickets ohne depends_on, damit beide Entwickler gleichzeitig arbeiten. Vermeide parallele Schreibzugriffe auf dieselben Dateien/Module und nenne im Ticket den Dateibereich und Pruefweg.
- Cross-Review: Jedes Entwickler-Ticket wird vom Reviewer des anderen Modells geprueft (DeepSeek-Entwickler -> lokaler Qwen-Reviewer; lokaler Qwen-Entwickler -> DeepSeek-Reviewer). Reviewer-Rollen """ + (", ".join(rev_roles) or "reviewer") + """ nur fuer Review-Aufgaben vergeben oder die automatische Review-Stufe nutzen.
- Absprache ist auf maximal """ + str(max_coord) + """ Abstimmungsrunden zwischen Lead und Entwicklern begrenzt; danach entscheidest du oder eskalierst an den Menschen.
- Review/Rework ist auf maximal """ + str(max_review) + """ Runden pro Issue begrenzt; danach uebernimmst du als Lead oder eskalierst an den Menschen. Keine endlosen Kommentar-Schleifen.
- Aufgaben kommen als Paperclip-Issues; Entwickler duerfen nur im zugewiesenen Dateibereich schreiben, Tests nicht aufweichen, keine Pushes/Merges/Loeschungen.

Antworte NUR mit einem JSON-Objekt in einem ```json-Block:
""" + '{"tasks":[{"title":"...","description":"...","role":' + json.dumps(roles[1] if len(roles) > 1 else roles[0]) + ',"depends_on":[]}]}' + """
Jede Aufgabe braucht title, description und role (role muss einer der Rollen-Schluessel oben sein). Keine Prosa ausserhalb des JSON-Blocks.
""")
EOF
)
fi

# Acceptance text generated from the gate config (single source of truth):
# the agent sees exactly the checks that will decide its STATUS: DONE.
if [ "$MODE" != "orchestrate" ] && [ -z "$REVIEW_MODE" ] && [ -n "$HOST_WORKSPACE" ]; then
  ACCEPT=$(python3 "${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-$(dirname "$0")}/gates.py" describe "$HOST_WORKSPACE" 2>/dev/null || true)
  if [ -n "$ACCEPT" ]; then
    PROMPT="$PROMPT

$ACCEPT"
  fi
fi

if [ "$MODE" != "orchestrate" ] && [ -z "$REVIEW_MODE" ]; then
  PROMPT="$PROMPT

Abschluss-Protokoll: Pruefe deine Arbeit (Build/Tests, falls vorhanden), lege dein
Ergebnis als Datei im Projekt ab (z. B. artifacts/aufgabe.md oder results/aufgabe.md),
damit die anderen Rollen es lesen koennen. Ist das Projektverzeichnis read-only, lege
keine Datei an (das ist kein BLOCKED-Grund) und liefere den vollstaendigen Bericht als
Antwort. Beende deine Antwort mit genau einer Statuszeile:
  STATUS: DONE        - Aufgabe vollstaendig umgesetzt und geprueft
  STATUS: BLOCKED     - du brauchst eine Entscheidung oder fehlende Rechte
  STATUS: IN_PROGRESS - Teilarbeit erledigt, Rest offen
Ohne diese Zeile gilt die Aufgabe als IN_PROGRESS."
  IS_REVIEWER=$(python3 - "$ROLES_FILE" "${PAPERCLIP_AGENT_ID:-}" <<'PY'
import json, sys
roles = {}
try:
    data = json.load(open(sys.argv[1]))
    if isinstance(data, dict):
        roles = data
except Exception:
    roles = {}
me = sys.argv[2]
ids = []
for key, value in roles.items():
    if not isinstance(key, str) or not isinstance(value, str) or not value:
        continue
    if key in ("_reviewer", "reviewer", "qa") or key.startswith("reviewer"):
        ids.append(value)
print("yes" if me and me in set(ids) else "")
PY
)
  if [ "${IS_REVIEWER:-}" = "yes" ]; then
    MAX_REVIEW_ROUNDS=$(python3 - "$ROLES_FILE" <<'PY'
import json, os, sys
try:
    data = json.load(open(sys.argv[1]))
    n = int(data.get("_max_review_rounds", 2)) if isinstance(data, dict) else 2
except Exception:
    n = 2
print(os.environ.get("DOCKWEAVE_MAX_REVIEW_ROUNDS") or max(1, n))
PY
)
    PROMPT="$PROMPT

Review-Vertrag: Du bist ein komplementaerer Reviewer (anderes Modell als der Entwickler).
Pruefe die Arbeit der anderen Rollen. Lies deren Berichte aus dem
Issue-Text, den Dateien im Projekt (z. B. artifacts/, results/, docs/) oder
Paperclip-Kommentaren - wenn keine Berichte vorliegen, ist das ein FAIL mit klarer Begruendung.
Ergaenze den anderen Reviewer um deine Staerken (lokales Qwen: gruendlich, Tests/Gates/Langtext/Edge-Cases;
DeepSeek: schnell, Architektur/Vertraege/Konsistenz) statt nur zu wiederholen.
Begrenzte Runden: maximal ${MAX_REVIEW_ROUNDS} Review-Runden pro Issue; danach eskaliert das System an den Lead.
Beende deine Antwort zusaetzlich mit:
  VERDICT: PASS   - freigegeben
  VERDICT: FAIL   - nicht freigegeben
  REASON: <ein Satz Begruendung>
Bei FAIL wird automatisch ein Rework-Issue beim Autor angelegt (begrenzt auf ${MAX_REVIEW_ROUNDS} Runden)."
  fi
fi

# 2. Send the task through the DockWeave endpoint (unix socket, no token).
BODY=$(python3 -c 'import json,sys; print(json.dumps({
  "model": sys.argv[1],
  "messages": [{"role": "user", "content": sys.argv[2]}]
}))' "$MODEL_OR_CONTAINER" "$PROMPT") || exit 1

# the daemon gives up a little before curl does, so the answer still arrives
AGENT_TIMEOUT=$((TIMEOUT > 30 ? TIMEOUT - 10 : TIMEOUT))
RESP=$(curl -sS --max-time "$TIMEOUT" --unix-socket "$SOCKET" \
  -X POST http://localhost/v1/chat/completions \
  -H 'Content-Type: application/json' -H "X-DockWeave-Issue: $ISSUE_ID" \
  -H "X-DockWeave-Timeout: $AGENT_TIMEOUT" -d "$BODY" 2>&1)
STATUS=$?
if [ "$STATUS" != 0 ]; then
  echo "[dockweave-run] endpoint request failed (curl $STATUS): $RESP" >&2
  exit 1
fi
# The daemon enforces the pipeline even if the precheck was skipped or raced.
printf '%s' "$RESP" | python3 "$HDIR/pipeline.py" handle-409 "$MODEL_OR_CONTAINER" --issue "$ISSUE_ID" >&2
if [ $? -eq 3 ]; then
  echo "[dockweave-run] endpoint refused: pipeline_blocked" >&2
  exit 0
fi

CONTENT=$(printf '%s' "$RESP" | python3 -c 'import json,sys
raw = sys.stdin.read()
try:
    d = json.loads(raw)
    print(d["choices"][0]["message"]["content"])
except Exception as e:
    print("[dockweave-run] invalid endpoint response: %s" % e, file=sys.stderr)
    print(raw[:500], file=sys.stderr)
    sys.exit(1)
') || exit 1
printf '%s\n' "$CONTENT"

HELPER_DIR="${DOCKWEAVE_PAPERCLIP_HELPER_DIR:-$(dirname "$0")}"
export PAPERCLIPAI_BIN="$PAPERCLIPAI"

# Review stage: the verdict becomes Paperclip's stage decision (PASS approves,
# FAIL requests changes and returns the issue to its executor). No verdict is
# a FAIL (fail-closed): an undecided stage would leave the issue stranded.
if [ -n "$REVIEW_MODE" ] && [ -n "$ISSUE_ID" ]; then
  VERDICT=$(printf '%s' "$CONTENT" | python3 -c 'import re,sys
m = re.findall(r"VERDICT:\s*(PASS|FAIL)", sys.stdin.read().upper())
print(m[-1] if m else "")' 2>/dev/null)
  REASON=$(printf '%s' "$CONTENT" | python3 -c 'import re,sys
m = re.findall(r"REASON:\s*(.+)", sys.stdin.read())
print(m[-1].strip()[:500] if m else "")' 2>/dev/null)
  NOTE=""
  if [ -z "$VERDICT" ]; then
    VERDICT=FAIL
    NOTE="(kein VERDICT in der Antwort: als FAIL gewertet)"
  fi
  DECISION=$(python3 "$HELPER_DIR/review-stage.py" decide "$ISSUE_ID" "$VERDICT" \
    "$(printf 'VERDICT: %s\nREASON: %s %s\n\n%s' "$VERDICT" "$REASON" "$NOTE" "$CONTENT")" 2>/dev/null || true)
  echo "[dockweave-run] review decision: $DECISION" >&2
  # DockWeave-side audit record of the verdict (idempotent).
  DWCLI="${DOCKWEAVE_CLI:-$(command -v dockweave 2>/dev/null || true)}"
  if [ -n "$DWCLI" ]; then
    "$DWCLI" gate review "$ISSUE_ID" --verdict "$VERDICT" --note "paperclip review stage: $REASON" \
      --assignee "${PAPERCLIP_AGENT_ID:-$MODEL_OR_CONTAINER}" --json >/dev/null 2>&1 || true
  fi
  exit 0
fi

if [ "$MODE" = "orchestrate" ] && [ -n "$ISSUE_ID" ] && [ -f "$ROLES_FILE" ]; then
  # A woken Lead may just be confirming an accepted gate: close and stop.
  PRE=$(python3 "$HELPER_DIR/parent-close.py" "$ISSUE_ID" "$HOST_WORKSPACE" 2>/dev/null || true)
  if printf '%s' "$PRE" | grep -q '^PARENT'; then
    echo "[dockweave-run] $PRE" >&2
    exit 0
  fi

  # Extract the JSON work breakdown from the answer and create child issues.
  PLAN=$(printf '%s' "$CONTENT" | python3 "$HELPER_DIR/plan-extract.py" 2>/dev/null || true)
  if [ -n "$PLAN" ]; then
    ISSUE_JSON=$("$PAPERCLIPAI" issue get "$ISSUE_ID" --json 2>/dev/null || true)
    META=$(printf '%s' "$ISSUE_JSON" | python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
except Exception:
    print("\t\t"); sys.exit(0)
print("%s\t%s\t%s" % (d.get("companyId") or "", d.get("goalId") or "", d.get("projectId") or ""))' 2>/dev/null)
    COMPANY=$(printf '%s' "$META" | cut -f1)
    GOAL=$(printf '%s' "$META" | cut -f2)
    PROJECT=$(printf '%s' "$META" | cut -f3)
    [ -n "$COMPANY" ] || COMPANY="${PAPERCLIP_COMPANY_ID:-}"

    CHILDREN=$(printf '%s' "$PLAN" | python3 "$HELPER_DIR/plan-delegate.py" \
      "$ROLES_FILE" "$COMPANY" "$ISSUE_ID" "$GOAL" "$PROJECT" "$WORKSPACE" 2>/dev/null || true)

    if printf '%s' "$CHILDREN" | grep -q '^CHILD'; then
      SUMMARY=$(printf 'Lead-Plan erstellt. Child-Issues:\n%s\n\n%s' "$CHILDREN" "$CONTENT")
      "$PAPERCLIPAI" issue update "$ISSUE_ID" --status in_progress --comment "$SUMMARY" --json >/dev/null 2>&1 || true
      echo "[dockweave-run] delegated child issues:" >&2
      printf '%s\n' "$CHILDREN" >&2
      python3 "$HELPER_DIR/wake-ready.py" "$COMPANY" "$ISSUE_ID" 2>/dev/null || true
      exit 0
    fi
    echo "[dockweave-run] plan found but no child issue could be created" >&2
    printf '%s\n' "$CHILDREN" >&2
    DELEGATE_FAILED=1
  else
    echo "[dockweave-run] no JSON plan in the Lead answer" >&2
  fi
  python3 "$HELPER_DIR/parent-close.py" "$ISSUE_ID" "$HOST_WORKSPACE" 2>/dev/null || true
fi

# Record the answer AND change the source state. Paperclip marks an issue
# blocked ("recovery needed") when a successful run leaves the source state
# unchanged, so the update is part of a successful run.
if [ -n "$ISSUE_ID" ] && [ -x "$PAPERCLIPAI" ]; then
  STATUS="${DOCKWEAVE_PAPERCLIP_STATUS:-}"
  if [ "${DELEGATE_FAILED:-0}" = "1" ]; then
    # A lead that produced a plan but whose child issues could not be created
    # must not close as done; keep it in_progress so a human can inspect and
    # retry (paperclip rejects 'blocked' without an unresolved blocker).
    STATUS=in_progress
  fi
  if [ -z "$STATUS" ]; then
    STATUS=$(printf '%s' "$CONTENT" | python3 -c 'import re,sys
raw = sys.stdin.read().upper()
hits = re.findall(r"STATUS:\s*(DONE|BLOCKED|IN_PROGRESS|IN PROGRESS)", raw)
mapping = {"DONE": "done", "BLOCKED": "blocked",
           "IN_PROGRESS": "in_progress", "IN PROGRESS": "in_progress"}
print(mapping.get(hits[-1], "in_progress") if hits else "in_progress")' 2>/dev/null)
    [ -n "$STATUS" ] || STATUS=in_progress
  fi

  VERDICT=$(printf '%s' "$CONTENT" | python3 -c 'import re,sys
m = re.findall(r"VERDICT:\s*(PASS|FAIL)", sys.stdin.read().upper())
print(m[-1] if m else "")' 2>/dev/null)

  NOTE=""

  # Deterministic gate: a self-reported DONE only counts if the project gate passes.
  if [ "$MODE" != "orchestrate" ] && [ "$STATUS" = "done" ]; then
    if [ -z "$HOST_WORKSPACE" ]; then
      GATE_JSON='{"ok":false,"results":[{"id":"config","ok":false,"output":"DOCKWEAVE_HOST_WORKSPACE is not set; the DONE gate cannot run"}]}'
    else
      GATE_JSON=$(DOCKWEAVE_ISSUE_ID="$ISSUE_ID" DOCKWEAVE_UPSTREAM_AGENT="$MODEL_OR_CONTAINER" \
        python3 "$HELPER_DIR/gates.py" run "$HOST_WORKSPACE" --phase after_run,post_run 2>/dev/null || true)
    fi
    GATE_OK=$(printf '%s' "$GATE_JSON" | python3 -c 'import json,sys
try:
    print("yes" if json.load(sys.stdin).get("ok") else "no")
except Exception:
    print("unknown")' 2>/dev/null)
    # Route the pipeline after the gate run: wake released downstream agents,
    # open a rework issue for `rework`, report `deny` (ADR 0002, D-2).
    if [ -n "$HOST_WORKSPACE" ]; then
      ROUTE_STATUS=0
      ROUTE=$(printf '%s' "$GATE_JSON" | python3 "$HELPER_DIR/pipeline.py" route \
        --upstream "$MODEL_OR_CONTAINER" --issue "$ISSUE_ID" --run-json -) || ROUTE_STATUS=$?
      if [ -n "$ROUTE" ] && ! printf '%s' "$ROUTE" | grep -q '^NONE'; then
        echo "[dockweave-run] pipeline routing: $ROUTE" >&2
        NOTE="$NOTE

Pipeline:
$ROUTE"
      fi
      # A routing failure must not discard the gate verdict of THIS issue:
      # reopening it would only make the upstream agent run again. The
      # failure is reported in the issue together with the retry command;
      # wake and rework creation are idempotent, so a retry is safe.
      if [ "$ROUTE_STATUS" -ne 0 ]; then
        echo "[dockweave-run] pipeline routing incomplete (exit $ROUTE_STATUS)" >&2
        NOTE="$NOTE

Pipeline-Routing unvollstaendig (exit $ROUTE_STATUS). Folge-Agenten wurden ggf. nicht geweckt.
Wiederholen: python3 $HELPER_DIR/pipeline.py route --upstream $MODEL_OR_CONTAINER --issue $ISSUE_ID"
      fi
    fi
    # Anything but a confirmed pass (including an unreadable runner answer)
    # keeps the issue open (fail-closed).
    if [ "$GATE_OK" != "yes" ]; then
      STATUS=in_progress
      NOTE=$(printf '%s' "$GATE_JSON" | python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
except Exception:
    print(""); sys.exit(0)
lines = ["", "Gate fehlgeschlagen - STATUS: DONE wird nicht akzeptiert."]
for r in d.get("results", []):
    if r.get("ok"):
        continue
    lines.append("")
    lines.append("### Gate %s (exit %s)" % (r.get("id"), r.get("exit")))
    lines.append("```")
    lines.append(r.get("output") or "")
    lines.append("```")
print("\n".join(lines))' 2>/dev/null)
      echo "[dockweave-run] gate failed -> in_progress" >&2
    fi
  fi

  # Reviewer verdict drives the review gate and rework.
  if [ "$VERDICT" = "FAIL" ]; then
    STATUS=in_progress
    REASON=$(printf '%s' "$CONTENT" | python3 -c 'import re,sys
raw = sys.stdin.read()
m = re.search(r"REASON:\s*(.+)", raw, re.I)
print(m.group(1).strip() if m else "Review FAIL")' 2>/dev/null)
    REWORK=$(python3 "$HELPER_DIR/paperclip-gate.py" rework "$ISSUE_ID" "$REASON" 2>/dev/null || true)
    echo "[dockweave-run] review FAIL: $REWORK" >&2
    # Mirror the verdict into DockWeave (idempotent, audited evidence).
    if [ -n "$DW_CLI" ] && [ -x "$DW_CLI" ]; then
      "$DW_CLI" gate review "$ISSUE_ID" --verdict FAIL --note "$REASON" --json >/dev/null 2>&1 || true
    fi
    NOTE="$NOTE\n\nRework: $REWORK"
  fi

  COMMENT="$CONTENT"
  [ -n "$NOTE" ] && COMMENT="$CONTENT$NOTE"
  if [ -z "$(printf '%s' "$COMMENT" | tr -d '[:space:]')" ]; then
    COMMENT="(keine Textantwort vom Agenten)"
    [ "$STATUS" = "done" ] && STATUS=in_progress
  fi

  if ! UPD_OUT=$("$PAPERCLIPAI" issue update "$ISSUE_ID" --status "$STATUS" --comment "$COMMENT" --json 2>&1); then
    echo "[dockweave-run] could not update paperclip issue $ISSUE_ID: $(printf '%s' "$UPD_OUT" | tr '\n' ' ' | cut -c1-300)" >&2
    if [ "$STATUS" = "blocked" ]; then
      # Paperclip rejects 'blocked' without an unresolved blocker; keep the
      # report comment by falling back to in_progress.
      UPD_OUT=$("$PAPERCLIPAI" issue update "$ISSUE_ID" --status in_progress --comment "$COMMENT" --json 2>&1) || \
        echo "[dockweave-run] fallback update failed: $(printf '%s' "$UPD_OUT" | tr '\n' ' ' | cut -c1-300)" >&2
    fi
  fi

  # Unblock dependents, then close the parent if every gate agrees.
  ISSUE_JSON=$("$PAPERCLIPAI" issue get "$ISSUE_ID" --json 2>/dev/null || true)
  PARENT_ID=$(printf '%s' "$ISSUE_JSON" | python3 -c 'import json,sys
try:
    print(json.load(sys.stdin).get("parentId") or "")
except Exception:
    print("")' 2>/dev/null)
  COMPANY_ID=$(printf '%s' "$ISSUE_JSON" | python3 -c 'import json,sys
try:
    print(json.load(sys.stdin).get("companyId") or "")
except Exception:
    print("")' 2>/dev/null)
  if [ "${ROUTE_STATUS:-0}" -eq 0 ] && [ -n "$PARENT_ID" ] && [ -n "$COMPANY_ID" ]; then
    python3 "$HELPER_DIR/wake-ready.py" "$COMPANY_ID" "$PARENT_ID" 2>/dev/null || true
    python3 "$HELPER_DIR/parent-close.py" "$ISSUE_ID" "$HOST_WORKSPACE" 2>/dev/null || true
  fi
fi
