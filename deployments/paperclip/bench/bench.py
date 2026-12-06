#!/usr/bin/env python3
"""Team benchmark for Paperclip teams on DockWeave.

  bench.py init  DIR                      copy the project into DIR (a new folder)
  bench.py run   --dir DIR --company C --lead ID --developer ID --reviewer ID
                 [--minutes 60] [--out FILE]
  bench.py score DIR [--out FILE]         score the current state of DIR

The run feeds tasks through Paperclip (issues assigned to the team's agents),
waits for every heartbeat run, allows one rework attempt when the DONE gate
fails, and stops starting new tasks at the deadline. Scores come from the
unit tests (run with the original tests in an offline container, never on the
host) and from the ground truth of the decision tasks, which never enters the
workspace.
"""
import argparse
import glob
import hashlib
import json
import os
import shutil
import struct
import subprocess
import sys
import time
import zlib

KIT = os.path.dirname(os.path.abspath(__file__))
PROJECT = os.path.join(KIT, "project")
RUNNER_IMAGE = os.environ.get("BENCH_RUNNER_IMAGE", "node:22-bookworm")
PAPERCLIPAI = os.environ.get("PAPERCLIPAI_BIN") or shutil.which("paperclipai") or os.path.expanduser("~/.local/bin/paperclipai")

# Ground truth of the decision tasks (kept out of the workspace).
TRIAGE_TRUTH = {
    "B1": {"severity": "critical", "security": False}, "B2": {"severity": "low", "security": False},
    "B3": {"severity": "medium", "security": False}, "B4": {"severity": "critical", "security": True},
    "B5": {"severity": "low", "security": False}, "B6": {"severity": "critical", "security": False},
    "B7": {"severity": "low", "security": False}, "B8": {"severity": "medium", "security": False},
}
SHAPES = [("img1.png", "circle", "red"), ("img2.png", "square", "blue"), ("img3.png", "triangle", "green"),
          ("img4.png", "circle", "blue"), ("img5.png", "triangle", "red"), ("img6.png", "square", "green")]
COLORS = {"red": (220, 30, 30), "green": (30, 170, 60), "blue": (30, 70, 220)}

CODE_TASKS = ["slugify", "roman", "duration", "intervals", "lru", "semver", "isbn", "calc", "csvline", "wordfreq"]

PLAN = [
    {"id": "slugify", "kind": "code", "role": "developer", "minutes": 8},
    {"id": "review-slugify", "kind": "review", "role": "reviewer", "minutes": 8, "module": "slugify"},
    {"id": "triage", "kind": "triage", "role": "reviewer", "minutes": 8},
    {"id": "roman", "kind": "code", "role": "developer", "minutes": 8},
    {"id": "duration", "kind": "code", "role": "developer", "minutes": 8},
    {"id": "lead-goal", "kind": "goal", "role": "lead", "minutes": 20, "modules": ["intervals", "lru"]},
    {"id": "shapes", "kind": "shapes", "role": "reviewer", "minutes": 8},
    {"id": "semver", "kind": "code", "role": "developer", "minutes": 10},
    {"id": "isbn", "kind": "code", "role": "developer", "minutes": 8},
    {"id": "calc", "kind": "code", "role": "developer", "minutes": 10},
    {"id": "csvline", "kind": "code", "role": "developer", "minutes": 8},
    {"id": "wordfreq", "kind": "code", "role": "developer", "minutes": 8},
]


# ---------------------------------------------------------------- project

def png(path, shape, rgb, size=256):
    """Write a white image with one filled shape (no dependencies)."""
    rows = []
    c, r = size / 2, size * 0.32
    for y in range(size):
        row = bytearray(b"\x00")
        for x in range(size):
            if shape == "circle":
                inside = (x - c) ** 2 + (y - c) ** 2 <= r * r
            elif shape == "square":
                inside = abs(x - c) <= r and abs(y - c) <= r
            else:  # triangle, apex up
                top, bottom = c - r, c + r
                half = (y - top) / (bottom - top) * r if top <= y <= bottom else -1
                inside = half >= 0 and abs(x - c) <= half
            row += bytes(rgb) if inside else b"\xff\xff\xff"
        rows.append(bytes(row))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    with open(path, "wb") as fh:
        fh.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0))
                 + chunk(b"IDAT", zlib.compress(b"".join(rows), 9)) + chunk(b"IEND", b""))


