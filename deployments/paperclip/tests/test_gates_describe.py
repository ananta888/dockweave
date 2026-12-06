"""Issue-scoped gates in gates.py: selection (same rule as the daemon) and the acceptance text."""
import json
import os
import subprocess
import tempfile
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


class DescribeTest(unittest.TestCase):
    def setUp(self):
        self.ws = tempfile.mkdtemp()
        os.makedirs(os.path.join(self.ws, ".paperclip"))
        with open(os.path.join(self.ws, ".paperclip", "gates.json"), "w") as fh:
            json.dump({"version": 1, "protected": ["tests/**"], "gates": [
                {"id": "lint", "when": "after_run", "command": "make lint"},
                {"id": "csv", "when": "after_run", "command": "python3 -m unittest tests.test_csvline",
                 "issues": {"title": "csvline"}},
                {"id": "pre", "when": "pre_run", "command": "true"},
            ]}, fh)

    def describe(self, title):
        env = dict(os.environ, DOCKWEAVE_ISSUE_TITLE=title)
        return subprocess.run(["python3", os.path.join(DIR, "gates.py"), "describe", self.ws],
                              capture_output=True, text=True, env=env, timeout=30).stdout

    def test_matching_issue_lists_scoped_gate(self):
        out = self.describe("Bench: implementiere tasks/csvline.py")
        self.assertIn("make lint", out)
        self.assertIn("tests.test_csvline", out)
        self.assertNotIn("pre", out.split("Abnahme")[1].split("Geschuetzte")[0].replace("pruefe", ""))
        self.assertIn("tests/**", out)

    def test_other_issue_skips_scoped_gate(self):
        out = self.describe("Bench: implementiere tasks/roman.py")
        self.assertIn("make lint", out)
        self.assertNotIn("tests.test_csvline", out)

    def test_no_config_no_text(self):
        empty = tempfile.mkdtemp()
        env = dict(os.environ, DOCKWEAVE_ISSUE_TITLE="x")
        out = subprocess.run(["python3", os.path.join(DIR, "gates.py"), "describe", empty],
                             capture_output=True, text=True, env=env, timeout=30).stdout
        self.assertEqual(out.strip(), "")


if __name__ == "__main__":
    unittest.main()
