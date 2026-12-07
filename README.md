# MuseBridge

> **版本：v0.1.0**（版本号唯一来源是 `package.json`）· 先私有仓库，脱敏验过再公开。
>
> 让云端的个人 Muse 像 Codex / Claude Code 那样，读写 Windows PC 上的代码、跑命令、看报错再改。

## 1. 项目简介

一句话：MuseBridge 是小文的个人 Muse 连 Windows PC 的方案，主通道 1MCP，
组网 Tailscale，备用 SSH。

- 适用人：自己有 Windows PC、想让 Muse 直接操作电脑的人。
- 不适用：只想聊天的用户、没有 Windows PC 的用户。
- 先看拓扑图（第 4 节）再读文字。

## 2. 快速开始

前置条件：Windows PC、Tailscale 账号、Muse VM（或任何能进尾网的客户端）、Python 3.13 / Node。

五步走（每步都可复制、都有预期输出；`client/` 是脱敏骨架，endpoint 是占位符，
直接跑会失败——下面用环境变量指向真实客户端，或先把占位符填成真实值）：

1. PC 装 Tailscale 进尾网（见 `docs/setup-tailscale.md`）。
   预期：`tailscale status` 看到 PC 与 Muse VM 共 2 台，均已授权。
2. PC 装 1MCP、配 `mcp.json`、设计划任务（见 `docs/setup-1mcp.md`）。
   预期：PC 上 `1MCP-Lab` 与 `1MCP-Watchdog` 两个计划任务都是 Ready，
   `127.0.0.1:3050` 在监听。
3. VM 配客户端连 `:9443/mcp`（`client/1mcp-client.py`，白名单 49 个工具）。
   先指定真实客户端（下面三行按你自己的实际路径填）：
   ```bash
   export MCP_CLIENT=~/workspace/custom-connectors/custom.1mcp-lab/bin/client.py
   export PC_SSH=~/workspace/ssh-setup/pc-ssh.sh
   export TAILSCALE_CLIENT=~/workspace/custom-connectors/custom.tailscale/bin/tailscale_api.py
   ```
4. 跑 `list-tools` 验 77 个工具：
   ```bash
   python3 "$MCP_CLIENT" list-tools
   ```
   预期输出：`result.tools` 共 77 个（files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2）。
   这一步通，也就证明了 Tailscale Serve `:9443` 通。
5. 跑状态页探测，7 项全绿：
   ```bash
   bash scripts/vm/check-status.sh
   ```
   预期输出：`1mcp / tailscale / ssh / tasks / watchdog / muselink / pc` 七行都是 `● 绿`
   （watchdog 绿是指“拉起机制在工作”，当天拉起记录与死因见 §5 注释，不是“从没死过”）。

快速开始只讲主通道（1MCP），SSH 备用另见第 10 节。

## 3. 架构总览

三条链路：主通道 1MCP、组网 Tailscale、备用 SSH。

| 链路 | 入口 | 协议 / 端口 | 鉴权 | 主备 / 适用 |
|---|---|---|---|---|
| 1MCP 主通道 | `https://<TAILNET_HOST>:9443/mcp` | HTTPS Serve `:9443` → `127.0.0.1:3050` | OFF（仅尾网；白名单只是客户端自我约束） | 主，日常读写 |
| Tailscale 组网 | 尾网名 `<TAILNET_HOST>` | Serve `:9443` / Funnel `:443` | 尾网成员身份 | 地基，1MCP/SSH 都依赖它 |
| SSH 备用 | `pc-ssh.sh` → `<WINDOWS_USER>@<PC_TAILNET_IP>` | SSH `:22`，经代理 `:3130` | 密钥-only | 备，装东西 / 修 1MCP / 查日志 |

1MCP 六后端：

| 后端 | 管什么 | 作用域 |
|---|---|---|
| files | 文件读写、目录、搜索 | 只限 `D:\Workspace\Muse` |
| dc | Desktop Commander 本地版 | `D:\Workspace\Muse` |
| serena | 语义代码工具 | `D:\Workspace\Muse` 下的项目 |
| ctx7 | 查最新文档 | 公开文档库，不碰本地文件 |
| git | git 操作 | 只限 `D:\Workspace\Muse\playground` 仓库 |
| win | Windows 桌面控制 | PC 桌面（交互会话） |

兜底链：1MCP 不通 → SSH 唤醒 → 再不通直接 SSH 干活并告知用户。
详见 `docs/architecture.md`。

## 4. 架构图

主图源码在 `docs/visualization/topology.mmd`，下面是同一张图的渲染（与该文件保持一致）：

