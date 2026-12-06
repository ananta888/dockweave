"""plan-delegate.py: child creation, and the dangling-workspace reset+retry."""
import importlib.util
import io
import json
import os
import sys
import tempfile
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("plan_delegate", os.path.join(DIR, "plan-delegate.py"))
pd = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pd)

PARENT = "b41ec874-0401-4460-b031-7738db0fb654"
COMPANY = "co-1"


class PlanDelegateTest(unittest.TestCase):
    def setUp(self):
        self.roles = os.path.join(tempfile.mkdtemp(), "roles.json")
        with open(self.roles, "w") as fh:
            json.dump({"developer": "ag-dev", "reviewer": "ag-rev"}, fh)
        self.api_calls = []
        self.create_calls = 0
        self.fail_first_create = False
        pd.KEY = "test-key"  # reset_parent_workspace requires an API key

    def fake_run(self, args):
        if args[0:2] == ["issue", "list"]:
            return subprocess_result(json.dumps([]), 0)
        if args[0:2] == ["issue", "get"]:
            return subprocess_result(json.dumps({"workspaceBindingRevision": 1}), 0)
        if args[0:2] == ["issue", "create"]:
            self.create_calls += 1
            if self.fail_first_create and self.create_calls == 1:
                return subprocess_result("API error 404: Workspace is unavailable or inaccessible", 1)
            return subprocess_result(json.dumps({"id": "child-1", "identifier": "LOK-30"}), 0)
        if args[0:2] == ["issue", "comment"] or args[0:2] == ["issue", "comments"]:
            return subprocess_result("", 0)
        return subprocess_result("", 0)

    def fake_api(self, method, path, payload):
        self.api_calls.append((method, path, payload))
        return {}

    def run_main(self, plan):
        old_argv = sys.argv
        old_stdin = sys.stdin
        old_out = sys.stdout
        sys.argv = ["plan-delegate.py", self.roles, COMPANY, PARENT, "", "", "/workspace/ananta"]
        sys.stdin = io.StringIO(json.dumps(plan))
        sys.stdout = io.StringIO()
        try:
            pd.run = self.fake_run
            pd.api = self.fake_api
            rc = pd.main()
            out = sys.stdout.getvalue()
        finally:
            sys.argv = old_argv
            sys.stdin = old_stdin
            sys.stdout = old_out
        return rc, out

    def test_child_created(self):
        rc, out = self.run_main({"tasks": [{"title": "A", "role": "developer"}]})
        self.assertEqual(rc, 0)
        self.assertIn("CHILD", out)

    def test_dangling_workspace_resets_and_retries(self):
        self.fail_first_create = True
        rc, out = self.run_main({"tasks": [{"title": "A", "role": "developer"}]})
        self.assertEqual(rc, 0)
        self.assertEqual(self.create_calls, 2, "create should have been retried once")
        self.assertIn("CHILD", out)
        self.assertTrue(any(m == "PUT" and path == "/api/issues/" + PARENT + "/workspace"
                            and payload["selection"] == {"kind": "task_directory"}
                            for m, path, payload in self.api_calls),
                        "parent workspace was not reset: %r" % self.api_calls)


def subprocess_result(stdout, returncode):
    class R:
        pass

    r = R()
    r.stdout = stdout
    r.stderr = ""
    r.returncode = returncode
    return r


if __name__ == "__main__":
    unittest.main()
