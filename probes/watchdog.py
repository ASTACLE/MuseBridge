#!/usr/bin/env python3
"""探针：看门狗（第 9.1b 步）。

对应 check-status.sh probe_watchdog：watchdog.log 最近一条非空才判绿。
当天拉起条数按日志行首日期等于今天计（与 shell 版一致）。
死因未查是已知遗留，见说明，不因此判红。
单独能跑：python3 server/probes/watchdog.py，输出一项结果的 JSON。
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


def probe_watchdog(ctx: ProbeContext):
    """最近一条日志非空判绿（附当天拉起条数）；日志空或读不到判 fail。"""
    started = time.monotonic()
    if not ctx.pc_ssh.is_file():
        return check_result(None, "skip", "pc-ssh.sh 不在 %s" % ctx.pc_ssh,
                            started, elapsed_ms(started))
    ps = (r"$log='D:\Workspace\Muse\1mcp-lab\watchdog.log'; "
          r"$today=(Get-Date).ToString('yyyy-MM-dd'); "
          r"$lines=@(Get-Content $log -ErrorAction SilentlyContinue); "
          r"$n=@($lines | Where-Object { $_.StartsWith($today) }).Count; "
          r"$last=if ($lines.Count) { $lines[-1] } else { '' }; "
          r"Write-Output ($last + '|' + $n)")
    ran = _ssh(ctx, ps)
    if ran is None:
        return check_result(False, "fail", "watchdog.log 读不到（超时）",
                            started, elapsed_ms(started))
    rc, out, _ = ran
    if rc != 0:
        return check_result(False, "fail", "watchdog.log 读不到",
                            started, elapsed_ms(started))
    out = out.replace("\r", "").strip()
    last, _, n = out.partition("|")
    if last:
        return check_result(True, "ok",
                            "最近一条 %s；当天拉起 %s 条（死因未查）"
                            % (last, n),
                            started, elapsed_ms(started))
    return check_result(False, "fail", "watchdog.log 为空",
                        started, elapsed_ms(started))


if __name__ == "__main__":
    run_standalone(probe_watchdog)
