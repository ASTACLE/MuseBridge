#!/usr/bin/env python3
"""探针：1MCP（第 9.1b 步）。

对应 check-status.sh probe_1mcp：list-tools 返回 77 个工具才判绿。
单独能跑：python3 server/probes/mcp.py（或 python3 -m probes.mcp，
在 server/ 目录下），输出一项结果的 JSON。
"""
import json
import sys
import time
from pathlib import Path

try:
    from probes.common import (ProbeContext, check_result, elapsed_ms,
                               run_cmd, run_standalone)
except ImportError:  # 直接跑本文件时，server/ 不在 sys.path 里
    sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
    from probes.common import (ProbeContext, check_result, elapsed_ms,
                               run_cmd, run_standalone)


def probe_1mcp(ctx: ProbeContext):
    """list-tools 返回期望个数的工具才判绿，否则 fail；客户端不在判 skip。"""
    started = time.monotonic()
    if not ctx.mcp_client.is_file():
        return check_result(None, "skip",
                            "MCP 客户端不在 %s" % ctx.mcp_client,
                            started, elapsed_ms(started))
    ran = run_cmd([sys.executable, str(ctx.mcp_client), "list-tools"],
                  timeout=ctx.probe_timeout_seconds)
    if ran is None:
        return check_result(False, "fail", "list-tools 调用超时",
                            started, elapsed_ms(started))
    rc, out, _ = ran
    if rc != 0:
        return check_result(False, "fail", "list-tools 调用失败",
                            started, elapsed_ms(started))
    try:
        n = len(json.loads(out).get("result", {}).get("tools", []))
    except (ValueError, AttributeError):
        n = "?"
    if n == ctx.expected_tool_count:
        return check_result(True, "ok",
                            "list-tools 返回 %d 个工具" % ctx.expected_tool_count,
                            started, elapsed_ms(started))
    return check_result(False, "fail",
                        "list-tools 返回 %s 个工具（期望 %d）"
                        % (n, ctx.expected_tool_count),
                        started, elapsed_ms(started))


if __name__ == "__main__":
    run_standalone(probe_1mcp)
