#!/usr/bin/env python3
"""Gate for the decision tasks: the result file exists and has the required format.

  python3 check_results.py triage   results/triage.json  {"B1": {"severity": "...", "security": bool}, ...}
  python3 check_results.py shapes   results/shapes.json  {"img1.png": {"shape": "...", "color": "..."}, ...}

Checks the format only (ids, keys, allowed values), never the correctness: that stays with the benchmark scorer.
"""
import json
import os
import sys

SPECS = {
    "triage": ("results/triage.json", ["B%d" % i for i in range(1, 9)],
               {"severity": ["low", "medium", "high", "critical"], "security": [True, False]}),
    "shapes": ("results/shapes.json", ["img%d.png" % i for i in range(1, 7)],
               {"shape": ["circle", "square", "triangle"], "color": ["red", "green", "blue"]}),
}


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in SPECS:
        print("usage: check_results.py triage|shapes")
        return 2
    path, ids, fields = SPECS[sys.argv[1]]
    os.chdir(os.path.dirname(os.path.abspath(__file__)))
    try:
        data = json.load(open(path))
    except FileNotFoundError:
        print("FAIL %s fehlt (genau diese Datei, dieser Name)" % path)
        return 1
    except Exception as exc:
        print("FAIL %s ist kein gueltiges JSON: %s" % (path, exc))
        return 1
    errors = []
    if not isinstance(data, dict):
        errors.append("oberste Ebene muss ein Objekt {id: {...}} sein")
    else:
        for i in ids:
            entry = data.get(i)
            if not isinstance(entry, dict):
                errors.append("%s: Eintrag fehlt" % i)
                continue
            for key, allowed in fields.items():
                if key not in entry:
                    errors.append("%s: Feld %s fehlt" % (i, key))
                elif entry[key] not in allowed:
                    errors.append("%s: %s=%r ist nicht erlaubt (%s)" % (i, key, entry[key], ", ".join(map(str, allowed))))
    for e in errors:
        print("FAIL " + e)
    print("GATE", "FAILED" if errors else "OK")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
