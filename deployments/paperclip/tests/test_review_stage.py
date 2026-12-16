"""review-stage.py: Paperclip review stages set and decided by DockWeave (no real Paperclip)."""
import importlib.util
import json
import os
import tempfile
import types
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("review_stage", os.path.join(DIR, "review-stage.py"))
rs = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rs)

REVIEWER, EXECUTOR, ME = "r-1", "e-1", "r-1"


class FakeAPI:
    def __init__(self, issues):
        self.issues = issues
        self.patches = []

    def __call__(self, method, path, body=None):
        if method == "GET" and path.startswith("/api/issues/") and path.endswith("/comments"):
            return [{"body": "implemented slugify"}]
        if method == "GET" and path.startswith("/api/issues/"):
            return self.issues[path.split("/")[3]]
        if method == "PATCH":
            self.patches.append((path, body))
            return {}
        if method == "GET" and "/issues?" in path:
            # like Paperclip: list rows without executionState
            return [{k: v for k, v in i.items() if k != "executionState"} for i in self.issues.values()]
        if method == "GET" and path == "/api/agents/me":
            return {"id": ME, "companyId": "c"}
        raise AssertionError((method, path))


class ReviewStageTest(unittest.TestCase):
    def setUp(self):
        self.ws = tempfile.mkdtemp()
        os.makedirs(os.path.join(self.ws, ".paperclip"))
        self.roles = os.path.join(self.ws, "roles.json")
        with open(self.roles, "w") as fh:
            json.dump({"developer": EXECUTOR, "_reviewer": REVIEWER}, fh)
        os.environ["DOCKWEAVE_PAPERCLIP_ROLES"] = self.roles
        os.environ["PAPERCLIP_COMPANY_ID"] = "c"
        rs.ME = ME

    def gates(self, review):
        with open(os.path.join(self.ws, ".paperclip", "gates.json"), "w") as fh:
            json.dump({"version": 1, "review": review, "gates": []}, fh)

    def test_ensure_sets_review_stage_from_roles(self):
        self.gates({"required": True})
        api = FakeAPI({"i1": {"id": "i1", "assigneeAgentId": EXECUTOR}})
        rs.api = api
        self.assertTrue(rs.ensure("i1", self.ws).startswith("OK"))
        path, body = api.patches[0]
        self.assertEqual(path, "/api/issues/i1")
        self.assertEqual(body["executionPolicy"]["stages"][0]["participants"][0]["agentId"], REVIEWER)

    def test_ensure_keeps_existing_policy_and_skips(self):
        self.gates({"required": True})
        rs.api = FakeAPI({"i1": {"id": "i1", "assigneeAgentId": EXECUTOR, "executionPolicy": {"stages": []}}})
        self.assertTrue(rs.ensure("i1", self.ws).startswith("KEEP"))
        self.gates({"required": False})
        self.assertTrue(rs.ensure("i1", self.ws).startswith("SKIP"))
        self.gates({"required": True, "mode": "child"})
        self.assertTrue(rs.ensure("i1", self.ws).startswith("SKIP"))

    def test_ensure_never_reviews_the_reviewer_itself(self):
        self.gates({"required": True})
        api = FakeAPI({"i1": {"id": "i1", "assigneeAgentId": REVIEWER}})
        rs.api = api
        self.assertTrue(rs.ensure("i1", self.ws).startswith("SKIP"))
        self.assertEqual(api.patches, [])

    def test_ensure_without_reviewer_is_an_error(self):
        self.gates({"required": True})
        with open(self.roles, "w") as fh:
            json.dump({"developer": EXECUTOR}, fh)
        rs.api = FakeAPI({"i1": {"id": "i1", "assigneeAgentId": EXECUTOR}})
        self.assertTrue(rs.ensure("i1", self.ws).startswith("ERR"))

    def test_find_pending_stage_for_me(self):
        pending = {"status": "pending", "currentStageType": "review", "currentParticipant": {"type": "agent", "agentId": ME}}
        rs.api = FakeAPI({
            "a": {"id": "a", "identifier": "T-1", "title": "other", "status": "in_review",
                  "executionState": {**pending, "currentParticipant": {"type": "agent", "agentId": "x"}}},
            "b": {"id": "b", "identifier": "T-2", "title": "slugify", "status": "blocked", "executionState": pending},
        })
        line = rs.find().split("\t")
        self.assertEqual(line[:3], ["REVIEW", "b", "T-2"])
        rs.api = FakeAPI({"a": {"id": "a", "status": "in_review", "executionState": {"status": "completed"}}})
        self.assertEqual(rs.find(), "NONE")

    def test_brief_contains_contract_and_comments(self):
        rs.api = FakeAPI({"b": {"id": "b", "identifier": "T-2", "title": "slugify", "description": "spec",
                                "executionState": {"currentStageType": "review"}}})
        text = rs.brief("b")
        self.assertIn("Review-Auftrag (review-Stufe) fuer T-2: slugify", text)
        self.assertIn("implemented slugify", text)
        self.assertIn("VERDICT: PASS", text)

    def test_decide_maps_verdict_to_status(self):
        calls = []

        def fake_run(cmd, **kw):
            calls.append(cmd)
            return types.SimpleNamespace(returncode=0, stdout=json.dumps({"status": "done", "executionState": {"status": "completed"}}), stderr="")
        orig = rs.subprocess.run
        rs.subprocess.run = fake_run
        try:
            self.assertTrue(rs.decide("b", "PASS", "ok").startswith("OK"))
            self.assertTrue(rs.decide("b", "FAIL", "tests fehlen").startswith("OK"))
        finally:
            rs.subprocess.run = orig
        self.assertEqual(calls[0][calls[0].index("--status") + 1], "done")
        self.assertEqual(calls[1][calls[1].index("--status") + 1], "in_progress")


    def test_ensure_cross_review_map_uses_complementary_reviewer(self):
        self.gates({"required": True})
        with open(self.roles, "w") as fh:
            json.dump({
                "developer": "dev-ds", "developer-qwen": "dev-qw",
                "reviewer": "rev-qwen", "reviewer-deepseek": "rev-ds",
                "_reviewer": "rev-qwen",
                "_review_map": {"dev-ds": "rev-qwen", "dev-qw": "rev-ds"},
            }, fh)
        rs.api = FakeAPI({"i1": {"id": "i1", "assigneeAgentId": "dev-ds"},
                          "i2": {"id": "i2", "assigneeAgentId": "dev-qw"}})
        self.assertTrue(rs.ensure("i1", self.ws).startswith("OK"))
        self.assertTrue(rs.ensure("i2", self.ws).startswith("OK"))
        self.assertEqual(rs.api.patches[0][1]["executionPolicy"]["stages"][0]["participants"][0]["agentId"], "rev-qwen")
        self.assertEqual(rs.api.patches[1][1]["executionPolicy"]["stages"][0]["participants"][0]["agentId"], "rev-ds")

    def test_decide_escalates_after_max_review_rounds(self):
        with open(self.roles, "w") as fh:
            json.dump({
                "developer": EXECUTOR, "reviewer": REVIEWER, "_reviewer": REVIEWER,
                "_lead": "lead-1", "_max_review_rounds": 2,
            }, fh)
        class CommentsAPI(FakeAPI):
            def __call__(self, method, path, body=None):
                if method == "GET" and path.endswith("/comments"):
                    return [{"body": "VERDICT: FAIL\nREASON: tests fehlen", "authorAgentId": REVIEWER}]
                if method == "GET" and path.startswith("/api/issues/"):
                    return {"id": "b", "companyId": "c", "assigneeAgentId": EXECUTOR}
                return super().__call__(method, path, body)
        calls = []
        def fake_run(cmd, **kw):
            calls.append(cmd)
            return types.SimpleNamespace(returncode=0, stdout=json.dumps({"status": "in_progress"}), stderr="")
        rs.api = CommentsAPI({})
        orig = rs.subprocess.run
        rs.subprocess.run = fake_run
        try:
            res = rs.decide("b", "FAIL", "nochmal fehlgeschlagen")
        finally:
            rs.subprocess.run = orig
        self.assertTrue(res.startswith("ESCALATED"), res)
        updates = [c for c in calls if c[:3] == [rs.CLI, "issue", "update"]]
        self.assertTrue(any("--assignee-agent-id" in c and "lead-1" in c for c in updates), updates)
        wakes = [c for c in calls if c[:3] == [rs.CLI, "agent", "wake"]]
        self.assertTrue(any("lead-1" in c for c in wakes), wakes)


if __name__ == "__main__":
    unittest.main()
