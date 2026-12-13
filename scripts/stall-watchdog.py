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
printed, 1 = MuseBridge unreachable.
"""
import json
import subprocess
import sys

MB = "/home/hatch/workspace/custom-connectors/custom.musebridge/bin/mb.py"


def mb(op, body=None):
    args = ["python3", MB, op]
    if body is not None:
        args.append(json.dumps(body, ensure_ascii=False))
    out = subprocess.run(args, capture_output=True, text=True, timeout=60)
    return json.loads(out.stdout)


def main():
    try:
        res = mb("watchdog/tasks")
    except Exception as e:  # PC offline etc: stay quiet, retry next tick
        print(json.dumps({"unreachable": str(e)}, ensure_ascii=False))
        return 1
    if res.get("status") != 200:
        print(json.dumps({"unreachable": res}, ensure_ascii=False))
        return 1
    stalled = res["result"].get("stalled") or []
    packs = []
    for task in stalled:
        claim = mb("watchdog/claim", {"task_id": task["id"]})["result"]
        if claim.get("claimed") or claim.get("escalate"):
            packs.append(claim)
    print(json.dumps({"packs": packs}, ensure_ascii=False))
    return 2 if packs else 0


if __name__ == "__main__":
    sys.exit(main())
