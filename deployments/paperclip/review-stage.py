#!/usr/bin/env python3
"""Paperclip review stages driven by DockWeave (issue executionPolicy).

DockWeave decides deterministic gates; Paperclip runs the review workflow:
when the executor reports done, Paperclip moves the issue to in_review, assigns
the stage participant (the team's reviewer agent) and returns it to the executor
on "changes requested". This helper connects the wrapper to that workflow.

Usage:
  review-stage.py ensure <issue-id> <workspace-root>
      Sets a review stage on the issue when the workspace gate config asks for a
      review (review.required, review.mode != "child") and the issue has no
      executionPolicy yet. A policy configured in Paperclip always wins.
  review-stage.py find
      Prints the first issue whose pending review stage is assigned to this agent
      (status in_review, or blocked after a run that did not decide). Empty when none.
  review-stage.py brief <issue-id>
      Prints the review task: issue, the executor's latest comments, the contract.
  review-stage.py decide <issue-id> PASS|FAIL <comment>
      Records the decision as the stage participant: PASS approves (the issue
      completes or moves to the next stage), FAIL requests changes (back to the
      executor). Must run inside the reviewer's heartbeat run.

Environment: PAPERCLIP_API_URL, PAPERCLIP_API_KEY, PAPERCLIP_AGENT_ID, PAPERCLIP_RUN_ID,
PAPERCLIP_COMPANY_ID (or resolved via /api/agents/me), PAPERCLIPAI_BIN,
DOCKWEAVE_PAPERCLIP_ROLES (team roles file: reviewer from "_reviewer", "reviewer" or "qa").
Prints one line: OK/KEEP/SKIP/NONE/ERR with details. Never raises.
"""
import json
import os
import shutil
import subprocess
import sys
import urllib.error
import urllib.request

API = (os.environ.get("PAPERCLIP_API_URL") or "http://127.0.0.1:3100").rstrip("/")
KEY = os.environ.get("PAPERCLIP_API_KEY") or ""
RUN = os.environ.get("PAPERCLIP_RUN_ID") or ""
ME = os.environ.get("PAPERCLIP_AGENT_ID") or ""
CLI = os.environ.get("PAPERCLIPAI_BIN") or shutil.which("paperclipai") or "paperclipai"
REVIEWER_KEYS = ("_reviewer", "reviewer", "qa")
DEFAULT_MAX_REVIEW_ROUNDS = 2


