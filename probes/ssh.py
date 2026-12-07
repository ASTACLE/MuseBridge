#!/usr/bin/env python3
"""探针：SSH 与 PC 状态（第 9.1b 步）。

对应 check-status.sh probe_ssh：hostname/whoami 有回包才判绿。
pc 一项由 ssh 结果推导（SSH 通 = 开机；睡了则 SSH 不通），
所以本模块一次返回两项 (ssh, pc)。
单独能跑：python3 server/probes/ssh.py，输出两项结果的 JSON。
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


def _ssh(ctx: ProbeContext, command):
    """经 PC_SSH 跑一条只读命令（与 check-status.sh 的调用方式一致）。"""
    return run_cmd(["bash", str(ctx.pc_ssh), command],
                   timeout=ctx.probe_timeout_seconds)


def probe_ssh(ctx: ProbeContext):
    """返回 (ssh 结果, pc 结果)。pc-ssh.sh 不在时 ssh 判 skip、pc 为 None。

    pc 为 None 是 9.1 单文件版就有的行为（不是本步改的）：
    客户端缺失时 pc 一项没有结果可推导，/api/status 里 pc 就是 null，
    前端按灰灯处理。
    """
    started = time.monotonic()
    if not ctx.pc_ssh.is_file():
        return (check_result(None, "skip", "pc-ssh.sh 不在 %s" % ctx.pc_ssh,
                             started, elapsed_ms(started)), None)
    ran = _ssh(ctx, "hostname; whoami")
    if ran is None:
        ssh = check_result(False, "fail", "SSH 连不上",
                           started, elapsed_ms(started))
        pc = check_result(False, "fail", "PC 状态未知（SSH 不通，可能是睡了）",
                          started, elapsed_ms(started))
        return ssh, pc
    rc, out, _ = ran
    if rc != 0:
        ssh = check_result(False, "fail", "SSH 连不上",
                           started, elapsed_ms(started))
        pc = check_result(False, "fail", "PC 状态未知（SSH 不通，可能是睡了）",
                          started, elapsed_ms(started))
        return ssh, pc
    if out.strip():
        ssh = check_result(True, "ok", "SSH 能连上，hostname/whoami 有回包",
                           started, elapsed_ms(started))
        pc = check_result(True, "ok", "开机（SSH 有回包；睡了则 SSH 不通）",
                          started, elapsed_ms(started))
        return ssh, pc
    ssh = check_result(False, "fail", "SSH 回包为空",
                       started, elapsed_ms(started))
    pc = check_result(False, "fail", "PC 状态未知（SSH 回包为空）",
                      started, elapsed_ms(started))
    return ssh, pc


if __name__ == "__main__":
    from probes.common import make_context
    ssh, pc = probe_ssh(make_context())
    print(json.dumps({"ssh": ssh, "pc": pc}, ensure_ascii=False, indent=2))
