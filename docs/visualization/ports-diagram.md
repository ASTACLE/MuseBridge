# 端口图

横轴端口号，纵轴进程。每块牌子含监听地址、进程、归属、状态。
数据来源：PC `netstat -ano` / `Get-NetTCPConnection`（只读，定时采）。
静态版数据是 2026-12-07 21:12–21:25 的实测值。

## 端口牌

| 端口 | 监听地址 | 进程 | 归属 / 通向哪里 | 状态 |
|---|---|---|---|---|
| 3050 | 127.0.0.1 | node（1MCP serve） | 1MCP 本地入口 | 监听中 |
| 9443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Serve → 127.0.0.1:3050（仅尾网） | 监听中 |
| 443 | 尾网 IP（tailscaled） | tailscaled | Tailscale Funnel → 127.0.0.1:18791（独立项目 muse-hub，公网可达，别动） | 监听中 |
| 18791 | 0.0.0.0 | node（独立项目 muse-hub server.js） | 独立项目 muse-hub 服务端口，不属于 MuseBridge | 监听中 |
| 18790 | 127.0.0.1 | node（独立项目 muse-hub server.js，与 18791 同 pid） | 独立项目 muse-hub 占着；曾冲突，现 MuseLink 已清理，端口仍被独立项目 hub 占着 | 监听中 |
| 22 | 尾网 IP（经代理 :3130 到达） | SSH 服务 | SSH 备用通道 | 可连（密钥-only） |

## 不在主链路的端口（只记一笔）

| 端口 | 监听地址 | 归属 | 状态 |
|---|---|---|---|
| 20128 | 127.0.0.1 | 9Router Electron 壳 dashboard（2026-12-03 已验证） | 不在主链路 |
| 24283 | 127.0.0.1 | Serena dashboard | 不在主链路 |
| 3130 | VM 运行时代理 | Tailscale 代理端口（SSH 与 1MCP 共用隧道） | 代理端口，不是 PC 监听端口 |
| 8443 | — | Tailscale Serve 残留监听 | 已废弃不用 |

## MuseLink 没有端口牌

`muse-connector` 进程清理前在跑（2026-12-07 21:02:37 启动），但没有任何 TCP 连接 / 监听，
所以上表没有属于 MuseLink 的监听端口。18790 不是 MuseLink 在监听，是独立项目 muse-hub 占着。
MuseLink 已于 2026-12-07 21:47 清理。

## 图表源码（示意）

```mermaid
flowchart LR
    P3050["3050 · 127.0.0.1 · node · 1MCP · 监听中"]
    P9443["9443 · 尾网 IP · tailscaled · Serve → 3050 · 监听中"]
    P443["443 · 尾网 IP · tailscaled · Funnel → 18791 · 监听中"]
    P18791["18791 · 0.0.0.0 · node · 独立项目 muse-hub · 监听中"]
    P18790["18790 · 127.0.0.1 · node · 独立项目 muse-hub 占着 · 冲突"]
    P22["22 · 尾网 IP · SSH · 密钥-only · 可连"]
    P3050 --> P9443
    P443 --> P18791
```
