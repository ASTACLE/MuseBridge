# 安全与脱敏

## 安全边界

- **1MCP 鉴权 OFF，当前真正的防线只有尾网成员身份**：尾网外够不到 `:9443`，
  这是目前唯一一层服务器侧的保护。尾网内则没有任何服务器侧鉴权：
  任何尾网成员直接调 `https://<TAILNET_HOST>:9443/mcp`，都能用全部 77 个工具，
  网关不验身份、不查白名单。
- **VM 客户端白名单是自我约束，不是防线**：白名单只在 `client/1mcp-client.py`
  的代码里检查，换一个客户端、改一行白名单、甚至直接发 HTTP 请求，
  拦的工具就全放行了。白名单被改、被绕过，才是真正的风险点——
  所以白名单的改动要走项目流程、改后贴 diff，临时放开用完即删；
  但再怎么管白名单，也管不住尾网里别的成员。
- **两个叠加风险**（2026-12-07 第 6 步经 Tailscale API 再验，仍是现状）：
  尾网新设备免批（`devicesApprovalOn=false`，新设备不用手动批就能进尾网），
  加上设备密钥有效期 180 天（`devicesKeyDurationDays=180`）——
  一台新设备悄悄进来、一个密钥用半年，任一尾网成员失守就等于 1MCP 失守，
  而失守的成员能直接调全部 77 个工具。
- **长期不接 OAuth 的风险敞口**：OAuth 元数据存在（issuer `https://<TAILNET_HOST>/`，
  scope `tag:readonly`），但 Muse 后端够不到 tailnet-only 主机，一直没接。
  只要不接，上面两条就一直成立：没有按调用方、按工具、按作用域的服务器侧鉴权，
  没有审计日志能分清“谁调了什么”。接不接是安全决策，等小文定；
  不接不是“暂时将就”，是持续敞口，文档里不把它写成已解决。
- **谁能进**：尾网成员 PC（`<PC_HOSTNAME>` / `<TAILNET_HOST>`）与 Muse VM（`muse`），
  尾网 2 台，均已授权；SSH 密钥持有者才能以 `<WINDOWS_USER>@<PC_TAILNET_IP>` 登录。
- **谁不能进**：尾网外的人够不到 `:9443`，也够不到 PC 的 `127.0.0.1:3050`；
  没有 SSH 密钥的人连不上 `:22`（密码登录已禁）。
  但注意：这份“不能进”只对尾网外成立；尾网内成员不受 VM 白名单约束。
- **出了尾网会怎样**：出了尾网，`:9443` 的 1MCP 入口直接够不到——不是“鉴权失败”，是“到不了”。
  公网可达的只有 Funnel `:443` → `127.0.0.1:18791`，那是独立项目 muse-hub 的入口，
  不属于 MuseBridge，别动；本项目不经它走，也不承诺它的工具与鉴权。

## 白名单原则

VM 侧 Tier 1 只读 + Tier 2 细编辑，win 只开 Snapshot + Wait；一直拦着的：
`set_config_value`、`write_pdf`、`kill_process`、`force_terminate`（第 6 步起与 kill 同等待遇）、
files copy/move/append、git reset/merge/checkout/remote、win 桌面控制类。
完整 13 项见 `docs/tools.md`。重申：这份清单是 VM 客户端的自我约束，
不是服务器防线，尾网内直接调 `:9443/mcp` 不受它约束。

## 临时放开规则

- 临时放开只在小文逐次批准的步骤里加，用完即删，恢复只开 Snapshot + Wait。
- 临时放开的工具要在工具表里标红 + 记到期时间（如 win Click 等）。
- 本次实例：2026-12-07 21:05 为 MuseLink 测试临时加回的
  win Click/Type/Clipboard/Shortcut/Scroll/App，已于测试步骤结束（步骤 2.7，
  2026-12-07 21:47 清理）时删回，恢复只开 Snapshot + Wait。

## 脱敏规则（公开前必验）

密钥、令牌、真实尾网主机名、真实内网 IP、邮箱、PC 用户名一律不进仓库。
统一用六个占位符：

| 占位符 | 含义 |
|---|---|
| `<TAILNET_HOST>` | 尾网主机名 |
| `<PC_TAILNET_IP>` | PC 的尾网 IP |
| `<VM_TAILNET_IP>` | Muse VM 的尾网 IP |
| `<PC_HOSTNAME>` | PC 主机名 |
| `<WINDOWS_USER>` | Windows 用户名 |
| `<TAILNET_OWNER>` | 尾网所有者 |

配置全是 `.example` 模板，无真实 `mcp.json`、无真实 SSH config、无真实 Tailscale 配置。
日志、截图、提交历史也要脱敏：`watchdog.log`、serve 日志、客户端日志里的
主机名 / IP / 用户名已替换或删除；截图里无真实主机名 / IP / 用户名 / 邮箱；
`git log` 里没有含敏感信息的旧提交，如有，用新仓库重建历史，不直接公开旧历史。

公开前逐项打勾（12 项，见 README 第 8 节），全部通过才公开；任一项不过就停下来修好再验。
