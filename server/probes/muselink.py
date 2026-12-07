#!/usr/bin/env python3
"""探针：MuseLink 清理状态（第 9.1b 步）。

对应 check-status.sh probe_muselink：任务与目录均已清理才判绿。
单独能跑：python3 server/probes/muselink.py，输出一项结果的 JSON。
"""
import re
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


def probe_muselink(ctx: ProbeContext):
    """任务与目录均已清理判绿；还有残留判 fail；查不到状态判 fail。"""
    started = time.monotonic()
    if not ctx.pc_ssh.is_file():
        return check_result(None, "skip", "pc-ssh.sh 不在 %s" % ctx.pc_ssh,
                            started, elapsed_ms(started))
    ps = ("if ((Test-Path 'D:\\Workspace\\Muse\\MuseLink') -or "
          "(Test-Path 'D:\\Workspace\\Muse\\MuseLink-test') -or "
          "(Get-ScheduledTask MuseLink-Test -ErrorAction SilentlyContinue)) "
          "{ Write-Output 'present' } else { Write-Output 'cleaned' }")
    ran = _ssh(ctx, ps)
    if ran is None:
        return check_result(False, "fail", "MuseLink 清理状态查不到（超时）",
                            started, elapsed_ms(started))
    rc, out, _ = ran
    if rc != 0:
        return check_result(False, "fail", "MuseLink 清理状态查不到",
                            started, elapsed_ms(started))
    if re.sub(r"\s+", "", out) == "cleaned":
        return check_result(True, "ok",
                            "已清理（2026-12-07 21:47），任务与目录均无",
                            started, elapsed_ms(started))
    return check_result(False, "fail", "MuseLink 残留还在（任务或目录未清干净）",
                        started, elapsed_ms(started))


if __name__ == "__main__":
    run_standalone(probe_muselink)
