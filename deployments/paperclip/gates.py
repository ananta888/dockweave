#!/usr/bin/env python3
"""Run the deterministic gates of a project workspace.

Usage: gates.py run <workspace-root> [--phase PHASES]
       gates.py describe <workspace-root>   acceptance text for the prompt

DOCKWEAVE_ISSUE_TITLE selects issue-scoped gates (gates[].issues.title).

PHASES is a comma-separated subset of pre_run,after_run,post_run (default:
all). DOCKWEAVE_UPSTREAM_AGENT names the agent whose work is checked; it is
recorded on the run (pipeline freshness, ADR 0002).

Preferred path: forward the run to the DockWeave daemon (`dockweave gate run`),
which executes the gates in a short-lived sandbox container (no network, no
broker/docker socket, read-only rootfs, workspace copy). This removes the old
behaviour of executing agent-controlled commands as the host user.

The host fallback (`subprocess.run(shell=True)` in the workspace) only runs when
DOCKWEAVE_GATE_HOST_FALLBACK=1 is set explicitly.

Reads <workspace-root>/.paperclip/gates.json:

  {
    "version": 1,
    "review": {"required": true},
    "human_approval": {"required": false},
    "runner_image": "node:22-bookworm",
    "gates": [
      {"id": "build", "when": "after_run", "command": "npm run build",
       "cwd": ".", "timeout_sec": 300}
    ]
  }

Prints one JSON object: {"ok": bool, "skipped": bool, "results": [...]}.
Exit code 0 when every gate passed (or none is configured), 1 otherwise.
"""
import json
import re
import os
import shutil
import subprocess
import sys

TAIL = 40


def tail(text, lines=TAIL):
    rows = [line for line in (text or "").strip().splitlines() if line.strip()]
    return "\n".join(rows[-lines:])


def dockweave_cli():
    candidate = os.environ.get("DOCKWEAVE_CLI", "")
    if candidate:
        return candidate
    # The CLI of this checkout matches the wrapper version; a PATH copy may be older.
    repo_cli = os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))), "bin", "dockweave")
    if os.access(repo_cli, os.X_OK):
        return repo_cli
    found = shutil.which("dockweave")
    if found:
        return found
    home = os.path.expanduser("~")
    for path in (os.path.join(home, ".local", "bin", "dockweave"), "/usr/local/bin/dockweave"):
        if os.path.exists(path):
            return path
    return ""


def run_sandbox(root, timeout_sec, phases=""):
    cli = dockweave_cli()
    if not cli:
        return None
    cmd = [cli, "gate", "run", root, "--json", "--timeout", str(timeout_sec)]
    issue = os.environ.get("DOCKWEAVE_ISSUE_ID", "").strip()
    if issue:
        cmd += ["--issue", issue]
    upstream = os.environ.get("DOCKWEAVE_UPSTREAM_AGENT", "").strip()
    if upstream:
        cmd += ["--upstream-agent", upstream]
    title = os.environ.get("DOCKWEAVE_ISSUE_TITLE", "").strip()
    if title:
        cmd += ["--issue-title", title]
    if phases:
        cmd += ["--phase", phases]
    warnings = []
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout_sec + 120)
        # An older dockweave CLI without issue-scoped gates: run every gate
        # (stricter, never weaker) and say so.
        if proc.returncode != 0 and "--issue-title" in cmd and "unknown flag: --issue-title" in (proc.stderr or ""):
            i = cmd.index("--issue-title")
            cmd = cmd[:i] + cmd[i + 2:]
            warnings.append("dockweave CLI without --issue-title: all gates ran (update the CLI)")
            proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout_sec + 120)
    except Exception as exc:  # noqa: BLE001 - report, never execute on the host
        return {"ok": False, "skipped": False,
                "results": [{"id": "gate-runner", "ok": False, "output": str(exc)[:2000]}]}
    if proc.returncode != 0:
        return {"ok": False, "skipped": False,
                "results": [{"id": "gate-runner", "ok": False,
                             "output": tail(proc.stderr or proc.stdout, 20)}]}
    try:
        run = json.loads(proc.stdout)
    except Exception:
        return {"ok": False, "skipped": False,
                "results": [{"id": "gate-runner", "ok": False,
                             "output": "gate runner returned non-JSON output"}]}

    results = []
    for item in run.get("results") or []:
        status = item.get("status") or ""
        results.append({
            "id": item.get("id") or "gate",
            "ok": status == "passed",
            "exit": item.get("exit", -1),
            "command": item.get("command") or "",
            "output": item.get("output") or item.get("reason") or "",
        })
    status = run.get("status") or "error"
    ok = status in ("passed", "skipped") and not run.get("tamper")
    out = {
        "ok": ok,
        "skipped": status == "skipped",
        "results": results,
        "source": "dockweave-gate-runner",
        "status": status,
    }
    for key in ("id", "workspace", "reason", "warnings", "diff", "image", "image_digest", "tamper",
                "duration_ms", "workspace_fingerprint", "phases"):
        if run.get(key):
            out[key] = run[key]
    if warnings:
        out["warnings"] = (out.get("warnings") or []) + warnings
    if not results and run.get("reason"):
        out["results"] = [{"id": "gate-runner", "ok": False, "output": run["reason"]}]
    return out


def load_config(root):
    path = os.path.join(root, ".paperclip", "gates.json")
    try:
        with open(path, encoding="utf-8") as fh:
            return json.load(fh), path
    except FileNotFoundError:
        return {}, path
    except Exception as exc:
        return {"error": str(exc)}, path


