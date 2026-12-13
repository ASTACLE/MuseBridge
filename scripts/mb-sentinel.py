#!/usr/bin/env python3
"""MuseBridge 本地进展哨兵 — 仓库自带标准小工具（单文件，零依赖）。

为什么需要：MuseBridge 只能看见过网关的动作；agent 在自己机器上
读文件、改代码、跑测试、派子代理都不经过网关，MB 无从知道它还在
干活，只能按静默时长猜，猜错就误报黄条。这个哨兵在 agent 侧盯
项目目录，有真实文件改动才向 MB 报一次进展（改了几个文件、最后
改动时间）；没改动不报——裸定时器不许冒充活着，所以真卡死
（sleep 无输出）照样会被 MB 检出，不会假绿。

一条命令启动（报完计划、拿到 task_id 后）：
  MB_TOKEN=<接入密钥> python3 mb-sentinel.py \
      --dir <项目目录> --mb <MB网关地址> --task t-123
令牌只走环境变量 MB_TOKEN 或 --token-file，不写死在脚本里，
不进命令行参数（避免进进程列表）。--mb 是 MB 网关地址
（或环境变量 MB_URL），没有写死默认值：不填直接报错，
示例地址只写在 README/ONBOARDING 文档里。

不用会怎样（降级）：MB 内置三态判定照常工作——静默 1 分钟弱提示、
3 分钟正式反馈计数；只是本地长活期间可能被误判静默。哨兵是
减少误报的可选件，不是必需件。

安全边界：只读目录元数据（路径+修改时间），不读文件内容；
只向 --mb 给的地址发 {task_id, files_changed, detail}，
detail 只含相对路径与时间；排除 .git/node_modules/dist 等噪音。
任务完成/停止、父进程退出或超过 --max-minutes 自动停；
同一任务单实例（pidfile 在系统临时目录）。
"""
import argparse, json, os, sys, tempfile, time, urllib.request

EXCLUDE_DIRS = {".git", "node_modules", "dist", "build", "target",
                "__pycache__", ".next", "coverage", ".venv", "venv",
                ".cache", "tmp", ".idea", ".vscode"}
EXCLUDE_SUFFIX = (".tsbuildinfo", ".pyc", ".log", ".tmp", ".swp")
MAX_FILES = 20000


def snapshot(root, exclude=()):
    out = {}
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in EXCLUDE_DIRS]
        for name in filenames:
            if name.endswith(EXCLUDE_SUFFIX):
                continue
            p = os.path.join(dirpath, name)
            if os.path.abspath(p) in exclude:
                continue
            try:
                out[p] = os.stat(p).st_mtime_ns
            except OSError:
                continue
            if len(out) >= MAX_FILES:
                return out
    return out


def diff(old, new):
    changed = [p for p, m in new.items() if old.get(p) != m]
    changed += [p for p in old if p not in new]
    return changed


def report(mb, token, task, files, root, dry_run):
    existing = [p for p in files if os.path.exists(p)]
    if existing:
        last = max(existing, key=lambda p: os.stat(p).st_mtime)
        when = time.strftime("%H:%M:%S", time.localtime(os.stat(last).st_mtime))
        detail = f"本地改了 {len(files)} 个文件，最后改动 {when} {os.path.relpath(last, root)}"
    else:
        detail = f"本地改了 {len(files)} 个文件"
    body = {"task_id": task, "phase": "local-work", "detail": detail,
            "files_changed": len(files)}
    if dry_run:
        print(json.dumps({"dry_run": body}, ensure_ascii=False))
        return {"task_status": "running"}
    req = urllib.request.Request(
        mb.rstrip("/") + "/api/v1/heartbeat",
        data=json.dumps(body, ensure_ascii=False).encode(),
        headers={"Content-Type": "application/json",
                 "Authorization": "Bearer " + token})
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            return json.loads(r.read().decode())
    except Exception as e:
        print(f"sentinel: heartbeat failed: {e}", file=sys.stderr)
        return None  # failure: caller must keep the baseline and retry


def parent_alive(pid):
    if not pid:
        return True
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


def main():
    ap = argparse.ArgumentParser(description="MuseBridge 本地进展哨兵")
    ap.add_argument("--dir", default=os.getcwd(), help="项目目录")
    ap.add_argument("--mb", default=os.environ.get("MB_URL", ""),
                    help="MuseBridge 网关地址（或环境变量 MB_URL），必填无默认")
    ap.add_argument("--task", required=True, help="任务编号（报计划时 MB 发的）")
    ap.add_argument("--token-file", default="", help="令牌文件（默认读环境变量 MB_TOKEN）")
    ap.add_argument("--interval", type=float, default=20)
    ap.add_argument("--max-minutes", type=float, default=180)
    ap.add_argument("--parent-pid", type=int, default=0)
    ap.add_argument("--once", action="store_true", help="只跑一轮 diff（配 --state）")
    ap.add_argument("--state", default="", help="--once 的基线状态文件")
    ap.add_argument("--dry-run", action="store_true", help="只打印将要报的内容，不发请求")
    a = ap.parse_args()
    if not a.mb:
        ap.error("缺 MB 网关地址：填 --mb <地址> 或设环境变量 MB_URL（脚本不写死作者地址，示例见 README）")
    root = os.path.abspath(a.dir)
    token = os.environ.get("MB_TOKEN", "")
    if a.token_file:
        token = open(os.path.expanduser(a.token_file)).read().strip()
    if not token and not a.dry_run:
        print("sentinel: 缺令牌，设环境变量 MB_TOKEN 或 --token-file", file=sys.stderr)
        return 2
    if a.once:
        new = snapshot(root, exclude={os.path.abspath(a.state)} if a.state else set())
        old = {}
        if a.state and os.path.exists(a.state):
            old = json.load(open(a.state))
        changed = diff(old, new) if old else []
        if changed:
            # 上报失败不推进基线：状态文件保持旧基线，下轮重试同一批改动，
            # 不能把没送达的进展当已报（否则 MB 永远看不见这次改动）。
            if report(a.mb, token, a.task, changed, root, a.dry_run) is None:
                return 1
        else:
            print(json.dumps({"changed": 0}, ensure_ascii=False))
        if a.state:
            json.dump(new, open(a.state, "w"))
        return 0
    pidfile = os.path.join(tempfile.gettempdir(), f"mb-sentinel-{a.task}.pid")
    try:
        old_pid = int(open(pidfile).read().strip())
        if old_pid != os.getpid() and parent_alive(old_pid):
            print(f"sentinel: 已在跑（{a.task}, pid {old_pid}），不重复启动")
            return 0
    except Exception:
        pass
    open(pidfile, "w").write(str(os.getpid()))
    deadline = time.time() + a.max_minutes * 60
    base = snapshot(root)
    print(f"sentinel: 盯 {root}（任务 {a.task}），基线 {len(base)} 个文件")
    try:
        while time.time() < deadline and parent_alive(a.parent_pid):
            time.sleep(a.interval)
            new = snapshot(root)
            changed = diff(base, new)
            if changed:
                res = report(a.mb, token, a.task, changed, root, a.dry_run)
                if res is None:
                    continue  # 上报失败保留基线，下一轮重试同一批改动
                base = new
                if res.get("task_status") in ("done", "stopped"):
                    print("sentinel: 任务已结束，自动停")
                    break
            # 无改动不报：不许用裸定时器冒充活着
    finally:
        try:
            os.remove(pidfile)
        except OSError:
            pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
