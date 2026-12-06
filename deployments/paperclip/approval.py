#!/usr/bin/env python3
"""Human-in-the-loop step before a parent issue closes (gates.json human_approval).

  human_approval: {
    "required": true,
    "by": "human" | "agent" | "paperclip",      default human
    "agent": "<dockweave agent>",               by=agent: the approver agent (may live outside Paperclip)
    "paperclip": "board" | "<paperclip agent>",  by=paperclip: approval stage participant (default board)
    "propagate": "paperclip" | "none",          default paperclip: raise the request in Paperclip too
    "accept_paperclip": false                   by=human: a Paperclip board decision also counts
  }

decide() returns ("OK", text) when the parent may close, ("STAGE", text) when the
parent should be closed now so that Paperclip's approval stage takes over, or
("WAIT", text) when it has to wait (the issue was updated accordingly). Every
approval is recorded in DockWeave with its way (`dockweave gate approve --via`);
the daemon accepts agent/paperclip approvals only when the gate config names
exactly that approver.
"""
import json
import os
import re
import shutil
import subprocess
import urllib.request

API = (os.environ.get("PAPERCLIP_API_URL") or "http://127.0.0.1:3100").rstrip("/")
KEY = os.environ.get("PAPERCLIP_API_KEY") or ""
RUN = os.environ.get("PAPERCLIP_RUN_ID") or ""
SOCKET = os.environ.get("DOCKWEAVE_SOCKET") or "/run/dockweave/dockweaved.sock"
TIMEOUT = int(os.environ.get("DOCKWEAVE_APPROVAL_TIMEOUT") or "600")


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


def dockweave_cli():
    for c in (os.environ.get("DOCKWEAVE_CLI", ""),
              os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))), "bin", "dockweave"),
              shutil.which("dockweave") or ""):
        if c and os.access(c, os.X_OK):
            return c
    return ""


def existing_approval(issue_id):
    cli = dockweave_cli()
    if not cli:
        return None
    p = subprocess.run([cli, "gate", "approval", issue_id, "--json"], capture_output=True, text=True, timeout=30)
    if p.returncode != 0:
        return None
    try:
        return json.loads(p.stdout)
    except Exception:
        return None


def record(issue_id, via, approver, workspace, note):
    cli = dockweave_cli()
    if not cli:
        return False, "dockweave CLI not found"
    cmd = [cli, "gate", "approve", issue_id, "--note", note[:500], "--json"]
    if via != "human":
        cmd += ["--via", via, "--approver", approver, "--workspace", workspace]
    p = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    if p.returncode != 0:
        return False, (p.stderr or p.stdout).strip()[:300]
    return True, ""


def ask_agent(agent, prompt):
    """Ask a DockWeave agent through the daemon's chat endpoint (unix socket)."""
    body = json.dumps({"model": agent, "messages": [{"role": "user", "content": prompt}]})
    p = subprocess.run(["curl", "-sS", "--max-time", str(TIMEOUT), "--unix-socket", SOCKET,
                        "-X", "POST", "http://localhost/v1/chat/completions",
                        "-H", "Content-Type: application/json",
                        "-H", "X-DockWeave-Timeout: %d" % max(10, TIMEOUT - 10), "-d", body],
                       capture_output=True, text=True, timeout=TIMEOUT + 30)
    if p.returncode != 0:
        raise RuntimeError("approver agent unreachable: %s" % (p.stderr or p.stdout).strip()[:200])
    d = json.loads(p.stdout)
    if "error" in d:
        raise RuntimeError("approver agent: %s" % (d["error"].get("message") if isinstance(d["error"], dict) else d["error"]))
    return d["choices"][0]["message"]["content"]


def parse_decision(text):
    m = re.findall(r"APPROVAL:\s*(APPROVE|REJECT)", text.upper())
    reason = re.findall(r"REASON:\s*(.+)", text)
    return (m[-1] if m else ""), (reason[-1].strip() if reason else "")


def approval_prompt(issue, kids):
    lines = ["Freigabe-Anfrage fuer %s: %s" % (issue.get("identifier") or issue.get("id"), issue.get("title") or ""),
             "", (issue.get("description") or "").strip(), "", "Erledigte Child-Issues:"]
    for k in sorted(kids, key=lambda x: x.get("identifier") or ""):
        lines.append("- %s %s (%s)" % (k.get("identifier"), k.get("title") or "", k.get("status")))
    lines += ["", "Die deterministischen Gates und Reviews der Kinder sind bestanden. Entscheide, ob das Goal",
              "abgeschlossen werden darf. Antworte mit genau diesen Zeilen:",
              "  APPROVAL: APPROVE   oder   APPROVAL: REJECT",
              "  REASON: <ein Satz>"]
    return "\n".join(lines)


