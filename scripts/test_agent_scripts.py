#!/usr/bin/env python3
"""Agent-side scripts guard: no machine-specific defaults, and a
failed sentinel report must keep the baseline for retry.

Run: python3 -m unittest scripts.test_agent_scripts (from repo
root) or python3 scripts/test_agent_scripts.py
"""
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

ROOT = os.path.dirname(os.path.abspath(__file__))


def load(name):
    spec = importlib.util.spec_from_file_location(
        name.replace("-", "_"), os.path.join(ROOT, name + ".py"))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class NoHardcodedDefaults(unittest.TestCase):
    def run_script(self, name, args, env_drop=()):
        env = {k: v for k, v in os.environ.items() if k not in env_drop}
        return subprocess.run(
            [sys.executable, os.path.join(ROOT, name + ".py"), *args],
            capture_output=True, text=True, env=env, timeout=30)

    def test_watchdog_requires_helper(self):
        r = self.run_script("stall-watchdog", [], env_drop=("MB_HELPER",))
        self.assertEqual(r.returncode, 2)
        self.assertIn("--mb-helper", r.stderr)

    def test_sentinel_requires_mb_url(self):
        r = self.run_script("mb-sentinel", ["--task", "t-1", "--dry-run"],
                            env_drop=("MB_URL",))
        self.assertEqual(r.returncode, 2)
        self.assertIn("--mb", r.stderr)

    def test_scripts_carry_no_author_paths(self):
        for name in ("stall-watchdog", "mb-sentinel"):
            src = open(os.path.join(ROOT, name + ".py")).read()
            self.assertNotIn("/home/", src, name)
            self.assertNotIn("10.0.0.1", src, name)


class SentinelBaselineRetry(unittest.TestCase):
    def test_failed_report_returns_none(self):
        sentinel = load("mb-sentinel")
        with tempfile.TemporaryDirectory() as d:
            f = os.path.join(d, "a.txt")
            open(f, "w").write("x")
            with mock.patch.object(
                    sentinel.urllib.request, "urlopen",
                    side_effect=OSError("down")):
                res = sentinel.report("http://mb.invalid", "tok", "t-1",
                                      [f], d, dry_run=False)
            self.assertIsNone(res)

    def test_once_keeps_state_on_failure_and_advances_on_success(self):
        sentinel = load("mb-sentinel")
        with tempfile.TemporaryDirectory() as d:
            state = os.path.join(d, "state.json")
            target = os.path.join(d, "a.txt")
            open(target, "w").write("x")
            # Baseline: first --once records state, reports nothing.
            argv = ["--dir", d, "--mb", "http://mb.invalid",
                    "--task", "t-1", "--once", "--state", state,
                    "--dry-run"]
            self.assertEqual(self._main(sentinel, argv), 0)
            base = self._load(state)
            open(target, "w").write("changed longer")
            os.utime(target, ns=(base[target] + 10**9,) * 2)
            # Failure: state must stay at the old baseline.
            with mock.patch.object(sentinel, "report", return_value=None):
                self.assertEqual(self._main(sentinel, argv), 1)
            self.assertEqual(self._load(state), base)
            # Success (dry-run report): baseline advances.
            self.assertEqual(self._main(sentinel, argv), 0)
            self.assertNotEqual(self._load(state), base)

    @staticmethod
    def _load(path):
        with open(path) as fh:
            return json.load(fh)

    @staticmethod
    def _main(sentinel, argv):
        with mock.patch.object(sys, "argv", ["mb-sentinel.py", *argv]):
            return sentinel.main()


if __name__ == "__main__":
    unittest.main()
