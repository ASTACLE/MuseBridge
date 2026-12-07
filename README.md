# MuseBridge 后端只读探测服务

第 9.1 步的后端：把 `scripts/vm/check-status.sh` 的 7 项只读探测
和 `scripts/vm/gen-tool-tables.py` 生成的工具表，用 HTTP 接口
暴露出来，给第 9.2 步的前端页面用。

第 9.1b 步把它从单文件拆成了模块化完整版（还是 Python，
不换 Rust）：接口和返回格式与 9.1 单文件版一模一样，
只是代码分了家，好改、好测。

## 只读保证

- 只用 Python 标准库（`http.server` 等），不引新依赖。
- 服务本身不写盘、不改配置、不启停任何服务、不杀进程。
- 探测只调用仓库里已有的只读客户端（1MCP `list-tools`、
  Tailscale `list-devices`、SSH 只读命令），判断口径与
  `check-status.sh` 完全一致，不另写一套。
- 默认只绑 `127.0.0.1`，默认端口 `18080`。
  18790/18791 是 muse-hub 的，3050 是 1MCP 的，9443 是
  Tailscale Serve 的，都不占。

## 结构（9.1b 模块化之后）

```
server/
├── status_server.py   入口，只剩启动：读配置、起缓存、起 HTTP 服务
├── config.py          读配置（config.json + 环境变量）
├── config.json        配置文件：端口、探测间隔、单项超时都在这里改
├── cache.py           结果缓存：存 5 分钟、定时自动跑、手动重测走同一条路
├── api.py             只收请求、回页面或 JSON（/、/static/*、/api/status、/api/tools、/api/activity）
├── static/            前端仪表盘页面（第 9.2 步）：不引框架、不引新依赖
│   ├── index.html     页面结构：7 项状态灯、历史、工具表、编程仪表盘空位
│   ├── style.css      页面样式（含手机宽度单列、深色模式）
│   └── app.js         页面逻辑：30 秒自动刷新、重新测、历史翻页、工具表搜索筛选
├── probes/            7 项探测，每项一个小模块，各自能单独跑
│   ├── __init__.py    总入口：按顺序跑全量 7 项
│   ├── common.py      共用小工具：跑只读命令、拼一项结果、超时的处理
│   ├── mcp.py         1MCP：list-tools 返回 77 个工具才判绿
│   ├── tailscale.py   Tailscale：2 台设备且逐台 authorized=true 才判绿
│   ├── ssh.py         SSH + PC：hostname/whoami 有回包判绿，pc 由它推导
│   ├── tasks.py       计划任务：1MCP-Lab / 1MCP-Watchdog 均 Ready 才判绿
│   ├── watchdog.py    看门狗：watchdog.log 最近一条非空才判绿
│   └── muselink.py    MuseLink：任务与目录均已清理才判绿
└── README.md          本文件
tests/test_probes.py   自测脚本（仓库根目录的 tests/ 下）
```

## 配置：为什么选 config.json，没选 config.yaml

二选一，选了 **JSON**：Python 标准库自带 `json`，
不用装 PyYAML、不用手写一个脆弱的 YAML 解析器，
“只用标准库、不引新依赖”这条规矩就保住了。
想调参数只改 `server/config.json`，不用改代码：

```json
{
  "host": "127.0.0.1",
  "port": 18080,
  "cache_ttl_seconds": 300,
  "probe_timeout_seconds": 60,
  "expected_tool_count": 77,
  "expected_allowlist_count": 49,
  "mcp_client": "client/1mcp-client.py",
  "tailscale_client": "client/tailscale-api.py",
  "pc_ssh": "client/pc-ssh.sh",
  "tool_tables_md": "docs/visualization/tool-tables.md"
}
```

注意：单项超时默认是 **60 秒**（9.1 单文件版写死的是 90 秒，
本步按任务要求改成 60 秒写进配置；实测单项约 20 秒、
全量约半分钟到一分钟，60 秒够用）。环境变量照样能覆盖配置，
和 9.1 的用法完全一致：`HOST` / `PORT` / `MCP_CLIENT` /
`TAILSCALE_CLIENT` / `PC_SSH`。

## 怎么跑

```bash
# 仓库根目录
python3 server/status_server.py
```

服务起来后（先别急着 curl，第一次探测要跑全量 7 项，约半分钟）：