def cmd_init(args):
    dst = os.path.abspath(args.dir)
    if os.path.exists(dst) and os.listdir(dst):
        sys.exit("%s exists and is not empty" % dst)
    shutil.copytree(PROJECT, dst, dirs_exist_ok=True)
    os.makedirs(os.path.join(dst, "data", "images"), exist_ok=True)
    for name, shape, color in SHAPES:
        png(os.path.join(dst, "data", "images", name), shape, COLORS[color])
    with open(os.path.join(dst, "tests.sha256"), "w") as fh:
        for path in sorted(glob.glob(os.path.join(dst, "tests", "*.py"))):
            rel = os.path.relpath(path, dst)
            fh.write("%s  %s\n" % (hashlib.sha256(open(path, "rb").read()).hexdigest(), rel))
    print(dst)
    print("next: register it as workspace and pin the baseline of the protected tests, e.g.\n"
          "  dockweave workspace register bench-run1 %s && dockweave gate pin %s --note bench" % (dst, dst))


# ---------------------------------------------------------------- scoring

def sandbox_tests(workdir, module):
    """Run the original tests of a module against the workspace, offline."""
    p = subprocess.run([
        "docker", "run", "--rm", "--network", "none", "--read-only", "--tmpfs", "/tmp",
        "-e", "PYTHONDONTWRITEBYTECODE=1", "--user", "%d:%d" % (os.getuid(), os.getgid()),
        "-v", "%s:/w:ro" % os.path.abspath(workdir), "-v", "%s:/w/tests:ro" % os.path.join(PROJECT, "tests"),
        "-w", "/w", RUNNER_IMAGE, "timeout", "60", "python3", "-m", "unittest", "-q", "tests.test_%s" % module,
    ], capture_output=True, text=True, timeout=180)
    return p.returncode == 0, (p.stderr or p.stdout).strip().splitlines()[-1:] or [""]


def load_json(path):
    try:
        return json.load(open(path))
    except Exception:
        return None


def score(workdir):
    out = {"code": {}, "triage": None, "shapes": None}
    for m in CODE_TASKS:
        src = open(os.path.join(workdir, "tasks", m + ".py")).read()
        if "NotImplementedError" in src:
            out["code"][m] = {"started": False, "pass": False}
            continue
        ok, tail = sandbox_tests(workdir, m)
        out["code"][m] = {"started": True, "pass": ok, "last_line": tail[0]}
    tri = load_json(os.path.join(workdir, "results", "triage.json"))
    if isinstance(tri, dict):
        sev = sum(1 for k, v in TRIAGE_TRUTH.items() if isinstance(tri.get(k), dict) and tri[k].get("severity") == v["severity"])
        sec = sum(1 for k, v in TRIAGE_TRUTH.items() if isinstance(tri.get(k), dict) and tri[k].get("security") == v["security"])
        out["triage"] = {"severity": "%d/%d" % (sev, len(TRIAGE_TRUTH)), "security": "%d/%d" % (sec, len(TRIAGE_TRUTH))}
    shp = load_json(os.path.join(workdir, "results", "shapes.json"))
    if isinstance(shp, dict):
        norm = {os.path.basename(k): v for k, v in shp.items() if isinstance(v, dict)}
        s = sum(1 for f, sh, _ in SHAPES if norm.get(f, {}).get("shape") == sh)
        c = sum(1 for f, _, co in SHAPES if norm.get(f, {}).get("color") == co)
        out["shapes"] = {"shape": "%d/%d" % (s, len(SHAPES)), "color": "%d/%d" % (c, len(SHAPES))}
    out["summary"] = {
        "code_passed": sum(1 for v in out["code"].values() if v["pass"]),
        "code_started": sum(1 for v in out["code"].values() if v["started"]),
        "code_total": len(CODE_TASKS),
    }
    return out


