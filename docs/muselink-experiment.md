# MuseLink 实验记录

2026-12-07 21:47 已清理：计划任务 MuseLink-Test 已注销，D:\Workspace\Muse\MuseLink 与 MuseLink-test 已删，client.py 白名单已恢复只开 Snapshot + Wait，1MCP 复查 77 个工具。

> 状态：**已测试、未接通、已清理（2026-12-07 21:47）。**
> MuseLink 是实验品，不进主方案。

## 测了什么

- 版本与位置：`MuseLink-0.5.6-windows-x64-portable.zip`
  （`D:\Workspace\Muse\MuseLink\`，2026-12-07 21:00 解压），
  可执行文件 `MuseLink\app\muse-connector.exe`（约 11 MB）。
- 部署方式：计划任务 `MuseLink-Test`（Interactive 方式跑
  `muse-connector.exe`，脚本 `D:\Workspace\Muse\MuseLink-test\start-muselink.ps1`），
  状态 Running；测试目录 `D:\Workspace\Muse\MuseLink-test\`（含 `hello.txt` 读写检查文件）。

## 结果：未接通

- 进程：清理前 `muse-connector` 在跑（本次查到 pid 5348，2026-12-07 21:02:37 启动），
  **但它没有任何 TCP 连接/监听**（`Get-NetTCPConnection -OwningProcess 5348` 返回空）——
  即进程活着，服务没起来 / 没连上。
- 端口冲突：`127.0.0.1:18790` 的监听者是独立项目 muse-hub 的 node 进程
  （与 18791 同 pid），不是 MuseLink。MuseLink 想用的 18790 已被 muse-hub 占了，
  这是它接不通的头号嫌疑；MuseLink 自身的预期端口未从其自带文档里核实，
  不能凭猜测改端口、不能当成已接通。
- 结论：曾装、曾在跑、未接通；只作实验对照，不进主方案；小文已决定清理，
  已于 2026-12-07 21:47 清理完毕（步骤 2.7 已验：任务已注销、目录已删、白名单已恢复）。

## 可学三样（只记一句）

MuseLink 可学三样安全设计：令牌、审批、沙箱。已记在项目记录，不展开写进骨架正文。

## 附带影响

- 2026-12-07 21:05 为 MuseLink 测试部署临时加回白名单的 win 桌面工具
 （Click/Type/Clipboard/Shortcut/Scroll/App），已于测试步骤结束（步骤 2.7，2026-12-07 21:47 清理）
  时删回只开 Snapshot + Wait。清理已完成（任务已注销、目录已删、白名单已恢复，第 6 步经 check-status.sh 复验通过）。
