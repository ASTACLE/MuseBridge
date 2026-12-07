#!/usr/bin/env python3
"""探针总入口（第 9.1b 步）。

按 check-status.sh 的顺序跑全量 7 项，返回 /api/status 的主体。
顺序与 9.1 单文件版完全一致：先跑 probe_ssh（pc 一项由它推导），
再按 1mcp / tailscale / ssh / tasks / watchdog / muselink / pc
的顺序拼结果；返回格式与原来一模一样。
"""
import time

from .common import make_context, now_iso
from .mcp import probe_1mcp
from .muselink import probe_muselink
from .ssh import probe_ssh
from .tailscale import probe_tailscale
from .tasks import probe_tasks
from .watchdog import probe_watchdog

CHECKS = ["1mcp", "tailscale", "ssh", "tasks", "watchdog", "muselink", "pc"]


def run_all_probes(ctx=None):
    """跑全量 7 项，返回 /api/status 的主体（不含 cache 一段，缓存另加）。"""
    ctx = ctx if ctx is not None else make_context()
    started = time.monotonic()
    ssh, pc = probe_ssh(ctx)
    checks = {
        "1mcp": probe_1mcp(ctx),
        "tailscale": probe_tailscale(ctx),
        "ssh": ssh,
        "tasks": probe_tasks(ctx),
        "watchdog": probe_watchdog(ctx),
        "muselink": probe_muselink(ctx),
        "pc": pc,
    }
    return {
        "checked_at": now_iso(),
        "mode": "read-only",
        "probe_duration_ms": round((time.monotonic() - started) * 1000),
        "checks": checks,
    }
