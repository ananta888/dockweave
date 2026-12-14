"""gates.py run: fail-closed for required gates, skip only when none apply."""
import json
import os
import subprocess
import tempfile
import unittest

DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GATES = os.path.join(DIR, "gates.py")


class RunGatesTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.ws = self._tmp.name
        os.makedirs(os.path.join(self.ws, ".paperclip"))

    def write_gates(self, gates):
        with open(os.path.join(self.ws, ".paperclip", "gates.json"), "w") as fh:
            json.dump({"version": 1, "gates": gates}, fh)

    def fake_cli(self, script):
        path = os.path.join(self.ws, "dockweave")
        with open(path, "w") as fh:
            fh.write("#!/bin/sh\n" + script)
        os.chmod(path, 0o755)
        return path

    def run_gates(self, cli, *extra_env, phases="after_run,post_run", title=""):
        env = dict(os.environ)
        env.pop("DOCKWEAVE_GATE_HOST_FALLBACK", None)
        for key, value in extra_env:
            env[key] = value
        env.update(DOCKWEAVE_CLI=cli, DOCKWEAVE_ISSUE_TITLE=title)
        return subprocess.run(
            ["python3", GATES, "run", self.ws, "--phase", phases],
            capture_output=True, text=True, env=env, timeout=30,
        )

    def test_no_config_skips_without_calling_runner(self):
        log = os.path.join(self.ws, "calls")
        cli = self.fake_cli('echo called >> "%s"\nexit 1\n' % log)
        p = self.run_gates(cli)
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertTrue(out["ok"], out)
        self.assertTrue(out["skipped"], out)
        self.assertEqual(out["results"], [])
        self.assertFalse(os.path.exists(log), "runner must not be called when no gates apply")

    def test_no_applicable_issue_scoped_gate_skips(self):
        self.write_gates([
            {"id": "csv", "when": "after_run", "command": "true",
             "issues": {"title": "csvline"}},
        ])
        cli = self.fake_cli("exit 1\n")
        p = self.run_gates(cli, title="Roman numerals")
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertTrue(out["ok"] and out["skipped"], out)

    def test_required_gate_with_local_runner_error_is_fail_closed(self):
        self.write_gates([{"id": "unit", "when": "after_run", "command": "true"}])
        cli = self.fake_cli(
            "echo 'Error: internal: gates for local agents are not implemented; "
            "refusing fail-closed (agent ink-reviewer)' >&2\nexit 1\n"
        )
        p = self.run_gates(cli)
        self.assertEqual(p.returncode, 1, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertFalse(out["ok"], out)
        self.assertFalse(out["skipped"], out)
        self.assertEqual(out["results"][0]["id"], "gate-runner")
        self.assertIn("not implemented", out["results"][0]["output"])

    def test_required_gate_with_missing_runner_is_fail_closed(self):
        self.write_gates([{"id": "unit", "when": "after_run", "command": "true"}])
        cli = os.path.join(self.ws, "does-not-exist")
        p = self.run_gates(cli)
        self.assertEqual(p.returncode, 1, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertFalse(out["ok"], out)
        self.assertFalse(out["skipped"], out)
        self.assertEqual(out["results"][0]["id"], "gate-runner")

    def test_required_gate_with_runner_failure_is_fail_closed(self):
        self.write_gates([{"id": "unit", "when": "after_run", "command": "true"}])
        cli = self.fake_cli("echo 'gate runner error' >&2\nexit 2\n")
        p = self.run_gates(cli)
        self.assertEqual(p.returncode, 1, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertFalse(out["ok"], out)
        self.assertFalse(out["skipped"], out)
        self.assertIn("gate runner error", out["results"][0]["output"])

    def test_invalid_config_is_fail_closed(self):
        with open(os.path.join(self.ws, ".paperclip", "gates.json"), "w") as fh:
            fh.write("{not json")
        cli = self.fake_cli("exit 0\n")
        p = self.run_gates(cli)
        self.assertEqual(p.returncode, 1, p.stdout + p.stderr)
        out = json.loads(p.stdout)
        self.assertFalse(out["ok"], out)
        self.assertFalse(out["skipped"], out)
        self.assertEqual(out["results"][0]["id"], "config")


if __name__ == "__main__":
    unittest.main()
