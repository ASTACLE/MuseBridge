#!/usr/bin/env python3
"""第 9.1b 步自测脚本（只用 Python 标准库，不用 pytest 也能跑）。

用法（仓库根目录）：
  python3 tests/test_probes.py
  python3 -m pytest tests/          # 有 pytest 时也能这样跑

测三层，不碰真实 PC、不碰真实 1MCP：
  1. 每个探针模块：拿假客户端测 ok / fail / skip / 超时四种结果；
  2. 缓存：第一次测、第二次直接给缓存、?refresh 再测；
  3. HTTP：真起一个服务（随机端口），GET /、/api/status、/api/tools、
     /api/activity、/static/ 白名单、404、POST 405 都走一遍。
另外每个探针模块还会以子进程单独跑一次，确认“每个单独能跑”。
"""
import http.client
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "server"))

from api import load_tools, make_handler  # noqa: E402
from cache import StatusCache  # noqa: E402
from config import Config, load_config  # noqa: E402
from probes import run_all_probes  # noqa: E402
from probes.common import ProbeContext, make_context  # noqa: E402
from probes.mcp import probe_1mcp  # noqa: E402
from probes.muselink import probe_muselink  # noqa: E402
from probes.ssh import probe_ssh  # noqa: E402
from probes.tailscale import probe_tailscale  # noqa: E402
from probes.tasks import probe_tasks  # noqa: E402
from probes.watchdog import probe_watchdog  # noqa: E402

FAKE_MCP_OK = 'import json; print(json.dumps({"result": {"tools": [{"name": "t%d" % i} for i in range(77)]}}))'
FAKE_MCP_FEW = 'import json; print(json.dumps({"result": {"tools": [{"name": "t%d" % i} for i in range(3)]}}))'
FAKE_MCP_SLOW = 'import time; time.sleep(5)'
FAKE_TAILSCALE_OK = ('import json; print(json.dumps({"count": 2, "devices": '
                     '[{"authorized": True}, {"authorized": True}]}))')
FAKE_TAILSCALE_ONE = ('import json; print(json.dumps({"count": 1, "devices": '
                      '[{"authorized": True}]}))')


def _write(path, text, executable=False):
    path.write_text(text, encoding="utf-8")
    if executable:
        path.chmod(0o755)
    return path


def _fake_ctx(tmp, timeout=60):
    """一套全绿的假客户端上下文。

    假 pc-ssh.sh 按收到的命令回不同的假输出（和真脚本的口径一致）：
    查计划任务回两行 Ready、读 watchdog.log 回“最近一条|5”、
    查 MuseLink 回 cleaned，其它回一个主机名。
    """
    mcp = _write(tmp / "mcp.py", FAKE_MCP_OK)
    ts = _write(tmp / "tailscale.py", FAKE_TAILSCALE_OK)
    ssh_script = ("#!/bin/bash\n"
                  "case \"$1\" in\n"
                  "  *Get-ScheduledTask\\ 1MCP-Lab*) printf '1MCP-Lab Ready\\n1MCP-Watchdog Ready\\n' ;;\n"
                  "  *watchdog.log*) echo '2026-12-07 14:13:23 started|5' ;;\n"
                  "  *MuseLink*) echo cleaned ;;\n"
                  "  *) echo fakehost ;;\n"
                  "esac\n")
    ssh = _write(tmp / "pc-ssh.sh", ssh_script, executable=True)
    return ProbeContext(mcp_client=mcp, tailscale_client=ts, pc_ssh=ssh,
                        probe_timeout_seconds=timeout)


class TestConfig(unittest.TestCase):
    def test_defaults_from_config_json(self):
        cfg = load_config()
        self.assertEqual(cfg.host, "127.0.0.1")
        self.assertEqual(cfg.port, 18080)
        self.assertEqual(cfg.cache_ttl_seconds, 300)
        self.assertEqual(cfg.probe_timeout_seconds, 60)
        self.assertEqual(cfg.expected_tool_count, 77)
        self.assertEqual(cfg.expected_allowlist_count, 49)

    def test_env_overrides_port(self):
        old = os.environ.get("PORT")
        os.environ["PORT"] = "18081"
        try:
            self.assertEqual(load_config().port, 18081)
        finally:
            if old is None:
                del os.environ["PORT"]
            else:
                os.environ["PORT"] = old

    def test_missing_config_file_falls_back_to_defaults(self):
        cfg = load_config(path="/nonexistent/config.json")
        self.assertEqual(cfg.port, 18080)
        self.assertEqual(cfg.probe_timeout_seconds, 60)