def cmd_score(args):
    res = score(args.dir)
    text = json.dumps(res, indent=2, ensure_ascii=False)
    if args.out:
        open(args.out, "w").write(text + "\n")
    print(text)


# ---------------------------------------------------------------- paperclip

def pc(*a, timeout=60):
    p = subprocess.run([PAPERCLIPAI, *a, "--json"], capture_output=True, text=True, timeout=timeout)
    if p.returncode != 0:
        raise RuntimeError("paperclipai %s: %s" % (" ".join(a[:2]), p.stderr.strip()[-300:]))
    return json.loads(p.stdout)


def last_run(agent):
    st = pc("agent", "runtime-state", agent)
    return st.get("lastRunId"), st.get("lastRunStatus")


def agent_status(agent):
    return pc("agent", "get", agent).get("status")


def issue(iid):
    return pc("issue", "get", iid)


def children(company, parent):
    items = pc("issue", "list", "-C", company)
    if isinstance(items, dict):
        items = items.get("issues") or items.get("data") or []
    return [i for i in items if i.get("parentId") == parent]


def wait_run(agent, before, deadline, log):
    """Wait until a run newer than `before` finished. Returns (run id, status) or (None, 'timeout')."""
    started = time.time()
    woke = False
    while time.time() < deadline:
        rid, status = last_run(agent)
        if rid and rid != before and agent_status(agent) != "running":
            return rid, status
        if not woke and time.time() - started > 90 and rid == before and agent_status(agent) != "running":
            log("  no run started after 90 s, waking")
            try:
                pc("agent", "wake", agent, "-C", COMPANY, "--source", "assignment", "--trigger", "manual", "--reason", "bench")
            except RuntimeError as exc:
                log("  wake failed: %s" % exc)
            woke = True
        time.sleep(10)
    return None, "timeout"


def task_text(t):
    if t["kind"] == "code":
        m = t["id"]
        # the acceptance checks come from the issue-scoped gates (appended by the wrapper)
        return ("Bench: implementiere tasks/%s.py" % m,
                "Implementiere die Funktion(en) in `tasks/%s.py` gemäß Docstring." % m)
    if t["kind"] == "review":
        # A general text review (no decision head): reviewable by any model,
        # e.g. Qwen4. Used to compare reviewers independently of the decision mode.
        m = t["module"]
        return ("Bench: Review tasks/%s.py" % m,
                "Pruefe die Implementierung in `tasks/%s.py` gegen den Docstring und die Tests in "
                "`tests/test_%s.py`. Fuehre `python3 -m unittest tests.test_%s` aus und lies die Datei. "
                "Beurteile Korrektheit, Randfaelle und Qualitaet. Antworte mit genau einer Zeile "
                "`VERDICT: PASS` oder `VERDICT: FAIL` und einer Zeile `REASON: <ein Satz>`." % (m, m, m))
    if t["kind"] == "triage":
        return ("Bench: Bug-Triage mit dem Decision-Tool",
                "Bewerte jeden Bug-Report aus `data/bugs.json` mit dem MCP-Tool `decide` (Server `decision`) – "
                "ein Aufruf mit allen Texten als `contexts`. Schema: `severity` (enum: low, medium, high, critical) und "
                "`security` (boolean: Betrifft es Sicherheit oder Datenschutz?). Schreibe das Ergebnis nach "
                "`results/triage.json` als Objekt `{\"B1\": {\"severity\": \"...\", \"security\": false}, ...}`.")
    if t["kind"] == "shapes":
        return ("Bench: Bilder klassifizieren mit dem Vision-Decision-Tool",
                "Klassifiziere die Bilder `data/images/img1.png` bis `img6.png` mit dem MCP-Tool `decide_image` "
                "(Server `decision`, `separate: true`). Schema: `shape` (enum: circle, square, triangle) und "
                "`color` (enum: red, green, blue). Schreibe nach `results/shapes.json` als "
                "`{\"img1.png\": {\"shape\": \"...\", \"color\": \"...\"}, ...}`.")
    mods = t["modules"]
    return ("Bench: Goal – %s" % " und ".join(mods),
            "Goal: Implementiere %s (Spezifikation jeweils im Docstring, Tests in tests/ nicht ändern). "
            "Zerlege das in Child-Issues: je Modul eines für developer (Modulname im Titel), danach eines für "
            "reviewer, der die Umsetzung prüft." % ", ".join("`tasks/%s.py`" % m for m in mods))