```mermaid
flowchart LR
    subgraph 人
        XW[小文<br/>Windows PC 使用者]
    end
    subgraph 云端
        VM[Muse VM<br/>个人 Muse<br/>内置 Tailscale 成员 muse]
    end
    subgraph 尾网
        TN[Tailscale 尾网<br/>控制面 + DERP 中继<br/>节点 muse 与 PC_HOSTNAME]
    end
    subgraph PC["PC - PC_HOSTNAME - Windows"]
        TS[Tailscale Serve / Funnel<br/>Serve :9443 → 3050<br/>Funnel :443 → 18791（独立项目，别动）]
        MCP[1MCP 网关<br/>127.0.0.1:3050<br/>77 个工具 · 鉴权 OFF]
        SSHD[SSH 服务<br/>:22 · 密钥-only]
        DC[Desktop Commander 本地端<br/>1MCP dc 后端]
        ML[MuseLink 实验<br/>已测试 · 未接通<br/>已清理 2026-12-07 21:47]
        BACKENDS[六后端<br/>files / dc / serena<br/>ctx7 / git / win]
    end

    XW -->|使用 PC| PC
    VM -->|1MCP 主通道 https://TAILNET_HOST:9443/mcp| TN
    VM -->|SSH 备用 22 · 密钥-only<br/>经运行时代理 :3130| TN
    TN -->|Serve :9443 → 127.0.0.1:3050| TS
    TS --> MCP
    MCP --> BACKENDS
    MCP --> DC
    SSHD -.->|备用入口| PC

    classDef bad stroke:#c00,stroke-dasharray: 5 5,color:#c00;
    class ML bad;
```

每条连线标协议、端口、鉴权方式（OFF / token / 密钥）、主备关系。
MuseLink 用红色虚线标“未接通”，不画成通的；18790 曾冲突、现已随 MuseLink 清理解决，见 §6 端口表。
详见 `docs/visualization/topology.md`。

## 5. 可视化状态页

状态页是什么：一页看全链路通不通，每项一个状态灯（绿 / 红 / 灰）+ 最后检查时间 + 一键重测（只读探测）。

静态版检查项（2026-12-07 实测值写死；其中计划任务 LastRunTime 与看门狗拉起条数是第 6 步 22:20 复核值，其余是 21:12–21:25 实测值）：

| 检查项 | 状态灯 | 实测值 |
|---|---|---|
| 1MCP | ● 绿 | 3050 监听中；`list-tools` 返回 77 个工具 |
| Tailscale | ● 绿 | 尾网 2 台设备，均已授权（脚本逐台验 `authorized=true`，不只数数）；Serve `:9443` 与 Funnel `:443` 在 |
| SSH | ● 绿 | `pc-ssh.sh` 能连上 |
| 计划任务 | ● 绿 | `1MCP-Lab` / `1MCP-Watchdog` 均 Ready（LastRunTime 已核对：`1MCP-Lab` 2026-12-07 14:13:26、`1MCP-Watchdog` 2026-12-07 22:19:19，核对时间 2026-12-07 22:20 CST；Watchdog 每 2 分钟跑一次，LastRunTime 会一直往后走） |
| 看门狗 | ● 绿* | 2026-12-07 当天 `watchdog.log` 有 5 条拉起记录（00:01、00:15、01:43、04:09、14:13），是否 5 次独立故障待核实，死因未查（* 不标纯绿：拉起机制在工作不等于通道稳定） |
| MuseLink | ○ 灰 | 已清理（2026-12-07 21:47），不进主方案 |
| PC 状态 | ● 绿 | 开机（睡了则全红，提示只能手动唤醒） |

先做静态版（本次实测值写死），再做动态版（定时只读探测，每 5 分钟，失败只标红不重试风暴）。
规范见 `docs/visualization/status-page.md`，探测脚本见 `scripts/vm/check-status.sh`。

## 6. 端口表

| 端口 | 监听地址 | 进程 | 归属 / 备注 | 状态 |
|---|---|---|---|---|
| 3050 | 127.0.0.1 | node（1MCP serve） | 1MCP 本地入口 | 监听中 |
| 9443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Serve → 3050（仅尾网） | 监听中 |
| 443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Funnel → 127.0.0.1:18791（独立项目 muse-hub 的入口，别动） | 监听中 |
| 18791 | 0.0.0.0 | node（独立项目 muse-hub server.js） | 独立项目 muse-hub 服务端口 | 监听中 |
| 18790 | 127.0.0.1 | node（独立项目 muse-hub server.js，同 pid） | 独立项目 muse-hub 占着；曾冲突，现 MuseLink 已清理，端口仍被独立项目 hub 占着 | 监听中 |
| 22 | 尾网 IP（经代理 :3130 到达） | SSH 服务 | SSH 备用通道 | 可连（密钥-only） |

端口图见 `docs/visualization/ports-diagram.md`，详解见 `docs/ports.md`。

## 7. 工具表

两张表：① 1MCP 全量 77 个（分组 files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2，含读写属性）；
② VM 客户端白名单 49 个（Tier 1/2 + 拦的项，第 6 步起 `force_terminate` 与 `kill_process` 同等待遇，已删出白名单）。

每行：工具名、分组、读/写、VM 白名单（是/否）、备注（临时放开的标红 + 到期时间，如 win Click 等）。
工具表从 `list-tools` 自动生成，别手抄（`client/` 是脱敏骨架，直接跑会失败；
先填真实 endpoint，或用真实客户端）：
```bash
MCP_CLIENT=<真实客户端路径> python3 scripts/vm/gen-tool-tables.py --out docs/visualization/tool-tables.md
# 或先抓 list-tools 再生成：
python3 scripts/vm/gen-tool-tables.py --tools-json /tmp/tools.json --out docs/visualization/tool-tables.md
```
详见 `docs/tools.md` 与 `docs/visualization/tool-tables.md`，生成脚本见 `scripts/vm/gen-tool-tables.py`。

