#!/usr/bin/env python3
"""Agent-side scripts guard: no machine-specific defaults.
(The standalone sentinel script retired 2026-12-14; the MuseMesh
node's embedded sentinel is the only sentinel.)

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

    def test_scripts_carry_no_author_paths(self):
        for name in ("stall-watchdog",):
            src = open(os.path.join(ROOT, name + ".py")).read()
            self.assertNotIn("/home/", src, name)
            self.assertNotIn("10.0.0.1", src, name)


if __name__ == "__main__":
    unittest.main()
