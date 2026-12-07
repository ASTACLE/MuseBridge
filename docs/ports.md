# 端口总表

来源：2026-12-07 21:12–21:25 PC `netstat -ano` / `Get-NetTCPConnection` 实测。
端口图见 `docs/visualization/ports-diagram.md`。

| 端口 | 监听地址 | 监听者 / 进程 | 归属 / 通向哪里 | 状态 |
|---|---|---|---|---|
| 3050 | `127.0.0.1` | node（1MCP serve） | 1MCP 本地入口 | 监听中 |
| 9443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Serve → `127.0.0.1:3050`（仅尾网） | 监听中 |
| 443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Funnel → `127.0.0.1:18791`（独立项目 muse-hub，公网可达，别动） | 监听中 |
| 18791 | `0.0.0.0` | node（独立项目 muse-hub `server.js`） | 独立项目 muse-hub 服务端口，不属于 MuseBridge | 监听中 |
| 18790 | `127.0.0.1` | node（独立项目 muse-hub `server.js`，与 18791 同 pid） | 独立项目 muse-hub 占着；曾冲突，现 MuseLink 已清理，端口仍被独立项目 hub 占着 | 监听中 |
| 22 | 尾网 IP（经代理 `:3130` 到达） | SSH 服务 | SSH 备用通道 | 可连（密钥-only） |

补充（不在主链路，只记一笔）：

| 端口 | 监听地址 | 归属 | 状态 |
|---|---|---|---|
| 20128 | `127.0.0.1` | 9Router Electron 壳 dashboard（`D:\Workspace\Muse\9RouterApp`，2026-12-03 已验证） | 不在主链路 |
| 24283 | `127.0.0.1` | Serena dashboard | 不在主链路 |
| 3130 | VM 运行时代理 | Tailscale 代理端口（SSH 与 1MCP 共用隧道） | 代理端口，不是 PC 监听端口 |
| 8443 | — | Tailscale Serve 残留监听 | 已废弃不用 |

注意：MuseLink 清理前进程 `muse-connector` 在跑，但它没有任何 TCP 连接 / 监听，
所以上表没有属于 MuseLink 的监听端口。18790 不是 MuseLink 在监听，是独立项目 muse-hub 占着。
MuseLink 已于 2026-12-07 21:47 清理（任务已注销、目录已删）。