class TestProbes(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    def test_1mcp_ok(self):
        self.assertTrue(probe_1mcp(_fake_ctx(self.tmp))["ok"])

    def test_1mcp_fail_when_too_few_tools(self):
        ctx = _fake_ctx(self.tmp)
        ctx.mcp_client = _write(self.tmp / "mcp-few.py", FAKE_MCP_FEW)
        r = probe_1mcp(ctx)
        self.assertFalse(r["ok"])
        self.assertIn("3 个工具", r["detail"])

    def test_1mcp_skip_when_client_missing(self):
        ctx = _fake_ctx(self.tmp)
        ctx.mcp_client = self.tmp / "no-such-client.py"
        r = probe_1mcp(ctx)
        self.assertIsNone(r["ok"])
        self.assertEqual(r["status"], "skip")

    def test_1mcp_fail_on_timeout(self):
        ctx = _fake_ctx(self.tmp, timeout=1)
        ctx.mcp_client = _write(self.tmp / "mcp-slow.py", FAKE_MCP_SLOW)
        r = probe_1mcp(ctx)
        self.assertFalse(r["ok"])
        self.assertIn("超时", r["detail"])

    def test_tailscale_ok_and_fail(self):
        self.assertTrue(probe_tailscale(_fake_ctx(self.tmp))["ok"])
        ctx = _fake_ctx(self.tmp)
        ctx.tailscale_client = _write(self.tmp / "ts-one.py", FAKE_TAILSCALE_ONE)
        self.assertFalse(probe_tailscale(ctx)["ok"])

    def test_ssh_ok_returns_pc_ok_too(self):
        ssh, pc = probe_ssh(_fake_ctx(self.tmp))
        self.assertTrue(ssh["ok"])
        self.assertTrue(pc["ok"])

    def test_ssh_fail_when_script_errors(self):
        ctx = _fake_ctx(self.tmp)
        ctx.pc_ssh = _write(self.tmp / "bad.sh", "#!/bin/bash\nexit 1\n",
                            executable=True)
        ssh, pc = probe_ssh(ctx)
        self.assertFalse(ssh["ok"])
        self.assertFalse(pc["ok"])

    def test_tasks_ok_needs_two_ready(self):
        ctx = _fake_ctx(self.tmp)
        ctx.pc_ssh = _write(self.tmp / "tasks.sh",
                            "#!/bin/bash\nprintf '1MCP-Lab Ready\\n1MCP-Watchdog Ready\\n'\n",
                            executable=True)
        self.assertTrue(probe_tasks(ctx)["ok"])
        ctx.pc_ssh = _write(self.tmp / "tasks1.sh",
                            "#!/bin/bash\nprintf '1MCP-Lab Ready\\n'\n",
                            executable=True)
        self.assertFalse(probe_tasks(ctx)["ok"])

    def test_watchdog_ok_and_empty(self):
        ctx = _fake_ctx(self.tmp)
        ctx.pc_ssh = _write(self.tmp / "wd.sh",
                            "#!/bin/bash\necho '2026-12-07 14:13:23 started|5'\n",
                            executable=True)
        r = probe_watchdog(ctx)
        self.assertTrue(r["ok"])
        self.assertIn("5 条", r["detail"])
        ctx.pc_ssh = _write(self.tmp / "wd-empty.sh",
                            "#!/bin/bash\necho '|0'\n", executable=True)
        self.assertFalse(probe_watchdog(ctx)["ok"])

    def test_muselink_cleaned_and_present(self):
        ctx = _fake_ctx(self.tmp)
        ctx.pc_ssh = _write(self.tmp / "ml.sh", "#!/bin/bash\necho cleaned\n",
                            executable=True)
        self.assertTrue(probe_muselink(ctx)["ok"])
        ctx.pc_ssh = _write(self.tmp / "ml2.sh", "#!/bin/bash\necho present\n",
                            executable=True)
        self.assertFalse(probe_muselink(ctx)["ok"])

    def test_run_all_probes_shape(self):
        result = run_all_probes(_fake_ctx(self.tmp))
        self.assertEqual(list(result["checks"].keys()),
                         ["1mcp", "tailscale", "ssh", "tasks",
                          "watchdog", "muselink", "pc"])
        for key, item in result["checks"].items():
            self.assertTrue(item["ok"], "%s 应该全绿" % key)
            for field in ("ok", "status", "detail", "duration_ms", "checked_at"):
                self.assertIn(field, item)
        self.assertEqual(result["mode"], "read-only")

    def test_each_probe_module_runs_standalone(self):
        """每个探针模块单独跑，输出能解析的 JSON 且判绿。"""
        ctx = _fake_ctx(self.tmp)
        env = dict(os.environ,
                   MCP_CLIENT=str(ctx.mcp_client),
                   TAILSCALE_CLIENT=str(ctx.tailscale_client),
                   PC_SSH=str(ctx.pc_ssh))
        for name in ("mcp", "tailscale", "tasks", "watchdog", "muselink"):
            proc = subprocess.run(
                [sys.executable, str(ROOT / "server" / "probes" / (name + ".py"))],
                capture_output=True, text=True, timeout=30, env=env, cwd=ROOT)
            self.assertEqual(proc.returncode, 0, "%s 单独跑失败：%s" % (name, proc.stderr))
            self.assertTrue(json.loads(proc.stdout)["ok"], name)
        proc = subprocess.run(
            [sys.executable, str(ROOT / "server" / "probes" / "ssh.py")],
            capture_output=True, text=True, timeout=30, env=env, cwd=ROOT)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        out = json.loads(proc.stdout)
        self.assertTrue(out["ssh"]["ok"])
        self.assertTrue(out["pc"]["ok"])


class TestCache(unittest.TestCase):
    def test_cached_then_refresh(self):
        calls = {"n": 0}

        def fake_runner(ctx):
            calls["n"] += 1
            return {"checked_at": "2026-12-07T00:00:0%dZ" % calls["n"],
                    "mode": "read-only", "probe_duration_ms": 1,
                    "checks": {}}

        cache = StatusCache(Config(cache_ttl_seconds=300), runner=fake_runner)
        first = cache.get_status()
        second = cache.get_status()
        self.assertEqual(calls["n"], 1)
        self.assertEqual(first["checked_at"], second["checked_at"])
        self.assertEqual(second["cache"]["source"], "initial")
        refreshed = cache.get_status(refresh=True)
        self.assertEqual(calls["n"], 2)
        self.assertNotEqual(refreshed["checked_at"], first["checked_at"])
        self.assertEqual(refreshed["cache"]["source"], "manual")


class TestTools(unittest.TestCase):
    def test_load_tools_real_file(self):
        data = load_tools(load_config())
        self.assertEqual(data["total"], 77)
        self.assertEqual(data["allowlist_total"], 49)
        self.assertEqual(data["groups"],
                         {"ctx7": 2, "dc": 25, "files": 16,
                          "git": 14, "serena": 3, "win": 17})


class TestHttp(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        fake = {"checked_at": "2026-12-07T00:00:00Z", "mode": "read-only",
                "probe_duration_ms": 1,
                "checks": {k: {"ok": True, "status": "ok", "detail": "ok",
                               "duration_ms": 1,
                               "checked_at": "2026-12-07T00:00:00Z"}
                           for k in ("1mcp", "tailscale", "ssh", "tasks",
                                     "watchdog", "muselink", "pc")}}
        cache = StatusCache(Config(cache_ttl_seconds=300),
                            runner=lambda ctx: fake)
        cls.server = ThreadingHTTPServer(
            ("127.0.0.1", 0), make_handler(cache, load_config()))
        cls.port = cls.server.server_address[1]
        cls.thread = threading.Thread(target=cls.server.serve_forever,
                                      daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def _get(self, path, method="GET"):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=10)
        conn.request(method, path)
        resp = conn.getresponse()
        body = resp.read().decode("utf-8")
        conn.close()
        return resp.status, body

    def test_root(self):
        status, body = self._get("/")
        self.assertEqual(status, 200)
        self.assertIn("MuseBridge 状态服务在跑", body)

    def test_api_status(self):
        status, body = self._get("/api/status")
        self.assertEqual(status, 200)
        data = json.loads(body)
        self.assertEqual(len(data["checks"]), 7)
        self.assertTrue(all(v["ok"] for v in data["checks"].values()))

    def test_api_tools(self):
        status, body = self._get("/api/tools")
        self.assertEqual(status, 200)
        data = json.loads(body)
        self.assertEqual(data["total"], 77)
        self.assertEqual(data["allowlist_total"], 49)

    def test_api_activity_is_todo_placeholder(self):
        status, body = self._get("/api/activity")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body), {"status": "todo"})

    def test_static_whitelist_only(self):
        for name in ("style.css", "app.js"):
            status, _ = self._get("/static/%s" % name)
            self.assertEqual(status, 200, name)
        for bad in ("secret.txt", "../config.json", "..%2fconfig.json",
                    "index.html"):
            status, _ = self._get("/static/%s" % bad)
            self.assertEqual(status, 404, bad)

    def test_unknown_path_404_and_post_405(self):
        status, _ = self._get("/nope")
        self.assertEqual(status, 404)
        status, _ = self._get("/api/status", method="POST")
        self.assertEqual(status, 405)


if __name__ == "__main__":
    unittest.main(verbosity=2)
