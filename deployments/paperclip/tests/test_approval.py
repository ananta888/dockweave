"""approval.py: the configurable human-in-the-loop step before a parent closes.

No real Paperclip or DockWeave calls: ask_agent/api/record/existing_approval are
replaced, and update/interaction are simple recorders.
"""
import importlib.util
import os
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("approval", os.path.join(DIR, "approval.py"))
ap = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ap)

ISSUE = {"id": "i1", "identifier": "T-1", "title": "Goal", "description": "build it", "companyId": "c1"}
KIDS = [{"identifier": "T-2", "title": "part", "status": "done"}]
WS = "/ws"


class Recorder:
    def __init__(self):
        self.updates, self.interactions = [], []

    def update(self, status, comment):
        self.updates.append((status, comment))

    def interaction(self, action, title):
        self.interactions.append(action)
        return {"interactions": []}


class ApprovalTest(unittest.TestCase):
    def setUp(self):
        self.r = Recorder()
        self.recorded = []
        ap.existing_approval = lambda issue_id: None
        ap.record = lambda issue_id, via, approver, ws, note: (self.recorded.append((via, approver, ws)) or (True, ""))
        ap.api = lambda method, path, body=None: {"defaultResponsibleUserId": "board-user"} if method == "GET" else {}

    def decide(self, cfg, issue=ISSUE):
        return ap.decide(issue, KIDS, cfg, WS, self.r.update, self.r.interaction)

    def test_not_required_closes_directly(self):
        self.assertEqual(self.decide({})[0], "OK")
        self.assertEqual(self.r.updates, [])

    def test_existing_approval_counts(self):
        ap.existing_approval = lambda issue_id: {"actor": "agent:boss", "via": "agent"}
        outcome, text = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "OK")
        self.assertIn("agent:boss", text)

    def test_agent_approve_is_recorded_with_its_way(self):
        ap.ask_agent = lambda agent, prompt: "APPROVAL: APPROVE\nREASON: done well"
        outcome, text = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "OK")
        self.assertEqual(self.recorded, [("agent", "boss", WS)])
        self.assertIn("done well", text)

    def test_agent_reject_returns_to_the_worker(self):
        ap.ask_agent = lambda agent, prompt: "APPROVAL: REJECT\nREASON: tests missing"
        outcome, _ = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "WAIT")
        self.assertEqual(self.recorded, [])
        self.assertEqual(self.r.updates, [("in_progress", "Freigabe abgelehnt von Agent boss: tests missing")])

    def test_agent_answer_without_verdict_counts_as_reject(self):
        ap.ask_agent = lambda agent, prompt: "looks fine to me"
        outcome, _ = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "WAIT")
        self.assertIn("in_progress", [s for s, _ in self.r.updates])

    def test_unreachable_agent_waits(self):
        def boom(agent, prompt):
            raise RuntimeError("socket down")
        ap.ask_agent = boom
        outcome, text = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "WAIT")
        self.assertIn("socket down", text)

    def test_agent_approval_that_cannot_be_saved_waits(self):
        ap.ask_agent = lambda agent, prompt: "APPROVAL: APPROVE"
        ap.record = lambda *a: (False, "forbidden")
        outcome, _ = self.decide({"human_approval": {"required": True, "by": "agent", "agent": "boss"}})
        self.assertEqual(outcome, "WAIT")
        self.assertIn("forbidden", self.r.updates[-1][1])

    def test_paperclip_approved_stage_is_mirrored(self):
        issue = dict(ISSUE, status="done", executionPolicy={"stages": [{"type": "approval"}]},
                     executionState={"lastDecisionOutcome": "approved"})
        outcome, _ = self.decide({"human_approval": {"required": True, "by": "paperclip"}}, issue)
        self.assertEqual(outcome, "OK")
        self.assertEqual(self.recorded, [("paperclip", "board", WS)])

    def test_paperclip_without_stage_adds_it_and_hands_over(self):
        calls = []
        ap.api = lambda method, path, body=None: (calls.append((method, path, body)) or {})
        outcome, text = self.decide({"human_approval": {"required": True, "by": "paperclip",
                                                        "paperclip": "pc-7"}})
        self.assertEqual(outcome, "STAGE")
        self.assertIn("pc-7", text)
        method, path, body = calls[0]
        self.assertEqual((method, path), ("PATCH", "/api/issues/i1"))
        stage = body["executionPolicy"]["stages"][0]
        self.assertEqual(stage, {"type": "approval", "participants": [{"type": "agent", "agentId": "pc-7"}]})

    def test_human_request_is_raised_once(self):
        outcome, _ = self.decide({"human_approval": {"required": True}})
        self.assertEqual(outcome, "WAIT")
        self.assertEqual(self.r.interactions, ["status", "human-request"])
        self.assertIn("in_review", [s for s, _ in self.r.updates])

    def test_pending_human_request_is_not_duplicated(self):
        def interaction(action, title):
            self.r.interactions.append(action)
            return {"interactions": [{"state": "pending"}]}
        ap.decide(ISSUE, KIDS, {"human_approval": {"required": True}}, WS, self.r.update, interaction)
        self.assertEqual(self.r.interactions, ["status"])

    def test_accepted_board_decision_counts_when_configured(self):
        def interaction(action, title):
            self.r.interactions.append(action)
            return {"interactions": [{"state": "accepted"}]}
        cfg = {"human_approval": {"required": True, "accept_paperclip": True}}
        outcome, _ = ap.decide(ISSUE, KIDS, cfg, WS, self.r.update, interaction)
        self.assertEqual(outcome, "OK")
        self.assertEqual(self.recorded, [("paperclip", "board", WS)])

    def test_accepted_board_decision_does_not_count_by_default(self):
        def interaction(action, title):
            self.r.interactions.append(action)
            return {"interactions": [{"state": "accepted"}]}
        outcome, _ = ap.decide(ISSUE, KIDS, {"human_approval": {"required": True}}, WS, self.r.update, interaction)
        self.assertEqual(outcome, "WAIT")

    def test_parse_decision_uses_the_last_verdict(self):
        self.assertEqual(ap.parse_decision("APPROVAL: REJECT\nAPPROVAL: APPROVE\nREASON: ok"), ("APPROVE", "ok"))
        self.assertEqual(ap.parse_decision("no verdict"), ("", ""))

    def test_propagate_none_keeps_the_request_local(self):
        outcome, _ = self.decide({"human_approval": {"required": True, "propagate": "none"}})
        self.assertEqual(outcome, "WAIT")
        self.assertEqual(self.r.interactions, [])
        self.assertIn("dockweave gate approve", self.r.updates[-1][1])