```bash
curl http://127.0.0.1:18080/
curl http://127.0.0.1:18080/api/status
curl "http://127.0.0.1:18080/api/status?refresh=1"   # 手动重测一次
curl http://127.0.0.1:18080/api/tools
```

### 用真实客户端实测

仓库里的 `client/*` 是脱敏骨架（endpoint 是占位符），
不指真实客户端时探测项会判 `skip`（灰灯）或 `fail`，
这是正常的——先把占位符换成真实值再跑，和 `check-status.sh`
的用法一样。例外：仓库里的 `client/tailscale-api.py` 本身
就是能跑的真实客户端（走连接器凭据），不指环境变量时
tailscale 一项也能是绿的；1MCP 和 SSH 两项必须指真实客户端。

```bash
MCP_CLIENT=<真实 1MCP 客户端路径> \
TAILSCALE_CLIENT=<真实 Tailscale 客户端路径> \
PC_SSH=<真实 pc-ssh.sh 路径> \
python3 server/status_server.py
```

### 单独跑一项探测

每个探针模块都能单独跑，输出一项结果的 JSON，
哪项不通直接看哪项，不用把整个服务起来：

```bash
python3 server/probes/mcp.py        # 只测 1MCP
python3 server/probes/tailscale.py  # 只测 Tailscale
python3 server/probes/ssh.py        # 测 SSH + PC（一次出两项）
python3 server/probes/tasks.py
python3 server/probes/watchdog.py
python3 server/probes/muselink.py
```

环境变量和正式服务一样（`MCP_CLIENT` / `TAILSCALE_CLIENT` /
`PC_SSH`），超时、失败都有明确报错（见下面“自测”）。

## 自测

```bash
# 仓库根目录，不用装 pytest（有 pytest 也能跑：python3 -m pytest tests/）
python3 tests/test_probes.py
```

21 个测试，全是假客户端（不碰真实 PC、不碰真实 1MCP）：
每个探针的 ok / fail / skip / 超时、缓存“第一次测、第二次
直接给缓存、refresh 再测”、HTTP 的 `/`、`/api/status`、
`/api/tools`、404、POST 405，以及每个探针模块单独跑一遍。

## 接口

### `GET /`

前端仪表盘页面（第 9.2 步，`server/static/index.html`）：
7 项探测各一个灯（绿/红/灰），点开看详情、耗时、上次检查时间；
每 30 秒自动刷新一次；“重新测”按钮手动重测一次；
探测历史存在浏览器里，能往前翻；工具表能搜、能按分组和白名单筛；
还留了一块“编程仪表盘（以后做）”的空位。
页面本身不引框架、不引新依赖，打开就能看。

### `GET /static/style.css`、`/static/app.js`

页面用的样式和逻辑，只认这两个文件名，其它路径 404。

### `GET /api/status`

7 项探测结果，每项含 `ok`（true/false，`skip` 时为 null）、
`status`（ok/fail/skip）、`detail`（说明）、`duration_ms`（耗时）、
`checked_at`（检查时间）。外层含全量探测耗时和缓存信息。

```json
{
  "checked_at": "2026-12-07T14:54:59Z",
  "mode": "read-only",
  "probe_duration_ms": 34000,
  "checks": {
    "1mcp":      {"ok": true, "status": "ok", "detail": "list-tools 返回 77 个工具", "duration_ms": 1234, "checked_at": "2026-12-07T14:54:59Z"},
    "tailscale": {"ok": true, "status": "ok", "detail": "尾网 2 台设备，均已授权", "duration_ms": 2345, "checked_at": "2026-12-07T14:54:59Z"},
    "ssh":       {"ok": true, "status": "ok", "detail": "SSH 能连上，hostname/whoami 有回包", "duration_ms": 3456, "checked_at": "2026-12-07T14:54:59Z"},
    "tasks":     {"ok": true, "status": "ok", "detail": "1MCP-Lab / 1MCP-Watchdog 均 Ready", "duration_ms": 4567, "checked_at": "2026-12-07T14:54:59Z"},
    "watchdog":  {"ok": true, "status": "ok", "detail": "最近一条 …；当天拉起 N 条（死因未查）", "duration_ms": 5678, "checked_at": "2026-12-07T14:54:59Z"},
    "muselink":  {"ok": true, "status": "ok", "detail": "已清理（2026-12-07 21:47），任务与目录均无", "duration_ms": 6789, "checked_at": "2026-12-07T14:54:59Z"},
    "pc":        {"ok": true, "status": "ok", "detail": "开机（SSH 有回包；睡了则 SSH 不通）", "duration_ms": 3456, "checked_at": "2026-12-07T14:54:59Z"}
  },
  "cache": {"age_seconds": 0, "ttl_seconds": 300, "source": "initial", "probe_running": false}
}
```