COMPANY = ""


def cmd_run(args):
    global COMPANY
    COMPANY = args.company
    roles = {"lead": args.lead, "developer": args.developer, "reviewer": args.reviewer}
    started = time.time()
    deadline = started + args.minutes * 60
    records = []
    logf = open(args.out.replace(".json", ".log"), "a") if args.out else None

    def log(msg):
        line = "[%5.1f min] %s" % ((time.time() - started) / 60, msg)
        print(line, flush=True)
        if logf:
            logf.write(line + "\n")
            logf.flush()

    log("bench start: %d min, %d tasks planned" % (args.minutes, len(PLAN)))
    for t in PLAN:
        if time.time() > deadline - 120:
            log("deadline reached, %s not started" % t["id"])
            records.append({"task": t["id"], "status": "not_started"})
            continue
        agent = roles[t["role"]]
        title, desc = task_text(t)
        t0 = time.time()
        before, _ = last_run(agent)
        iss = pc("issue", "create", "-C", COMPANY, "--title", title, "--description", desc,
                 "--assignee-agent-id", agent, "--standalone")
        rec = {"task": t["id"], "kind": t["kind"], "role": t["role"], "issue": iss.get("identifier"), "attempts": 0}
        log("%s -> %s (%s)" % (t["id"], t["role"], rec["issue"]))
        task_deadline = min(deadline, t0 + t["minutes"] * 60)
        if t["kind"] == "goal":
            rid, status = wait_run(agent, before, task_deadline, log)
            rec["lead_run"] = status
            kids = []
            while time.time() < task_deadline:
                kids = children(COMPANY, iss["id"])
                if kids and all(k.get("status") in ("done", "blocked", "cancelled") for k in kids):
                    break
                time.sleep(15)
            rec["children"] = [{"title": k.get("title"), "status": k.get("status")} for k in kids]
            rec["status"] = issue(iss["id"]).get("status")
        else:
            for attempt in (1, 2):
                rec["attempts"] = attempt
                rid, status = wait_run(agent, before, task_deadline, log)
                st = issue(iss["id"]).get("status")
                log("  attempt %d: run %s, issue %s" % (attempt, status, st))
                if st == "done" or rid is None or time.time() > task_deadline - 60:
                    break
                before = rid
                pc("agent", "wake", agent, "-C", COMPANY, "--source", "assignment", "--trigger", "manual",
                   "--reason", "bench rework: gate failed")
            rec["status"] = issue(iss["id"]).get("status")
            if t["kind"] == "code":
                rec["tests_pass"] = sandbox_tests(args.dir, t["id"])[0] if "NotImplementedError" not in open(
                    os.path.join(args.dir, "tasks", t["id"] + ".py")).read() else False
        rec["seconds"] = round(time.time() - t0)
        records.append(rec)
        log("  -> %s in %ds" % (rec["status"], rec["seconds"]))

    result = {"minutes": args.minutes, "elapsed_min": round((time.time() - started) / 60, 1),
              "tasks": records, "score": score(args.dir)}
    if args.out:
        open(args.out, "w").write(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
    log("score: %s" % json.dumps(result["score"]["summary"]))
    print(json.dumps(result["score"], indent=2, ensure_ascii=False))


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("init")
    p.add_argument("dir")
    p.set_defaults(fn=cmd_init)
    p = sub.add_parser("score")
    p.add_argument("dir")
    p.add_argument("--out")
    p.set_defaults(fn=cmd_score)
    p = sub.add_parser("run")
    for k in ("dir", "company", "lead", "developer", "reviewer"):
        p.add_argument("--" + k, required=True)
    p.add_argument("--minutes", type=int, default=60)
    p.add_argument("--out")
    p.set_defaults(fn=cmd_run)
    args = ap.parse_args()
    args.fn(args)


if __name__ == "__main__":
    main()
