#!/usr/bin/env python3
"""探针：计划任务（第 9.1b 步）。

对应 check-status.sh probe_tasks：1MCP-Lab / 1MCP-Watchdog 均 Ready
才判绿（只 grep 到一个 "Ready" 不算，要数到 2 个）。
单独能跑：python3 server/probes/tasks.py，输出一项结果的 JSON。
"""
import sys
import time
from pathlib import Path

try:
    from probes.common import (ProbeContext, check_result, elapsed_ms,
                               run_standalone)
    from probes.ssh import _ssh
except ImportError:  # 直接跑本文件时，server/ 不在 sys.path 里
    sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
    from probes.common import (ProbeContext, check_result, elapsed_ms,
                               run_standalone)
    from probes.ssh import _ssh


def probe_tasks(ctx: ProbeContext):
    """两个计划任务都 Ready 才判绿，否则 fail；pc-ssh.sh 不在判 skip。"""
    started = time.monotonic()
    if not ctx.pc_ssh.is_file():
        return check_result(None, "skip", "pc-ssh.sh 不在 %s" % ctx.pc_ssh,
                            started, elapsed_ms(started))
    ran = _ssh(ctx, "Get-ScheduledTask 1MCP-Lab,1MCP-Watchdog | "
                    "Select-Object TaskName,State | Format-Table -AutoSize | "
                    "Out-String")
    if ran is None:
        return check_result(False, "fail", "Get-ScheduledTask 调用超时",
                            started, elapsed_ms(started))
    rc, out, _ = ran
    if rc != 0:
        return check_result(False, "fail", "Get-ScheduledTask 调用失败",
                            started, elapsed_ms(started))
    if out.count("Ready") >= 2:
        return check_result(True, "ok",
                            "1MCP-Lab / 1MCP-Watchdog 均 Ready",
                            started, elapsed_ms(started))
    return check_result(False, "fail", "计划任务状态异常，见输出",
                        started, elapsed_ms(started))


if __name__ == "__main__":
    run_standalone(probe_tasks)