探测每 5 分钟自动跑一次，结果缓存；`?refresh=1` 手动重测一次
（重测时若另一路已在测，直接返回旧缓存并标 `probe_running`，
不让两个全量探测同时跑）。手动重测是同步等全量跑完的，
约半分钟到一分钟，点完“重新测”请等约半分钟再看结果，
页面上会显示“正在测，大约等半分钟”。

### `GET /api/tools`

工具表：全量 77 个工具，白名单 49 个，分组
files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2。
数据直接解析 `docs/visualization/tool-tables.md`——那是
`scripts/vm/gen-tool-tables.py` 生成的，不另起一份；
想更新数字就重跑那个脚本，本接口每次请求现解析。

```json
{
  "generated_from": "docs/visualization/tool-tables.md",
  "generated_by": "scripts/vm/gen-tool-tables.py",
  "generated_date": "2026-12-07",
  "total": 77,
  "expected_total": 77,
  "allowlist_total": 49,
  "expected_allowlist_total": 49,
  "groups": {"files": 16, "dc": 25, "win": 17, "git": 14, "serena": 3, "ctx7": 2},
  "allowlist_by_group": {"files": 13, "dc": 19, "win": 2, "git": 10, "serena": 3, "ctx7": 2},
  "tools": [{"name": "files_1mcp_read_file", "group": "files", "read_write": "读", "allowlisted": true, "note": ""}]
}
```

### `GET /api/activity`

占位接口，给以后要做的编程仪表盘留位置，现在只返回：

```json
{"status": "todo"}
```

以后接真实数据（Muse 编程时候的状态：正在干什么、调了什么工具、
有没有审批等你、改了什么文件）。

## 探测口径对照（与 check-status.sh 一一对应）

| 接口里的项 | check-status.sh 里的函数 | 判绿条件 |
|---|---|---|
| 1mcp | `probe_1mcp` | `list-tools` 返回 77 个工具 |
| tailscale | `probe_tailscale` | 2 台设备且逐台 `authorized=true` |
| ssh | `probe_ssh` | `hostname; whoami` 有回包 |
| tasks | `probe_tasks` | `1MCP-Lab` / `1MCP-Watchdog` 均 Ready |
| watchdog | `probe_watchdog` | `watchdog.log` 最近一条非空（附当天拉起条数；死因未查是已知遗留） |
| muselink | `probe_muselink` | 任务与目录均已清理 |
| pc | `probe_ssh` 推导 | SSH 通 = 开机；睡了则 SSH 不通 |

失败只标红，不重试风暴；单项探测超时（60 秒，见 config.json）判 fail。

## 9.1b 相对 9.1 单文件版，什么没变、什么变了

没变：三个接口的路径、返回字段、每项的 `ok/status/detail`
文案、判绿口径、缓存 5 分钟 + `?refresh=1` 的行为、
启动时的打印文案、环境变量用法。
变了三处，都是任务里写明的：

1. 单文件拆成模块（上面“结构”一节），`status_server.py`
   只剩启动；`probes/` 每项一个模块，各自能单独跑；
   加了 `config.py` / `cache.py` / `api.py`。
2. 配置从代码里挪到 `server/config.json`（选 JSON 不选 YAML，
   原因见上面“配置”一节）；单项超时默认从 90 秒改成 60 秒。
3. 加了 `tests/test_probes.py` 自测脚本（21 个测试，
   `python3 tests/test_probes.py` 一遍跑完）。

另外两个沿用下来的小特点，本步没改（免得返回值悄悄变了）：
`pc-ssh.sh` 不在时 `/api/status` 里 `pc` 是 `null`（不是 skip 项）；
后台自动重测后 `cache.source` 标的是 `"manual"` 而不是 `"auto"`，
因为自动重测走的也是 `refresh=True` 那条路。

## 遗留

- 前端页面已在第 9.2 步做完（`GET /` 返回仪表盘页面），
  编程仪表盘只留了空位和 `/api/activity` 占位接口，不做功能。
- `watchdog.log` 当天拉起 5 次的死因未查（第 1 步遗留），本服务
  只如实报条数，不改判。
- 令牌、审批、沙箱不在这步做，是下一步 B 的事。