## 8. 安全与脱敏

- 安全边界：1MCP 鉴权 OFF，当前真正的防线只有尾网成员身份——尾网外够不到 `:9443`，
  但尾网内任何成员直接调 `:9443/mcp` 都能用全部 77 个工具，网关侧不鉴权、不拦。
  VM 客户端白名单只是自我约束（客户端代码里自己检查），不是防线：换个客户端、
  改一行白名单，拦的工具就全放行了。所以别把“白名单拦着”说成“调不到”。
  长期不接 OAuth 的风险敞口一直都在：尾网新设备免批（`devicesApprovalOn=false`）、
  密钥有效期 180 天，任一尾网成员失守就等于 1MCP 失守。详见 `docs/security.md`。
- 白名单原则：VM 侧 Tier 1 只读 + Tier 2 细编辑，win 只开 Snapshot + Wait；一直拦着的：
  `set_config_value`、`write_pdf`、`kill_process`、`force_terminate`（第 6 步起与 kill 同等待遇）、
  files copy/move/append、git reset/merge/checkout/remote、win 桌面控制类。完整 13 项见 `docs/tools.md`。
- 临时放开规则：为测试临时加的工具（如 win Click 等）用完即删，并在工具表里标红跟踪。
- 脱敏规则：密钥、令牌、真实尾网主机名、真实内网 IP、邮箱、PC 用户名一律不进仓库；
  统一用占位符 `<TAILNET_HOST>`、`<PC_TAILNET_IP>`、`<VM_TAILNET_IP>`、
  `<PC_HOSTNAME>`、`<WINDOWS_USER>`、`<TAILNET_OWNER>`。

公开前脱敏检查清单（12 项，全部通过才公开，任一项不过就停下来修好再验）：

- [ ] 无密钥 / 令牌
- [ ] 无真实尾网名
- [ ] 无真实内网 IP
- [ ] 无邮箱
- [ ] 无 PC 用户名
- [ ] 无真实 PC 主机名
- [ ] 配置全是模板（`config/` 下只有 `.example` 文件）
- [ ] 日志已脱敏
- [ ] 截图已脱敏
- [ ] 工具表无敏感参数
- [ ] 提交历史干净
- [ ] 占位符规则一致

详见 `docs/security.md`。

## 9. 故障排查

- 1MCP 死了：看 `watchdog.log` 当天拉起次数 → 手动 `Start-ScheduledTask 1MCP-Lab` → 再查死因
  （2026-12-07 当天 `watchdog.log` 有 5 条拉起记录，是否 5 次独立故障待核实，死因未查）。
- 看门狗没拉起来：2026-12-06 曾有一次，手动拉起约 20 秒恢复，原因未查；先走按需唤醒兜底。
- 18790 冲突：曾是 MuseLink 的预期端口，被独立项目 muse-hub 占着；MuseLink 已于 2026-12-07 21:47 清理，
  换端口还是停测已不用再定，18790 仍被 hub 占着（与本项目无关，不动）。
- PC 睡了全断：WOL 未配，只能手动唤醒；状态页全红时先看 PC 状态。
- 断联（非睡眠）：怀疑 FlClash TUN，未证实，先不用管，除非复现。
- 桌面程序闪退：SSH 会话无交互桌面，有界面程序走 `dc_1mcp_start_process` 起；
  火狐崩溃后删 `parent.lock` 与 `.startup-incomplete` 再起。

详见 `docs/troubleshooting.md`。

## 10. 备用通道与扩展

- SSH 备用：密钥-only，经代理 3130，装东西、修 1MCP、查任务/端口/日志走它，日常读写优先走 1MCP
  （一次实测中更快，仅供参考：2026-12-06 测到 1MCP 冷调用约 4.5 秒、SSH `whoami` 约 9.0 秒，
  是不同操作对比，不是同操作计时）。
- Desktop Commander 远程版：离线未用，实验性质，要接回先跑 `list_devices` / `who_am_i` 验活。
- MuseLink：实验品，未接通，不进主方案；小文已决定清理，已于 2026-12-07 21:47 清理完毕（步骤 2.7 已验）。详见 `docs/setup-ssh.md`、`docs/muselink-experiment.md`。

## 11. 贡献与版本

- 语义化版本：新功能升中间位，修 bug 升末位，大改/不兼容升首位；版本号在 `package.json`，改动记 `CHANGELOG.md`。
- 每完成一步：提交 → 推送 → 打 tag 并推 tag → CHANGELOG 记一笔。
- PR 模板强制勾选脱敏自查；推前确认分支和仓库（`git remote -v` + 当前分支）。
- git 命令行没认证时走 GitHub API 按文件推，token 不进文件、日志、汇报。

## 12. 许可证

默认 MIT，全文见 `LICENSE`。
