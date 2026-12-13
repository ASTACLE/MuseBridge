#!/usr/bin/env python3
"""MuseBridge stall watchdog — OPTIONAL agent-side component.

Not a product mechanism: MB's built-in ticker/state machine does
the stall detection and feedback queueing. This script only adds
what MB cannot do — claim a stalled task from a live agent-side
process and print its context pack for resumption. Schedule it
however the deployment likes (cron/systemd/manual) or not at
all; without it stalled tasks simply wait as 已停滞. See README
「机制说明」.

Scans MuseBridge for running/stalled tasks whose heartbeat is
older than 5 minutes, claims each for recovery (lease prevents
double recovery, max 2 automatic claims per task), and prints a
JSON context pack per claimed task. The cron agent reading this
output is the recovery agent: it continues the task under the
original task_id and notifies the user. Waiting/paused/stopped/
done tasks are never claimed (enforced server-side too).

Exit codes: 0 = nothing stalled, 2 = claimed/escalated work
printed, 1 = MuseBridge unreachable, 2 also for missing config
(argparse usage error on stderr, no JSON).

Dependency (agent-side, NOT bundled): an mb helper executable
that speaks the MuseBridge gateway ops used below
(``watchdog/tasks``, ``watchdog/claim``) and prints one JSON
object ``{"status":..., "result":...}`` on stdout. Point at
yours explicitly — there is deliberately no built-in default
path, because the helper lives wherever the deploying agent
installed it:

    MB_HELPER=/path/to/mb.py python3 scripts/stall-watchdog.py
    python3 scripts/stall-watchdog.py --mb-helper /path/to/mb.py
"""
import argparse
import json
import os
import subprocess
import sys


def mb(helper, op, body=None):
    args = ["python3", helper, op]
    if body is not None:
        args.append(json.dumps(body, ensure_ascii=False))
    out = subprocess.run(args, capture_output=True, text=True, timeout=60)
    return json.loads(out.stdout)


def main(argv=None):
    ap = argparse.ArgumentParser(description="MuseBridge stall watchdog (optional agent-side component)")
    ap.add_argument("--mb-helper", default=os.environ.get("MB_HELPER", ""),
                    help="path to your mb helper (or env MB_HELPER); no built-in default")
    a = ap.parse_args(argv)
    if not a.mb_helper:
        ap.error("缺 mb helper：填 --mb-helper <path> 或设环境变量 MB_HELPER（脚本不写死任何机器的路径）")
    try:
        res = mb(a.mb_helper, "watchdog/tasks")
    except Exception as e:  # PC offline etc: stay quiet, retry next tick
        print(json.dumps({"unreachable": str(e)}, ensure_ascii=False))
        return 1
    if res.get("status") != 200:
        print(json.dumps({"unreachable": res}, ensure_ascii=False))
        return 1
    stalled = res["result"].get("stalled") or []
    packs = []
    for task in stalled:
        claim = mb(a.mb_helper, "watchdog/claim", {"task_id": task["id"]})["result"]
        if claim.get("claimed") or claim.get("escalate"):
            packs.append(claim)
    print(json.dumps({"packs": packs}, ensure_ascii=False))
    return 2 if packs else 0


if __name__ == "__main__":
    sys.exit(main())
