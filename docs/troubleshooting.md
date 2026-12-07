# 故障排查

## 兜底链

```
1MCP 不通
  → 先经 SSH 唤醒：Start-ScheduledTask 1MCP-Lab，再试 1MCP
  → 唤醒失败：直接用 SSH 干活，并告诉小文 1MCP 掉了
```

## 常见故障速查

| 现象 | 先查 | 再做 |
|---|---|---|
| 1MCP 死了 | `watchdog.log` 当天拉起次数 | 手动 `Start-ScheduledTask 1MCP-Lab` → 再查死因 |
| 看门狗没拉起来 | 计划任务状态 + `watchdog.log` 最近一条时间 | 手动拉起约 20 秒恢复，先走按需唤醒兜底 |
| 18790 冲突 | `netstat` 看 18790 监听者 | MuseLink 已清理（2026-12-07 21:47），换端口还是停测已不用再定；18790 仍被独立项目 hub 占着 |
| PC 睡了全断 | PC 状态（状态页全红时先看 PC 状态） | 只能手动唤醒，WOL 未配 |
| 断联（非睡眠） | 是否复现、是否睡眠 | 未证实 FlClash TUN，先不用管，除非复现 |
| 桌面程序闪退 | 是否走了 SSH 起有界面程序 | 改走 `dc_1mcp_start_process`；火狐崩溃后确认无 `firefox.exe` 在跑，删 `parent.lock` 与 `.startup-incomplete` 再起 |

## 已知问题（写进文档，不藏着）

| # | 问题 | 事实 | 状态 |
|---|---|---|---|
| 1 | 1MCP 当天拉起记录 5 条 | `watchdog.log` 2026-12-07 当天有 5 条 `3050 not listening, starting 1MCP-Lab`，时间 00:01、00:15、01:43、04:09、14:13；是否 5 次独立故障待核实，每次都被看门狗拉起，本次检查时 3050 正在监听 | 死因未查 |
| 2 | 看门狗曾没拉起来 | 2026-12-06 23:18–23:20 曾出现一次，手动 `Start-ScheduledTask 1MCP-Lab` 约 20 秒后恢复 | 原因未查，当时走“按需唤醒”兜底 |
| 3 | MuseLink 18790 冲突（已清理） | `:18790` 监听者是独立项目 muse-hub 的 node 进程（与 18791 同 pid），不是 MuseLink；`muse-connector` 无 TCP 监听 | MuseLink 已于 2026-12-07 21:47 清理，换端口还是停测已不用再定；18790 仍被 hub 占着 |
| 4 | win 桌面工具临时放开（已删回） | 2026-12-07 21:05 为 MuseLink 测试加回 Click/Type/Clipboard/Shortcut/Scroll/App | 已于测试结束（步骤 2.7，2026-12-07 21:47 清理）时删回，只开 Snapshot + Wait |
| 5 | 1MCP 鉴权 OFF | 见 `docs/security.md`；长期接不接 VM 侧手动 OAuth 是安全决策 | 等小文定 |
| 6 | PC 睡眠即全断，WOL 未配 | 见 `docs/architecture.md` | 另有独立目标跟进，本项目只呈现状态 |
| 7 | PC 偶发断联（非睡眠） | 怀疑 FlClash TUN，未证实 | 小文说先不用管，除非他再提 |
| 8 | DC 远程版离线未验活 | 远程版（hosted relay）自 2026-12-03 起即为实验性质，非长期路线；本次盘点未重新调它 | 要接回先跑 `list_devices` / `who_am_i` 验活 |

## 只读诊断命令

```bash
# VM 侧
python3 client/1mcp-client.py list-tools        # 期望 77 个工具
python3 client/tailscale-api.py list-devices    # 期望 2 台设备
bash scripts/vm/check-status.sh                 # 全量只读探测

# PC 侧（经 SSH，只读）
bash client/pc-ssh.sh "Get-ScheduledTask 1MCP-Lab,1MCP-Watchdog | Select-Object TaskName,State"
bash client/pc-ssh.sh "Get-Content 'D:\Workspace\Muse\1mcp-lab\watchdog.log' -Tail 5"
bash client/pc-ssh.sh "netstat -ano | Select-String '3050|18790|18791'"
bash client/pc-ssh.sh "tailscale serve status"
```
