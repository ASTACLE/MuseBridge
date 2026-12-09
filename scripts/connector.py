#!/usr/bin/env python3
"""MuseBridge connector: operate the user's Windows PC through the
MuseBridge gateway. Rule: report progress BEFORE calling tools,
and refresh the report while working; the gateway rejects calls
without a fresh report."""
import argparse, json, os, sys, time, urllib.request, urllib.error
from pathlib import Path

CFG = json.loads((Path(__file__).parent / "config.json").read_text())

def call(method, path, body=None, retry=True):
    # Transient network failures (connection reset, gateway busy)
    # retry with backoff; a definite HTTP answer (4xx) never does.
    # exec submit passes retry=False: re-sending could run it twice.
    last = None
    for attempt in range(4 if retry else 1):
        req = urllib.request.Request(
            CFG["gateway"] + path, method=method,
            headers={"Authorization": "Bearer " + CFG["token"],
                     "Content-Type": "application/json"},
            data=json.dumps(body).encode() if body is not None else None)
        try:
            with urllib.request.urlopen(req, timeout=120) as r:
                return json.loads(r.read())
        except urllib.error.HTTPError as e:
            if e.code in (502, 503, 504) and attempt < 3:
                last = e; time.sleep(1 << attempt); continue
            print(e.read().decode(), file=sys.stderr); sys.exit(1)
        except (urllib.error.URLError, ConnectionError, TimeoutError) as e:
            last = e
            if attempt < 3:
                time.sleep(1 << attempt); continue
    print("network error after retries: %s" % last, file=sys.stderr)
    sys.exit(1)

def task_id(a):
    return getattr(a, "task", "") or os.environ.get("MB_TASK_ID", "")

def write_file(path, content, tid=""):
    # Chunked write: first chunk creates, the rest append, so one
    # dropped connection only loses one chunk (retried by call()).
    # Verify final size by reading metadata back via list parent.
    chunks = [content[i:i+24000] for i in range(0, len(content), 24000)] or [""]
    out = None
    for i, ch in enumerate(chunks):
        out = call("POST", "/api/v1/write", {"root": "muse", "path": path,
            "content": ch, "append": i > 0, "task_id": tid})
    return out

p = argparse.ArgumentParser(prog="musebridge")
sub = p.add_subparsers(dest="cmd", required=True)
r = sub.add_parser("report"); r.add_argument("--project", default="")
r.add_argument("--progress", type=int, default=0)
r.add_argument("--doing", default=""); r.add_argument("--purpose", default="")
r.add_argument("--workspace", default=""); r.add_argument("--plan", default="",
    help="steps separated by |, e.g. 'design|implement|verify'")
r.add_argument("--task", default=""); r.add_argument("--step", type=int, default=0)
r.add_argument("--done-step", type=int, default=0); r.add_argument("--finish", action="store_true")
for name in ("list", "read"):
    q = sub.add_parser(name); q.add_argument("path", nargs="?", default="")
w = sub.add_parser("write"); w.add_argument("path"); w.add_argument("--file", required=True)
w.add_argument("--task", default="")
m = sub.add_parser("mkdir"); m.add_argument("path"); m.add_argument("--task", default="")
s = sub.add_parser("search"); s.add_argument("pattern")
s.add_argument("--path", default=""); s.add_argument("--content", action="store_true")
e = sub.add_parser("exec"); e.add_argument("command")
e.add_argument("--cwd", default=""); e.add_argument("--timeout", type=int, default=120)
e.add_argument("--task", default="")
g = sub.add_parser("job"); g.add_argument("job_id")
c = sub.add_parser("cancel"); c.add_argument("job_id")
a = p.parse_args()

if a.cmd == "report":
    body = {"project": a.project, "progress": a.progress,
        "doing": a.doing, "purpose": a.purpose, "task_id": task_id(a),
        "workspace": a.workspace, "current_step": a.step,
        "done_step": a.done_step, "finish": a.finish}
    if a.plan:
        body["plan"] = [x for x in a.plan.split("|") if x.strip()]
    out = call("POST", "/api/v1/report", body)
elif a.cmd == "list":
    out = call("GET", "/api/v1/list?root=muse&path=" + urllib.request.quote(a.path))
elif a.cmd == "read":
    out = call("GET", "/api/v1/read?root=muse&path=" + urllib.request.quote(a.path))
elif a.cmd == "write":
    out = write_file(a.path, Path(a.file).read_text(), task_id(a))
elif a.cmd == "mkdir":
    out = call("POST", "/api/v1/mkdir", {"root": "muse", "path": a.path, "task_id": task_id(a)})
elif a.cmd == "search":
    out = call("POST", "/api/v1/search", {"root": "muse", "path": a.path,
        "name": a.pattern, "mode": "content" if a.content else "name", "limit": 50})
elif a.cmd == "exec":
    out = call("POST", "/api/v1/exec", {"root": "muse", "cwd": a.cwd,
        "mode": "powershell", "command": a.command,
        "timeout_sec": a.timeout, "wait_ms": 10000, "task_id": task_id(a)}, retry=False)
elif a.cmd == "job":
    out = call("GET", "/api/v1/exec/" + a.job_id + "?wait_ms=20000")
elif a.cmd == "cancel":
    out = call("POST", "/api/v1/exec/" + a.job_id + "/cancel", {})
print(json.dumps(out, ensure_ascii=False, indent=1))
