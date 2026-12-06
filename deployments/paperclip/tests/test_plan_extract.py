"""plan-extract.py: robustly pull the Lead's JSON plan out of a model answer,
including the raw line-wrap newlines the local model sometimes emits."""
import importlib.util
import json
import os
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("plan_extract", os.path.join(DIR, "plan-extract.py"))
pe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pe)


class PlanExtractTest(unittest.TestCase):
    def test_fenced_json(self):
        raw = '```json\n{"tasks":[{"title":"a","role":"developer"}]}\n```'
        self.assertEqual(pe.fenced(raw)["tasks"][0]["title"], "a")

    def test_bare_json(self):
        raw = 'some prose\n{"tasks":[{"title":"b","role":"reviewer"}]}\ntrailing'
        self.assertEqual(pe.bare(raw)["tasks"][0]["role"], "reviewer")

    def test_bare_json_with_raw_line_wrap_newlines(self):
        # The local model wraps long string values with literal newlines; the
        # object must still be extracted (newlines collapsed to spaces).
        raw = ('{"tasks":[{"title":"Struktur analysieren",'
               '"description":"Analysiere die Projektstruktur von /'
               '\nworkspace/ananta inkl. Kern-Architektur (Hub-Worker)","role":"developer"}]}')
        plan = pe.bare(raw)
        self.assertIsNotNone(plan, "wrapped JSON was not extracted")
        self.assertEqual(plan["tasks"][0]["title"], "Struktur analysieren")
        self.assertIn("workspace/ananta", plan["tasks"][0]["description"])

    def test_main_prints_compact_plan(self):
        import io
        import sys
        raw = '{"tasks":[{"title":"x","role":"developer","depends_on":[]}]}'
        old = sys.stdout
        sys.stdout = io.StringIO()
        try:
            sys.stdin = io.StringIO(raw)
            self.assertEqual(pe.main(), 0)
            out = sys.stdout.getvalue()
        finally:
            sys.stdout = old
        self.assertEqual(json.loads(out)["tasks"][0]["title"], "x")


if __name__ == "__main__":
    unittest.main()
