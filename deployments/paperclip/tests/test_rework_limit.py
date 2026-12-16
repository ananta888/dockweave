"""paperclip-gate.py rework round limit: after max FAIL rounds escalate to Lead."""
import importlib.util
import json
import os
import tempfile
import types
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("paperclip_gate", os.path.join(DIR, "paperclip-gate.py"))
pg = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pg)


class ReworkLimitTest(unittest.TestCase):
    def setUp(self):
        self.ws = tempfile.mkdtemp()
        self.roles = os.path.join(self.ws, "roles.json")
        with open(self.roles, "w") as fh:
            json.dump({"_lead": "lead-1", "developer": "dev-1", "_max_review_rounds": 2}, fh)
        os.environ["DOCKWEAVE_PAPERCLIP_ROLES"] = self.roles

    def test_rework_escalates_after_limit(self):
        calls = []

        def fake_cli(args):
            calls.append(args)
            if args[:2] == ["issue", "list"]:
                items = [
                    {"id": "r1", "parentId": "p1", "title": "Rework: Aufgabe"},
                    {"id": "r2", "parentId": "p1", "title": "Rework: Aufgabe"},
                ]
                return types.SimpleNamespace(returncode=0, stdout=json.dumps(items), stderr="")
            if args[:2] == ["issue", "get"]:
                # Review issue and its dependency source
                ident = args[2]
                if ident == "rev":
                    return types.SimpleNamespace(returncode=0, stdout=json.dumps({
                        "id": "rev", "title": "Aufgabe", "parentId": "p1", "companyId": "c1",
                        "description": "DEPENDS_ON: src-1"}), stderr="")
                return types.SimpleNamespace(returncode=0, stdout=json.dumps({"id": ident, "assigneeAgentId": "dev-1"}), stderr="")
            if args[:2] == ["issue", "create"]:
                return types.SimpleNamespace(returncode=0, stdout=json.dumps({"id": "esc-1", "identifier": "C-9"}), stderr="")
            return types.SimpleNamespace(returncode=0, stdout="{}", stderr="")

        orig = pg.cli
        pg.cli = fake_cli
        try:
            out = pg.rework("rev", "zweiter FAIL")
        finally:
            pg.cli = orig
        self.assertTrue(out.get("ok") and out.get("escalated"), out)
        self.assertEqual(out.get("assignee"), "lead-1")
        create = [c for c in calls if c[:2] == ["issue", "create"]][0]
        self.assertIn("Eskalation Review-Rundenlimit", create[create.index("--title") + 1])
        self.assertIn("lead-1", create)


if __name__ == "__main__":
    unittest.main()
