# 拓扑图

主图源码在 `topology.mmd`（Mermaid），README 直接引用渲染。节点从左到右：
人 → 云端 → 尾网 → PC。

## 节点

| 层 | 节点 | 说明 |
|---|---|---|
| 人 | 小文 | Windows PC 使用者 |
| 云端 | Muse VM | 个人 Muse，内置 Tailscale 成员 `muse` |
| 尾网 | Tailscale 尾网 | 控制面 + DERP 中继；节点 `muse` 与 `<PC_HOSTNAME>` |
| PC | `<PC_HOSTNAME>`（Windows） | 1MCP 网关、Tailscale Serve/Funnel、SSH 服务、Desktop Commander 本地端、MuseLink（实验） |

## 连线（6 条）

| # | 连线 | 协议 / 端口 | 鉴权 | 主备 |
|---|---|---|---|---|
| 1 | Muse VM → 尾网 → PC | `https://<TAILNET_HOST>:9443/mcp` | 1MCP 鉴权 OFF（仅尾网；白名单只是客户端自我约束） | 主通道 |
| 2 | Muse VM → 运行时代理 `:3130` → 尾网 | Tailscale 代理 `CONNECT` 隧道 | 尾网成员身份 | SSH 与 1MCP 共用隧道 |
| 3 | Muse VM → PC | SSH `:22` | 密钥-only | 备用 |
| 4 | 尾网 `:9443` → PC `127.0.0.1:3050` | Tailscale Serve | 仅尾网可达 | 主通道后半段 |
| 5 | 1MCP → 六个后端 | stdio（本地进程间） | 本地配置 `mcp.json` | 主通道内部 |
| 6 | MuseLink（虚线 / 灰色） | 曾预期 `:18790`，无监听；已于 2026-12-07 21:47 清理 | — | 已测试、未接通、已清理，不进主方案 |

## 图注

- 实线是已验证通的链路；MuseLink 节点无连线、未接通，不画成通的。
- 公网 `:443` → `127.0.0.1:18791` 是独立项目 muse-hub 的入口，不属于 MuseBridge，图中只留一行备注，别动它。
- `18790` / `18791` 被独立项目 muse-hub 占着；曾是 MuseLink 冲突的原因，现 MuseLink 已清理，端口仍被独立项目 hub 占着。
- 数据来源：2026-12-07 21:12–21:25 只读实测（见 `docs/architecture.md`）。
