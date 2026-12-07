# 架构详解

> 盘点基准：2026-12-07 21:12–21:25 CST 只读实测。占位符：
> `<TAILNET_HOST>` 尾网主机名、`<PC_TAILNET_IP>` PC 尾网 IP、
> `<VM_TAILNET_IP>` Muse VM 尾网 IP、`<PC_HOSTNAME>` PC 主机名、
> `<WINDOWS_USER>` Windows 用户名、`<TAILNET_OWNER>` 尾网所有者。
> `127.0.0.1` 是本机回环地址，不是内网 IP。

## 一句话定位

让云端的个人 Muse 像 Codex / Claude Code 那样，读写 Windows PC 上
`D:\Workspace\Muse` 里的代码、跑命令、看报错再改——主通道是 1MCP，
组网是 Tailscale，备用是 SSH，MuseLink 是未接通的实验品，不进主方案。

拓扑图见 `docs/visualization/topology.md` 与 `topology.mmd`。

## 三条链路

### 链路一：1MCP 主通道（默认走这条）

- 入口：Muse VM 侧 `client/1mcp-client.py`，endpoint `https://<TAILNET_HOST>:9443/mcp`。
- 协议 / 端口：HTTPS 经 Tailscale Serve `:9443` → PC 本地 `127.0.0.1:3050`；
  1MCP 本地监听 `127.0.0.1:3050`，进程为 `node.exe`。
- 部署：PC `D:\Workspace\Muse\1mcp-lab`，包 `@1mcp/agent` 0.40.3，
  配置 PC `%APPDATA%\1mcp\mcp.json`。
- 鉴权：**OFF**。Muse 后端 OAuth 够不到 tailnet-only 主机，注册失败；
  当前真正的防线只有尾网成员身份（见 `docs/security.md`）：尾网内任何成员
  直接调 `:9443/mcp` 都能用全部 77 个工具，VM 客户端白名单只是自我约束，
  不是服务器侧的拦。OAuth 元数据存在（issuer `https://<TAILNET_HOST>/`，scope `tag:readonly`），
  以后想接可再走 VM 侧手动流程。这是安全决策，等小文定。
- 速度：2026-12-06 一次实测，1MCP 冷调用约 4.5 秒，SSH `whoami` 约 9.0 秒——
  是不同操作对比，仅供参考，不要读成“1MCP 比 SSH 快一倍”。
- 已知坑：绑非 loopback 主机（尾网 IP / `0.0.0.0`）起不来，
  即使加 `--allow-unauthenticated-network`；`--enable-auth` + http external-url 也失败；
  auth + https external-url + loopback 才行；Host 头校验要求 `--external-url` 写尾网名。
- 启动：计划任务 `1MCP-Lab`，登录时触发，静默起
  `wscript start-1mcp-hidden.vbs` → `powershell start-1mcp.ps1` → `1mcp serve`，
  日志 `D:\Workspace\Muse\1mcp-lab\serve-task.log`。
  静默起是为了让 Snapshot 能在交互会话里工作。

### 链路二：Tailscale 组网（地基，不是应用）

- 定位：组网层。1MCP 和 SSH 都跑在它上面；没有尾网，两条通道都不通。
- 成员：尾网 2 台，均已授权——PC（Windows，`<PC_HOSTNAME>` / `<TAILNET_HOST>`，
  客户端 1.106.3）与 Muse VM（`muse`）。
  尾网设置：新设备不用手动批（`devicesApprovalOn=false`），密钥有效期 180 天。
- Serve / Funnel 分工（别弄混）：
  - **Serve（仅尾网）**：`https://<TAILNET_HOST>:9443` → `127.0.0.1:3050`，是 **1MCP** 的入口。
    8443 曾有个残留监听，已废弃不用。
  - **Funnel（公网）**：`https://<TAILNET_HOST>`（即 `:443`）→ `127.0.0.1:18791`，
    是独立项目 muse-hub 的入口，不属于 MuseBridge，别动。
- PC 睡眠会断掉所有远程通道；Wake-on-LAN 未配，睡了只能等小文手动唤醒。
- PC 偶发断联（非睡眠，怀疑与 FlClash TUN 有关，未证实），小文 2026-12-03 说先不用管，除非他再提。

### 链路三：SSH 备用通道（修东西、兜底用）

- 定位：备用门。装东西、修 1MCP、查计划任务 / 端口 / 日志都走它；
  日常文件读写优先走 1MCP（一次实测中更快，仅供参考，见链路一速度）。
