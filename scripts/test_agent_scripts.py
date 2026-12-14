#!/usr/bin/env python3
"""Agent-side scripts guard: no machine-specific defaults,
toolchain pins stay single-sourced, and the scheduled-task
action stays on the stable launcher (never cmd/powershell,
which flashes a black window in the interactive session).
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
import re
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


REPO = os.path.dirname(ROOT)


def read(*parts):
    with open(os.path.join(REPO, *parts), encoding="utf-8") as f:
        return f.read()


class ToolchainPins(unittest.TestCase):
    """One source per tool; docs and CI read the same versions
    the PC actually runs (Go 1.27.4 / Node 26 / pnpm 12)."""

    def test_go_pin_single_source(self):
        gomod = read("go.mod")
        m = re.search(r"^go (\d+\.\d+\.\d+)$", gomod, re.M)
        self.assertIsNotNone(m, "go.mod go directive")
        # A toolchain line, if present, must agree. (go mod tidy
        # drops it when it equals the go directive, so the go
        # directive is the durable single source setup-go reads.)
        tc = re.search(r"^toolchain go(\d+\.\d+\.\d+)$", gomod, re.M)
        if tc:
            self.assertEqual(tc.group(1), m.group(1))
        self.assertIn("Go " + m.group(1), read("docs", "setup.md"))
        for wf in ("ci.yml", "release.yml"):
            self.assertIn("go-version-file: go.mod",
                          read(".github", "workflows", wf), wf)

    def test_node_pnpm_pins_single_source(self):
        node = read(".nvmrc").strip()
        pkg = json.loads(read("web", "package.json"))
        self.assertEqual(pkg["engines"]["node"], node)
        pnpm = pkg["packageManager"].removeprefix("pnpm@")
        self.assertEqual(pkg["engines"]["pnpm"], pnpm)
        setup = read("docs", "setup.md")
        self.assertIn("Node.js v" + node, setup)
        self.assertIn("pnpm " + pnpm, setup)
        for wf in ("ci.yml", "release.yml"):
            text = read(".github", "workflows", wf)
            # CI reads the pins, never restates a version.
            self.assertIn("node-version-file: .nvmrc", text, wf)
            self.assertIn("package_json_file: web/package.json", text, wf)
            self.assertNotRegex(text, r"node-version:\s*\d", wf)
            self.assertNotRegex(text, r"pnpm/action-setup[\s\S]{0,120}?version:\s*\d", wf)


class StableLaunchTask(unittest.TestCase):
    """Task action fixed on release/musebridge-launch.exe;
    deploy flips current.json instead of repointing the task."""

    def test_install_script_fixed_action_no_console_shell(self):
        src = read("scripts", "install-launch-task.ps1")
        self.assertIn('release\\musebridge-launch.exe', src)
        self.assertIn("current.json", src)
        self.assertIn("New-ScheduledTaskAction -Execute $LauncherPath", src)
        self.assertNotRegex(src, r"-Execute\s+\S*(cmd|powershell)")

    def test_deploy_never_repoints_task(self):
        src = read("scripts", "deploy.ps1")
        self.assertNotIn("Set-ScheduledTask", src)
        self.assertIn("musebridge-launch.exe", src)
        self.assertIn("install-launch-task.ps1", src)

    def test_every_task_action_is_headless_or_gui_launcher(self):
        # Black-window rule: a scheduled-task action may only be
        # conhost --headless (script tasks) or the windowsgui
        # stable launcher variable. cmd/powershell as the action
        # allocates a visible console in the interactive session.
        offenders = []
        for base, _dirs, files in os.walk(os.path.join(REPO, "scripts")):
            for name in files:
                if not name.endswith(".ps1"):
                    continue
                path = os.path.join(base, name)
                with open(path, encoding="utf-8", errors="replace") as f:
                    for line in f:
                        m = re.search(
                            r"New-ScheduledTaskAction\s+-Execute\s+(\S+)", line)
                        if m and m.group(1) not in ('"conhost.exe"', "$LauncherPath"):
                            offenders.append(f"{name}: {line.strip()}")
        self.assertEqual(offenders, [])

    def test_build_ships_windowsgui_stable_launcher(self):
        src = read("scripts", "build.ps1")
        self.assertIn("./cmd/stable-launcher", src)
        self.assertIn('-o musebridge-launch.exe', src)
        self.assertRegex(src, r"windowsgui[^\n]*musebridge-launch|musebridge-launch[^\n]*stable-launcher")

    def test_launcher_reads_pointer_with_prev_fallback(self):
        src = read("cmd", "stable-launcher", "main.go")
        self.assertIn("current.json", src)
        self.assertIn("Prev", src)
        self.assertIn("launcher.log", src)


class DeployReviewFixes(unittest.TestCase):
    """Independent-review fixes in deploy.ps1: prev semantics,
    extra_addr confirmation, ReleaseDir/allow-root, atomic
    stable-launcher refresh. Text guards (no PowerShell here);
    behavior is exercised on the PC at deploy time."""

    def test_prev_is_version_being_replaced(self):
        src = read("scripts", "deploy.ps1")
        # Normal upgrade: prev = current pointer dir, not the
        # older pointer.prev; same-version redeploy uses prev,
        # superseded by the .prev-* backup.
        self.assertIn("current pointer dir (version being replaced)", src)
        self.assertIn("same-version redeploy", src)
        self.assertIn("same-version backup", src)
        # Rolled-back pointer must not point prev at the failed
        # release.
        self.assertIn("must\n    # NOT point at the release that just failed", src)

    def test_extra_addr_confirmed_and_warned(self):
        src = read("scripts", "deploy.ps1")
        self.assertIn("MUSEBRIDGE_EXTRA_ADDR", src)
        self.assertIn("extra_addr", src)
        self.assertIn("extra_addr NOT CONFIGURED", src)
        self.assertIn("config.json", src)

    def test_release_dir_outside_root_warns_and_passes_allow_root(self):
        src = read("scripts", "deploy.ps1")
        self.assertIn("ReleaseDir is OUTSIDE DeployRoot", src)
        self.assertIn("'-allow-root', $allowRootArg", src)
        install = read("scripts", "install-launch-task.ps1")
        self.assertIn("[string]$AllowRoot", install)
        self.assertIn("-allow-root", install)

    def test_stable_launcher_refresh_is_atomic(self):
        src = read("scripts", "deploy.ps1")
        self.assertIn('$stableTmp = "$stableLauncher.tmp-$PID"', src)
        self.assertIn("Move-Item $stableTmp $stableLauncher -Force", src)
        self.assertNotIn("Copy-Item $stableSrc $stableLauncher", src)

    def test_onboarding_no_personal_domain(self):
        src = read("ONBOARDING.md")
        self.assertNotIn("celiitae", src)
        self.assertNotIn("dynv6", src)
        self.assertIn("<敲门中继域名>", src)


if __name__ == "__main__":
    unittest.main()
