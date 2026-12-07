#!/usr/bin/env python3
"""探测共用小工具（第 9.1b 步）。

每个探针模块都从这里拿三样东西：探测上下文（ProbeContext）、
跑只读命令（run_cmd）、拼一项结果（check_result）。
判断口径照搬 scripts/vm/check-status.sh，不另写一套。
"""
import json
import subprocess
import sys
import time
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path

try:
    from config import load_config
except ImportError:  # 直接跑 server/probes/xxx.py 时，server/ 不在 sys.path 里
    sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
    from config import load_config


@dataclass
class ProbeContext:
    """一项探测需要知道的全部外部条件（客户端在哪、超时几秒、期望几个）。"""
    mcp_client: Path
    tailscale_client: Path
    pc_ssh: Path
    probe_timeout_seconds: int = 60
    expected_tool_count: int = 77
    expected_allowlist_count: int = 49


def make_context(config=None):
    """从配置拼一个 ProbeContext；不传配置就读 server/config.json。"""
    cfg = config if config is not None else load_config()
    return ProbeContext(
        mcp_client=cfg.mcp_client,
        tailscale_client=cfg.tailscale_client,
        pc_ssh=cfg.pc_ssh,
        probe_timeout_seconds=cfg.probe_timeout_seconds,
        expected_tool_count=cfg.expected_tool_count,
        expected_allowlist_count=cfg.expected_allowlist_count,
    )


def now_iso():
    """UTC ISO 时间，与 check-status.sh --json 的 checked_at 同格式。"""
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def check_result(ok, status, detail, started, duration_ms):
    """一项探测结果。ok 为 None 表示 skip（灰灯，没配依赖或没跑）。"""
    return {
        "ok": ok,
        "status": status,
        "detail": detail,
        "duration_ms": round(duration_ms),
        "checked_at": now_iso(),
    }


def run_cmd(cmd, timeout):
    """跑一条只读命令，返回 (returncode, stdout, stderr)；超时返回 None。"""
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True,
                              timeout=timeout)
        return proc.returncode, proc.stdout, proc.stderr
    except subprocess.TimeoutExpired:
        return None
    except OSError as exc:
        return -1, "", str(exc)


def elapsed_ms(started):
    """从 time.monotonic() 起点算到现在的毫秒数。"""
    return (time.monotonic() - started) * 1000


def run_standalone(probe_fn):
    """探针模块直接跑时的入口：测一项、打一行 JSON 就退出。

    用法（仓库根目录）：python3 server/probes/mcp.py
    环境变量和正式服务一样（MCP_CLIENT / TAILSCALE_CLIENT / PC_SSH）。
    """
    ctx = make_context()
    result = probe_fn(ctx)
    print(json.dumps(result, ensure_ascii=False, indent=2))