def stage_participant(cfg_paperclip, issue):
    if cfg_paperclip and cfg_paperclip != "board":
        return {"type": "agent", "agentId": cfg_paperclip}
    company = {}
    try:
        company = api("GET", "/api/companies/%s" % issue.get("companyId"))
    except Exception:
        pass
    return {"type": "user", "userId": company.get("defaultResponsibleUserId") or "local-board"}


def approval_stage_state(issue):
    stages = (issue.get("executionPolicy") or {}).get("stages") or []
    has = any((s.get("type") or "") == "approval" for s in stages)
    state = issue.get("executionState") or {}
    approved = has and issue.get("status") == "done" and state.get("lastDecisionOutcome") == "approved"
    return has, approved


def decide(issue, kids, cfg, workspace, update, interaction):
    """update(status, comment) changes the parent; interaction(action, title) drives the Paperclip card."""
    ha = cfg.get("human_approval") or {}
    if not ha.get("required"):
        return "OK", "keine Freigabe noetig"
    issue_id = issue.get("id")
    by = ha.get("by") or "human"
    propagate = ha.get("propagate") or "paperclip"
    have = existing_approval(issue_id)
    if have:
        return "OK", "Freigabe erteilt von %s (via %s)" % (have.get("actor"), have.get("via") or "human")

    if by == "agent":
        agent = ha.get("agent") or ""
        if not agent:
            update("in_review", "Freigabe durch Agent konfiguriert, aber kein Agent angegeben (human_approval.agent).")
            return "WAIT", "no approver agent configured"
        try:
            verdict, reason = parse_decision(ask_agent(agent, approval_prompt(issue, kids)))
        except Exception as exc:  # noqa: BLE001
            update("in_review", "Freigabe-Agent %s nicht erreichbar: %s" % (agent, exc))
            return "WAIT", str(exc)
        if verdict == "APPROVE":
            ok, why = record(issue_id, "agent", agent, workspace, reason or "approved by agent")
            if not ok:
                update("in_review", "Freigabe von %s konnte nicht gespeichert werden: %s" % (agent, why))
                return "WAIT", why
            return "OK", "Freigabe durch Agent %s: %s" % (agent, reason)
        update("in_progress", "Freigabe abgelehnt von Agent %s: %s" % (agent, reason or "kein APPROVAL in der Antwort"))
        return "WAIT", "rejected by %s" % agent

    if by == "paperclip":
        has, approved = approval_stage_state(issue)
        participant = ha.get("paperclip") or "board"
        if approved:
            record(issue_id, "paperclip", participant, workspace, "Paperclip approval stage approved")
            return "OK", "Freigabe in Paperclip erteilt (%s)" % participant
        if not has:
            stages = list((issue.get("executionPolicy") or {}).get("stages") or [])
            stages.append({"type": "approval", "participants": [stage_participant(ha.get("paperclip"), issue)]})
            api("PATCH", "/api/issues/%s" % issue_id, {"executionPolicy": {"stages": stages}})
        return "STAGE", "Freigabe-Stufe in Paperclip (%s): Abschluss wird dort freigegeben" % participant

    # by == "human": DockWeave decides (admin/OIDC); Paperclip shows the request.
    accepted = False
    if propagate == "paperclip":
        state = interaction("status", "")
        items = state.get("interactions") or []
        accepted = any((i.get("state") or "") in ("accepted", "approved", "resolved") for i in items)
        if not accepted and not any((i.get("state") or "") in ("pending", "open") for i in items):
            interaction("human-request", "Goal abschliessen?")
    if accepted and ha.get("accept_paperclip"):
        ok, why = record(issue_id, "paperclip", "board", workspace, "Paperclip board approved the request")
        if ok:
            return "OK", "Freigabe auf dem Paperclip-Board (gespiegelt nach DockWeave)"
    where = "DockWeave (Tickets -> Freigeben oder `dockweave gate approve %s`)" % issue_id
    if ha.get("accept_paperclip") and propagate == "paperclip":
        where += " oder auf dem Paperclip-Board"
    update("in_review", "Alle Kinder gruen. Warte auf menschliche Freigabe in " + where + ".")
    return "WAIT", "human approval missing"