def applies(gate, title):
    """Issue-scoped gate (gates[].issues.title, case-insensitive regex)? Same rule as the daemon."""
    pattern = ((gate.get("issues") or {}).get("title") or "").strip()
    if not pattern or not title:
        return True
    try:
        return re.search(pattern, title, re.IGNORECASE) is not None
    except re.error:
        return True  # the daemon reports the invalid pattern as a config error


def describe(root, title):
    """Acceptance text for the prompt: the gates that run after STATUS: DONE for this issue."""
    cfg, _ = load_config(root)
    if not cfg or cfg.get("error"):
        return ""
    gates = [g for g in cfg.get("gates") or []
             if (g.get("when") or "after_run") in ("after_run", "post_run") and applies(g, title)]
    if not gates:
        return ""
    lines = ["Abnahme (deterministisch): Nach STATUS: DONE fuehrt DockWeave diese Pruefungen in einer Sandbox aus.",
             "Nur wenn alle bestehen, gilt die Aufgabe als erledigt; pruefe sie vorher selbst:"]
    for g in gates:
        lines.append("- %s: `%s`%s" % (g.get("id") or "gate", (g.get("command") or "").strip(),
                                        " (im Ordner %s)" % g["cwd"] if g.get("cwd") not in (None, "", ".") else ""))
    protected = cfg.get("protected") or []
    if protected:
        lines.append("Geschuetzte Dateien (nicht aendern, sonst scheitert das Gate): %s" % ", ".join(protected))
    return "\n".join(lines)


def run_host_fallback(root, phases=""):
    """Legacy host execution. Only used with DOCKWEAVE_GATE_HOST_FALLBACK=1."""
    cfg, path = load_config(root)
    if cfg.get("error"):
        return {"ok": False, "results": [{"id": "config", "ok": False, "output": cfg["error"]}], "config": path}
    wanted = [p.strip() for p in (phases or "after_run").split(",") if p.strip()]
    title = os.environ.get("DOCKWEAVE_ISSUE_TITLE", "").strip()
    gates = [g for g in cfg.get("gates") or [] if (g.get("when") or "after_run") in wanted and applies(g, title)]
    if not gates:
        return {"ok": True, "skipped": True, "results": [], "config": path, "source": "host-fallback"}

    results = []
    ok = True
    for gate in gates:
        gid = gate.get("id") or "gate"
        cmd = (gate.get("command") or "").strip()
        cwd = os.path.join(root, gate.get("cwd") or ".")
        timeout = int(gate.get("timeout_sec") or 300)
        if not cmd:
            results.append({"id": gid, "ok": False, "output": "no command configured"})
            ok = False
            continue
        try:
            proc = subprocess.run(cmd, shell=True, cwd=cwd, capture_output=True,
                                  text=True, timeout=timeout)
            out = (proc.stdout or "") + (proc.stderr or "")
            passed = proc.returncode == 0
            results.append({
                "id": gid,
                "ok": passed,
                "exit": proc.returncode,
                "command": cmd,
                "output": tail(out),
            })
            ok = ok and passed
        except subprocess.TimeoutExpired:
            results.append({"id": gid, "ok": False, "timeout": timeout,
                            "command": cmd, "output": "timeout after %ss" % timeout})
            ok = False
    return {"ok": ok, "skipped": False, "results": results, "config": path, "source": "host-fallback"}


def main():
    if len(sys.argv) >= 3 and sys.argv[1] == "describe":
        print(describe(os.path.abspath(sys.argv[2]), os.environ.get("DOCKWEAVE_ISSUE_TITLE", "").strip()))
        return 0
    if len(sys.argv) < 3 or sys.argv[1] != "run":
        print("usage: gates.py run|describe <workspace-root> [--phase PHASES]", file=sys.stderr)
        return 2
    root = os.path.abspath(sys.argv[2])
    phases = ""
    if "--phase" in sys.argv:
        i = sys.argv.index("--phase")
        phases = sys.argv[i + 1] if i + 1 < len(sys.argv) else ""
    timeout = int(os.environ.get("DOCKWEAVE_GATE_TIMEOUT", "900"))

    if os.environ.get("DOCKWEAVE_GATE_HOST_FALLBACK", "") in ("1", "true", "yes"):
        result = run_host_fallback(root, phases)
    else:
        cfg, path = load_config(root)
        if cfg.get("error"):
            result = {"ok": False, "skipped": False, "config": path,
                      "results": [{"id": "config", "ok": False, "output": cfg["error"]}]}
        else:
            wanted = [p.strip() for p in (phases or "after_run").split(",") if p.strip()]
            title = os.environ.get("DOCKWEAVE_ISSUE_TITLE", "").strip()
            gates = [g for g in cfg.get("gates") or []
                     if (g.get("when") or "after_run") in wanted and applies(g, title)]
            if not gates:
                result = {"ok": True, "skipped": True, "results": [],
                          "source": "dockweave-gate-runner", "config": path,
                          "reason": "no gates configured for this workspace/issue/phase"}
            else:
                result = run_sandbox(root, timeout, phases)
        if result is None:
            result = {
                "ok": False, "skipped": False, "source": "dockweave-gate-runner",
                "results": [{
                    "id": "gate-runner", "ok": False,
                    "output": "dockweave CLI not found; refusing host execution "
                              "(set DOCKWEAVE_GATE_HOST_FALLBACK=1 to opt in)",
                }],
            }

    print(json.dumps(result))
    return 0 if result.get("ok") else 1


if __name__ == "__main__":
    sys.exit(main())
