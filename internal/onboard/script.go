package onboard

import (
	"encoding/base64"
	"fmt"
	"strings"
)

func base64RawURL(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// ConnectorScript is the Python CLI Muse installs on its cloud
// computer. It talks to the gateway with the token; config comes
// from a JSON file next to it (written by the generated text).
const ConnectorScript = `#!/usr/bin/env python3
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
`

// GenerateText builds the one text the user copies to their Muse:
// what MuseBridge is, the connector files to install, the
// report-first rule, and the verification actions. The token rides
// inside it so the user never transcribes it.
func GenerateText(gatewayURL, tokenPlaintext, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `请把 MuseBridge 连接器装到你的云电脑上，装好后验证一次。MuseBridge 是我电脑上的程序，你装好这个连接器，就能通过内网操作我电脑授权目录里的文件和命令（列目录、读、写、搜、跑命令）。

第零步（先做这个）：确认你自己已经加入我的 EasyTier 内网 Link。没加入的话：如果我另外给了你大阪网关入口，先经大阪网关验身份，它会按我在 MuseBridge 账号设置里给这个账号开的组网开关自动发 Link 组网配置；没给大阪网关入口，就在你云电脑上装官方版 EasyTier，加入网络名 Link（密码不在这段文字里，向我要、只走安全输入，不要打在聊天里，也不要写进记忆或日志；虚拟 IP 选一个没被占的、先跟我确认，不要用我电脑的虚拟 IP，它就是下面 config 里的 gateway 地址）。入网后先验网关健康接口（gateway 地址 + /api/v1/health）通了再继续；没入网的话下面所有连接都会失败，也不要改走尾网（我电脑的尾网已移除）。

第一步，建目录 ~/workspace/custom-connectors/custom.musebridge/bin/，写入两个文件：

文件一 bin/config.json，内容：
{"gateway": %q, "token": %q}

文件二 bin/musebridge.py，内容：
`, gatewayURL, tokenPlaintext)
	b.WriteString("```python\n" + ConnectorScript + "```\n\n")
	fmt.Fprintf(&b, `第二步，写连接器说明 ~/workspace/custom-connectors/custom.musebridge/CONNECTOR.md，记下用法：python3 bin/musebridge.py <子命令>，子命令有 report / list / read / write / mkdir / search / exec / job / cancel。

第三步，规矩（重要）：干活前必须先报计划领任务编号，写文件/跑命令必须带编号，不带会被拒绝：
python3 bin/musebridge.py report --project "项目名" --workspace "项目目录（相对授权根）" --plan "第一步|第二步|第三步" --doing "正在做什么" --purpose "为了什么"
返回里的 task_id 记下来（或设环境变量 MB_TASK_ID），之后 write/mkdir/exec 都加 --task <task_id>。换步骤时 report --task <task_id> --step N --done-step N-1 --doing "..." --purpose "..."；做完 report --task <task_id> --finish。只读的 list/read/search 不用编号。汇报过期（标准10分钟）写/执行会被拒，刷新汇报即可。

第四步，现在就验证：先汇报一次（project 写 %q，doing 写「验证 MuseBridge 连接」），再运行 list 列一次工作目录，把列到的文件发给我看。两步都成功就告诉我「MuseBridge 已接通」。
`, name)
	return b.String()
}

// ConnectFile is the generic, secret-free file the user drags into
// any Muse chat. It tells Muse to (1) join the Link network
// (EasyTier, or via the Osaka gateway when the user hands over a
// gateway entry) and (2) immediately pop the secure secret-paste
// window for the pairing string, then install the connector and
// verify. No wizard: token + this file is the flow.
func ConnectFile() string {
	var b strings.Builder
	b.WriteString(`# 把 MuseBridge 接到这台 Muse

用户把这个文件发给你，意思是：把他电脑上的 MuseBridge 接到你这里，之后你就能通过内网操作他电脑授权目录里的文件和命令（列目录、读、写、搜、跑命令）。请立刻按下面做，不要先问一堆问题。

## 第一步：组网进 Link（EasyTier 主通道）

确认你已经加入用户的 EasyTier 内网 Link。没加入的话：如果用户另外给了大阪网关入口，先经大阪网关验身份，它会按用户在 MuseBridge 账号设置里给这个账号开的组网开关自动发 Link 组网配置；没给大阪网关入口，就在你云电脑上装官方版 EasyTier，加入网络名 Link（密码不在这个文件里，向用户要、只走安全输入，不要打在聊天里，也不要写进记忆或日志；虚拟 IP 选一个没被占的、先跟用户确认，不要用用户电脑的虚拟 IP，它就是配对密钥里 gateway 地址的主机部分）。入网后先验 gateway 地址的 /api/v1/health 通了再继续；没通不许跳过，也不要改走尾网（用户电脑的尾网已移除）。

## 第二步：要密钥（弹贴密码窗口）

立刻弹出安全贴密钥窗口（保险库/凭据输入卡，不要让用户把密钥打在聊天里），请用户贴 MuseBridge 里复制的那串配对密钥。配对密钥是一行 mb1. 开头的字符串，里面编了网关地址和令牌。拿到后在你云电脑上解码：

python3 -c "import base64,json,sys; s=open(sys.argv[1]).read().strip()[4:]; print(json.dumps(json.loads(base64.urlsafe_b64decode(s+'='*(-len(s)%4)))))" 密钥文件

解出 {"gateway": "...", "token": "..."} 后写入 ~/workspace/custom-connectors/custom.musebridge/bin/config.json（原样 JSON）。密钥不要写进聊天、记忆或日志。

## 第三步：装连接器

建目录 ~/workspace/custom-connectors/custom.musebridge/bin/，把下面脚本写成 bin/musebridge.py；再写 ~/workspace/custom-connectors/custom.musebridge/CONNECTOR.md 记下用法：python3 bin/musebridge.py <子命令>，子命令 report / list / read / write / mkdir / search / exec / job / cancel。

`)
	b.WriteString("```python\n" + ConnectorScript + "```\n\n")
	b.WriteString(`## 第四步：规矩 + 验证

干活前必须先报计划领任务编号，写文件/跑命令必须带编号，不带会被拒绝：
python3 bin/musebridge.py report --project "项目名" --workspace "项目目录" --plan "第一步|第二步" --doing "正在做什么" --purpose "为了什么"
记下返回的 task_id（或设 MB_TASK_ID），write/mkdir/exec 加 --task <task_id>；换步 report --task <id> --step N --done-step M；做完 report --task <id> --finish。只读不用编号。

现在就验证：先汇报一次（doing 写「验证 MuseBridge 连接」），再运行 list 列一次工作目录，把列到的文件发给用户看。两步成功就告诉用户「MuseBridge 已接通」。
`)
	return b.String()
}

// PairingString packs gateway URL + token into the one line the
// user pastes into Muse's secure secret window.
func PairingString(gatewayURL, tokenPlaintext string) string {
	payload := fmt.Sprintf(`{"gateway":%q,"token":%q}`, gatewayURL, tokenPlaintext)
	return "mb1." + base64RawURL(payload)
}