- 入口：`client/pc-ssh.sh "<PowerShell 命令>"`，以 `<WINDOWS_USER>@<PC_TAILNET_IP>` 登录。
- 协议 / 端口：SSH `:22`。
- 鉴权：密钥-only（`~/.ssh/id_ed25519`，`IdentitiesOnly=yes`，`BatchMode=yes`，
  `StrictHostKeyChecking=accept-new`）；密码登录已禁。
- 传输：经运行时 Tailscale 代理——`client/proxy-connect.py` 对目标做
  `CONNECT <host>:22`，代理端口 3130；`HTTPS_PROXY` 从环境变量读，不在命令行放凭据。
- SSH 会话没有交互桌面，有界面程序会立刻闪退（见 `docs/troubleshooting.md`）。

### 三条链路对照表

| 链路 | 入口 | 协议 / 端口 | 鉴权 | 主备 / 适用 |
|---|---|---|---|---|
| 1MCP 主通道 | `https://<TAILNET_HOST>:9443/mcp` | HTTPS Serve `:9443` → `127.0.0.1:3050` | OFF（仅尾网；白名单只是客户端自我约束） | 主，日常读写 |
| Tailscale 组网 | 尾网名 `<TAILNET_HOST>` | Serve `:9443` / Funnel `:443` | 尾网成员身份 | 地基，1MCP/SSH 都依赖它 |
| SSH 备用 | `pc-ssh.sh` → `<WINDOWS_USER>@<PC_TAILNET_IP>` | SSH `:22`，经代理 `:3130` | 密钥-only | 备，装东西 / 修 1MCP / 查日志 |

## 1MCP 六后端

配置来源：PC `%APPDATA%\1mcp\mcp.json`。六个后端都由 1MCP 网关经 stdio 调起，
作用域一律以 `D:\Workspace\Muse` 为界（git 例外）。
六后端的准确启动形式（每个后端 `"type": "stdio"`、tags、args）以 `config/mcp.json.example`
为准，第 6 步已按 PC 真实 `%APPDATA%\1mcp\mcp.json` 逐项核对：
files / dc / ctx7 的 args 是 1mcp-lab 下 `node_modules` 里绝对 `dist/index.js` 路径
（模板里用 `<PATH>` 标 1mcp-lab 路径段），serena / git / win 走 `uvx --python 3.13`。

| 后端 | 启动方式 | 管什么 | 作用域 | 读写属性 |
|---|---|---|---|---|
| `files` | node `@modelcontextprotocol/server-filesystem` 2.4.1 | 文件读写、目录、搜索 | 只限 `D:\Workspace\Muse` | 本身不是只读，靠客户端白名单拦写操作（自我约束，网关侧不拦）；tag `readonly` |
| `dc` | node `@wonderwhy-er/desktop-commander` ^0.3.4 | Desktop Commander 本地版 | `D:\Workspace\Muse`（约定；设备 allowlist 是 `D:\Workspace`） | 读写都有；tag `code` |
| `serena` | uvx（Python 3.13）`--from git+https://github.com/oraios/serena serena start-mcp-server --context desktop-app` | 语义代码工具 | `D:\Workspace\Muse` 下的项目 | 读 + 语义操作；tag `code`；自动弹窗已关，dashboard `127.0.0.1:24283` |
| `ctx7` | node `@upstash/context7-mcp` ^4.9.2 | 查最新文档 | 公开文档库（不碰本地文件） | 只读查询；tag `docs` |
| `git` | uvx（Python 3.13）`mcp-server-git` | git 操作 | 只限 `D:\Workspace\Muse\playground` 仓库 | 读写都有，但 reset / merge / checkout / remote 被 VM 客户端白名单拦住（客户端侧）；tag `code` |
| `win` | uvx（Python 3.13）`windows-mcp==0.6.9` | Windows 桌面控制 | PC 桌面（交互会话） | 读写 / 控制都有，但 VM 白名单只开 Snapshot + Wait（客户端侧）；tag `desktop` |

## 兜底链

```
1MCP 不通
  → 先经 SSH 唤醒：Start-ScheduledTask 1MCP-Lab，再试 1MCP
  → 唤醒失败：直接用 SSH 干活，并告诉小文 1MCP 掉了
```

看门狗：任务 `1MCP-Watchdog`，Ready，每 2 分钟跑 `watchdog-1mcp.ps1`：
3050 没监听就记 `watchdog.log` 并 `Start-ScheduledTask 1MCP-Lab`；
以 SYSTEM（session 0）跑，不弹窗口。

## 能力边界（摘要）

能做的、做不了的、明确不做的完整清单见 `docs/tools.md`（工具能力）
与 README 第 9 节。核心三条：PC 睡了全断（WOL 未配）、1MCP 鉴权 OFF
靠尾网兜底（白名单只是客户端自我约束）、有界面程序不能走 SSH 起（走 `dc_1mcp_start_process`）。
