#!/usr/bin/env python3
"""Regression gate of the benchmark project (runs offline in the gate sandbox).

1. Every task module that is no longer a stub (no NotImplementedError left)
   passes its unit tests, so finishing one task cannot break another.
2. Result files that exist (results/*.json) are valid JSON.
3. Optional: tests/*.py match tests.sha256 (only when the file exists; with a
   pinned DockWeave baseline the daemon checks the tests itself).

Task-specific checks are separate issue-scoped gates in .paperclip/gates.json.
Exit 0 when everything holds, 1 otherwise.
"""
import glob
import hashlib
import json
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.abspath(__file__))
os.chdir(ROOT)
ok = True

want = {}
if os.path.exists("tests.sha256"):
    with open("tests.sha256") as fh:
        want = dict(line.split()[::-1] for line in fh if line.strip())
for path in sorted(glob.glob("tests/*.py")) if want else []:
    digest = hashlib.sha256(open(path, "rb").read()).hexdigest()
    if want.get(path) != digest:
        print("FAIL tests changed: %s (tests must not be edited)" % path)
        ok = False
for path in want:
    if not os.path.exists(path):
        print("FAIL test file missing: %s" % path)
        ok = False

for mod in sorted(glob.glob("tasks/*.py")):
    name = os.path.basename(mod)[:-3]
    if name == "__init__":
        continue
    if "NotImplementedError" in open(mod).read():
        print("skip %s (not started)" % name)
        continue
    p = subprocess.run([sys.executable, "-m", "unittest", "-q", "tests.test_%s" % name],
                       capture_output=True, text=True, timeout=60)
    if p.returncode == 0:
        print("PASS %s" % name)
    else:
        ok = False
        print("FAIL %s\n%s" % (name, "\n".join(p.stderr.strip().splitlines()[-25:])))

for path in sorted(glob.glob("results/*.json")):
    try:
        json.load(open(path))
        print("PASS %s is valid JSON" % path)
    except Exception as exc:
        ok = False
        print("FAIL %s: %s" % (path, exc))

print("GATE", "OK" if ok else "FAILED")
sys.exit(0 if ok else 1)