def api(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"}
    if KEY:
        headers["Authorization"] = "Bearer " + KEY
    if RUN:
        headers["X-Paperclip-Run-Id"] = RUN
    req = urllib.request.Request(API + path, data=data, method=method, headers=headers)
    with urllib.request.urlopen(req, timeout=20) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else {}


def load_json(path):
    try:
        with open(path, encoding="utf-8") as fh:
            return json.load(fh)
    except Exception:
        return None


def review_config(workspace):
    cfg = load_json(os.path.join(workspace, ".paperclip", "gates.json")) or {}
    return cfg.get("review") or {}


def load_roles():
    return load_json(os.environ.get("DOCKWEAVE_PAPERCLIP_ROLES") or
                     os.path.expanduser("~/.config/dockweave/paperclip-roles.json")) or {}


def reviewer_keys(roles):
    keys = []
    for key in REVIEWER_KEYS:
        if key not in keys:
            keys.append(key)
    for key in roles:
        if isinstance(key, str) and key.startswith("reviewer") and key not in keys:
            keys.append(key)
    return keys


def reviewer_ids(roles):
    out = set()
    for key in reviewer_keys(roles):
        value = roles.get(key)
        if isinstance(value, str) and value:
            out.add(value)
    return out


def max_review_rounds(roles=None):
    raw = os.environ.get("DOCKWEAVE_MAX_REVIEW_ROUNDS", "").strip()
    if raw:
        try:
            return max(1, int(raw))
        except ValueError:
            pass
    roles = roles if isinstance(roles, dict) else load_roles()
    try:
        return max(1, int(roles.get("_max_review_rounds", DEFAULT_MAX_REVIEW_ROUNDS)))
    except (TypeError, ValueError):
        return DEFAULT_MAX_REVIEW_ROUNDS


def lead_agent_id(roles=None):
    roles = roles if isinstance(roles, dict) else load_roles()
    for key in ("_lead", "lead"):
        value = roles.get(key)
        if isinstance(value, str) and value:
            return value
    return ""


def team_reviewer(review, issue=None, roles=None):
    """Paperclip agent id of the complementary reviewer.

    Roles files may map executor agent IDs to reviewers via ``_review_map`` so
    two developers with different models are cross-reviewed (DeepSeek work by
    the local Qwen reviewer and local Qwen work by the DeepSeek reviewer).
    """
    if review.get("agent_id"):
        return review["agent_id"]
    roles = roles if isinstance(roles, dict) else load_roles()
    assignee = (issue or {}).get("assigneeAgentId") or ""
    review_map = roles.get("_review_map")
    if isinstance(review_map, dict) and assignee:
        mapped = review_map.get(assignee)
        if isinstance(mapped, str) and mapped:
            return mapped
    for key in ([review["role"]] if review.get("role") else []) + reviewer_keys(roles):
        if isinstance(roles.get(key), str) and roles[key]:
            return roles[key]
    return ""


def policy_for(reviewer):
    return {"stages": [{"type": "review", "participants": [{"type": "agent", "agentId": reviewer}]}]}


def ensure(issue_id, workspace):
    review = review_config(workspace)
    if not review.get("required") or review.get("mode") == "child":
        return "SKIP\treview not required as Paperclip stage"
    issue = api("GET", "/api/issues/%s" % issue_id)
    if issue.get("executionPolicy"):
        return "KEEP\tissue already has an execution policy"
    roles = load_roles()
    reviewer = team_reviewer(review, issue, roles)
    assignee = issue.get("assigneeAgentId") or ""
    if reviewer == assignee:
        # Prefer a second, complementary reviewer when one is configured.
        alt = ""
        for key in reviewer_keys(roles):
            value = roles.get(key)
            if isinstance(value, str) and value and value != assignee:
                alt = value
                break
        if not alt:
            return "SKIP\tthe reviewer is the assignee (review issues are not reviewed again)"
        reviewer = alt
    if not reviewer:
        return "ERR\tno reviewer: set review.agent_id or a reviewer role in the team roles file"
    api("PATCH", "/api/issues/%s" % issue_id, {"executionPolicy": policy_for(reviewer)})
    return "OK\treview stage set, reviewer %s" % reviewer


def company_id():
    cid = os.environ.get("PAPERCLIP_COMPANY_ID") or ""
    if cid:
        return cid
    return (api("GET", "/api/agents/me") or {}).get("companyId") or ""


def pending_for_me(issue, me):
    state = issue.get("executionState") or {}
    participant = state.get("currentParticipant") or {}
    return (issue.get("status") in ("in_review", "blocked") and state.get("status") == "pending"
            and participant.get("type") == "agent" and participant.get("agentId") == me)


def find():
    me = ME or (api("GET", "/api/agents/me") or {}).get("id") or ""
    cid = company_id()
    if not me or not cid:
        return "ERR\tagent or company unknown"
    items = api("GET", "/api/companies/%s/issues?assigneeAgentId=%s&status=in_review,blocked" % (cid, me))
    if isinstance(items, dict):
        items = items.get("items") or items.get("issues") or []
    for row in items:
        # list rows carry no executionState: read each candidate in full
        issue = row if row.get("executionState") else api("GET", "/api/issues/%s" % row["id"])
        if not pending_for_me(issue, me):
            continue
        state = issue.get("executionState") or {}
        return "\t".join(["REVIEW", issue["id"], issue.get("identifier") or "", state.get("currentStageType") or "review",
                          (issue.get("title") or "").replace("\t", " ").replace("\n", " ")])
    return "NONE"


def brief(issue_id):
    """Review task text: the issue, the executor's latest comments and the review contract."""
    issue = api("GET", "/api/issues/%s" % issue_id)
    comments = api("GET", "/api/issues/%s/comments" % issue_id)
    if isinstance(comments, dict):
        comments = comments.get("items") or comments.get("comments") or []
    recent = [c for c in comments if (c.get("body") or "").strip()][-3:]
    state = issue.get("executionState") or {}
    lines = ["Review-Auftrag (%s-Stufe) fuer %s: %s" % (state.get("currentStageType") or "review",
                                                      issue.get("identifier") or issue_id, issue.get("title") or ""),
             "", (issue.get("description") or "").strip(), ""]
    if recent:
        lines.append("Letzte Kommentare am Issue:")
        for c in recent:
            lines.append("- " + (c.get("body") or "").strip().replace("\n", "\n  ")[:1500])
        lines.append("")
    max_rounds = max_review_rounds()
    lines += ["Pruefe die Umsetzung im Projekt (Code, Tests, Ergebnisdateien) gegen die Aufgabe. Aendere selbst nichts.",
              "Du bist der komplementaere Reviewer (anderes Modell als der Entwickler); pruefe besonders die",
              "Staerken deiner Rolle und ergaenze den anderen Reviewer, statt nur zu wiederholen.",
              "Beende deine Antwort mit genau diesen Zeilen:",
              "  VERDICT: PASS   (freigegeben)  oder  VERDICT: FAIL   (Nacharbeit noetig)",
              "  REASON: <ein Satz Begruendung; bei FAIL konkret, was fehlt>",
              "",
              "Begrenzte Runden: maximal %d Review-Runde(n) pro Issue; danach eskaliert das System an den Lead." % max_rounds]
    return "\n".join(lines)


def fail_rounds(issue_id, roles):
    """Count prior reviewer FAIL verdicts on the issue (bounded rework)."""
    try:
        comments = api("GET", "/api/issues/%s/comments" % issue_id)
    except Exception:
        return 0
    if isinstance(comments, dict):
        comments = comments.get("items") or comments.get("comments") or []
    ids = reviewer_ids(roles)
    count = 0
    for c in comments:
        body = str(c.get("body") or "").upper()
        if "VERDICT: FAIL" not in body:
            continue
        author = c.get("authorAgentId") or ""
        if author and ids and author not in ids:
            continue
        count += 1
    return count


def escalate_to_lead(issue_id, reason, roles):
    lead = lead_agent_id(roles)
    if not lead:
        return False, "no lead configured"
    company = ""
    try:
        company = (api("GET", "/api/issues/%s" % issue_id) or {}).get("companyId") or company_id()
    except Exception:
        company = company_id()
    p = subprocess.run([CLI, "issue", "update", issue_id, "--status", "in_progress",
                        "--assignee-agent-id", lead, "--comment", reason, "--json"],
                       capture_output=True, text=True, timeout=60)
    if p.returncode != 0:
        return False, ((p.stderr or p.stdout).strip().splitlines() or ["escalation update failed"])[-1][:200]
    if company:
        subprocess.run([CLI, "agent", "wake", lead, "-C", company, "--source", "assignment",
                        "--trigger", "manual", "--reason", "Review-Rundenlimit erreicht", "--json"],
                       capture_output=True, text=True, timeout=30)
    return True, ""


def decide(issue_id, verdict, comment):
    roles = load_roles()
    status = "done" if verdict == "PASS" else "in_progress"
    body = (comment or "").strip() or ("VERDICT: %s" % verdict)
    escalate = False
    max_rounds = max_review_rounds(roles)
    if verdict == "FAIL":
        prior = fail_rounds(issue_id, roles)
        if prior + 1 >= max_rounds:
            escalate = True
            body += ("\n\nReview-Rundenlimit erreicht (%d Runde(n) ohne PASS): Eskalation an den Lead "
                     "statt weiterer Rework-Schleife." % max_rounds)
    p = subprocess.run([CLI, "issue", "update", issue_id, "--status", status, "--comment", body, "--json"],
                       capture_output=True, text=True, timeout=60)
    if p.returncode != 0:
        return "ERR\t%s" % ((p.stderr or p.stdout).strip().splitlines() or ["update failed"])[-1][:300]
    try:
        out = json.loads(p.stdout)
    except Exception:
        out = {}
    state = out.get("executionState") or {}
    base = "OK\t%s\tissue %s, stage %s" % (verdict, out.get("status", "?"), state.get("status") or state.get("lastDecisionOutcome") or "-")
    if escalate:
        # Reassign to the Lead so the executor does not start another rework loop.
        ok, err = escalate_to_lead(issue_id, "Eskalation an Lead nach %d Review-Runde(n) (VERDICT: FAIL)." % max_rounds, roles)
        if ok:
            return "ESCALATED\tFAIL\t" + base.split("\t", 2)[2]
        return base + " (escalation failed: %s)" % err
    return base


def main(argv):
    try:
        if len(argv) == 3 and argv[0] == "ensure":
            print(ensure(argv[1], argv[2]))
        elif len(argv) == 1 and argv[0] == "find":
            print(find())
        elif len(argv) == 2 and argv[0] == "brief":
            print(brief(argv[1]))
        elif len(argv) == 4 and argv[0] == "decide" and argv[2] in ("PASS", "FAIL"):
            print(decide(argv[1], argv[2], argv[3]))
        else:
            print("ERR\tusage: review-stage.py ensure <issue> <workspace> | find | decide <issue> PASS|FAIL <comment>")
            return 2
    except urllib.error.HTTPError as exc:
        print("ERR\thttp %s: %s" % (exc.code, exc.read()[:300].decode("utf-8", "replace")))
    except Exception as exc:  # noqa: BLE001 - report, the wrapper decides
        print("ERR\t%s" % exc)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
