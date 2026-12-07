#!/usr/bin/env python3
"""探针：Tailscale（第 9.1b 步）。

对应 check-status.sh probe_tailscale：2 台设备且逐台
authorized=true 才判绿。
单独能跑：python3 server/probes/tailscale.py，输出一项结果的 JSON。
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


def probe_tailscale(ctx: ProbeContext):
    """2 台设备且逐台 authorized=true 才判绿，否则 fail；客户端不在判 skip。"""
    started = time.monotonic()
    if not ctx.tailscale_client.is_file():
        return check_result(None, "skip",
                            "Tailscale 客户端不在 %s" % ctx.tailscale_client,
                            started, elapsed_ms(started))
    ran = run_cmd([sys.executable, str(ctx.tailscale_client), "list-devices"],
                  timeout=ctx.probe_timeout_seconds)
    if ran is None:
        return check_result(False, "fail", "list-devices 调用超时",
                            started, elapsed_ms(started))
    rc, out, _ = ran
    if rc != 0:
        return check_result(False, "fail", "list-devices 调用失败",
                            started, elapsed_ms(started))
    try:
        data = json.loads(out)
        devs = data.get("devices", [])
        verdict = (data.get("count") == 2 and len(devs) == 2
                   and all(d.get("authorized") for d in devs))
    except (ValueError, AttributeError):
        verdict = False
    if verdict:
        return check_result(True, "ok", "尾网 2 台设备，均已授权",
                            started, elapsed_ms(started))
    return check_result(False, "fail",
                        "尾网设备数或授权状态异常（期望 2 台且均已授权）",
                        started, elapsed_ms(started))


if __name__ == "__main__":
    run_standalone(probe_tailscale)
