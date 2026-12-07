# MuseBridge v0.1.0 实测记录

实测时间：2026-12-07 22:00–22:10（CST，UTC 14:00–14:10）
实测人：第 5 步临时旁聊（按 README 快速开始逐项实测）
仓库：ASTACLE/MuseBridge（私有，main 分支），实测前 33 个文件、96517 字节

## 结论先行

5 项全通：`list-tools` 77 个工具、尾网 2 台设备、SSH 能连、
`check-status.sh` 四项全绿、工具表数据与仓库一致。
修了 5 个小问题（见“修了什么”），都是文档与脚本口径不一致，
没动架构、没动 PC 配置。已知遗留见文末。

## 每步预期 vs 实际

### ① list-tools 返回 77 个工具

- 预期（README §2 第 4 步）：77 个（files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2）
- 实际：77 个，分组 files 16、dc 25、win 17、git 14、serena 3、ctx7 2，逐项一致
- 命令：`python3 <真实客户端> list-tools`（仓库里的 `client/1mcp-client.py` 是脱敏骨架，
  endpoint 是占位符，直接跑会失败，见问题 1）
- 备注：本次调用经 Tailscale Serve `:9443` 到达 1MCP，本身也证明了 Serve 通

### ② Tailscale 尾网 2 台设备在线、Serve :9443 通

- 预期（README §5）：尾网 2 台设备，均已授权；Serve `:9443` 与 Funnel `:443` 在
- 实际：`list-devices` 返回 count 2，两台均 authorized=true；
  两台最后上线均为 2026-12-07 14:00:29Z（实测前约 1 分钟内）
- 补充：Tailscale API 不直接给 online 布尔值，在线用“最后上线时间新鲜 + ① 经 Serve 成功”
  两点佐证；Serve `:9443` 通由 ① 的成功调用证明
- 端口复查（SSH 上 `Get-NetTCPConnection`）：3050 在 127.0.0.1 监听、
  9443/443 在尾网 IP 监听、18791/18790 同 pid（独立项目 muse-hub）、22 监听，
  与 README §6 端口表逐项一致

### ③ SSH 能连上

- 预期（README §5）：`pc-ssh.sh` 能连上
- 实际：`bash pc-ssh.sh "hostname; whoami"` 返回 `<PC_HOSTNAME>` / `<PC_HOSTNAME>\<WINDOWS_USER>`，
  exit 0，密钥-only，未输密码

### ④ check-status.sh 跑通、四项状态与 README 一致

- 预期（README §2 第 5 步、§5）：四项全绿
- 实际（真实客户端经环境变量传入，见脚本头注释）：
  ```
  1mcp       ● 绿  list-tools 返回 77 个工具
  tailscale  ● 绿  尾网 2 台设备，均已授权
  ssh        ● 绿  SSH 能连上，hostname/whoami 有回包
  tasks      ● 绿  1MCP-Lab / 1MCP-Watchdog 均 Ready
  ```
  `--json` 版同样四项 ok
- 另验：直接查计划任务，两项确实都是 Ready；
  看门狗日志 2026-12-07 当天拉起 5 次（00:01、00:15、01:43、04:09、14:13），
  与 README §5 写的 5 次一致

### ⑤ gen-tool-tables.py 生成的两张表与仓库一致

- 预期：生成结果与 `docs/visualization/tool-tables.md` 一致
- 实际：数据完全一致——77 个工具名、分组、读/写、白名单是/否逐行比对无差别；
  白名单 50 个，分组 files 13、dc 20、win 2、git 10、serena 3、ctx7 2
- 但有 3 处不一致（已修，见问题 2、3）：README 里的原命令直接跑会失败；
  生成器不输出仓库文件里的手写备注（“一直拦着”等）；6 个 win 工具还标着
  已过期的“临时放开”备注

## 修了什么

1. **README §2、§7 的命令跑不通**：仓库里的 `client/1mcp-client.py` 是脱敏骨架，
   `gen-tool-tables.py` 原先写死调它，README 原命令直接跑会报隧道连接错。
   修：生成器改走 `MCP_CLIENT` 环境变量指定真实客户端（白名单口径仍固定读仓库文件，
   不跟环境变量走），README 两处命令改成带 `MCP_CLIENT` 的写法，并补了
   `--tools-json` 的替代写法。
2. **生成器输出与仓库文件对不上**：仓库文件里的“一直拦着”备注、
   `start_process` 备注、表 2 分组汇总、生成时间行都是手写的，生成器跑出来没有。
   修：生成器补了 `BLOCKED_NOTES`（12 个一直拦着的工具）、`start_process` 备注、
   表 2 改成分组汇总、补生成时间行；重跑后与仓库文件逐字节一致
   （只差生成时间行的措辞，见下）。
3. **6 个 win 工具的“临时放开”备注过期了**：2026-12-07 21:05 为 MuseLink 测试临时加回的
   Click/Type/Clipboard/Shortcut/Scroll/App，步骤 2.7 已删回只开 Snapshot + Wait，
   但生成器和仓库表里还标着“临时放开，测试结束删回”。
   修：生成器删了 `TEMPORARY` 标注，重新生成了表，这 6 行备注已清空。
4. **`check-status.sh` 计划任务检查太松**：只 grep 一个 "Ready" 就判全绿，
   一个任务没 Ready 也能蒙混过关。修：改成要求至少 2 个 Ready 才判绿；
   改完重跑，四项仍全绿。
5. **MuseLink 清理状态前后不一致**：`muselink-experiment.md` 开头已写“2026-12-07 21:47 已清理”，
   但正文还写“已决定清理（清理结果待监督员验过后补）”；README §5 状态页、
   §10、拓扑图里 MuseLink 还写“进程在跑”。
   修：实验记录两处改成“已测试、未接通、已清理（2026-12-07 21:47）”；
   README §10、“§5 状态页”、拓扑图 MuseLink 节点同步改成已清理。

重生成后的表与旧仓库文件只差 3 处，都是上面修掉的：生成时间行措辞、
6 行过期“临时放开”备注清空、表 2 引言里“第 3 步自测时从复制来的文件数出”
一句简化。工具名、分组、读/写、白名单 50 个无任何差别（第 5 步时；
第 6 步起白名单 49 个，见文末附录）。

## 没修什么

- 1MCP 2026-12-07 当天 `watchdog.log` 有 5 条拉起记录，是否 5 次独立故障待核实，
  死因未查（看门狗日志只有“3050 不监听，拉起”，无死因）：
  要查 PC 端日志，不在第 5 步的小修范围，留给以后。
- 仓库里的 `client/1mcp-client.py` 直接跑仍会失败（脱敏骨架，endpoint 是占位符）：
  这是设计如此（不进真实值），README 已写明怎么跑，不改骨架本身。
- `check-status.sh` 的 Tailscale 检查只认设备数 = 2，不直接验 Serve 端口：
  Serve 通由 ① 的 `list-tools` 成功调用佐证，脚本本身没改。
  （第 6 步已改：脚本逐台验 `authorized=true` 才判绿，见附录。）

## 已知问题

- 1MCP 2026-12-07 当天 `watchdog.log` 有 5 条拉起记录，是否 5 次独立故障待核实，死因未查（见上）。
- Tailscale API 不返回 online 布尔值，在线状态靠最后上线时间 + 经 Serve 的实测佐证。
- MuseLink 已清理，但 18790 端口仍被独立项目 muse-hub 占着（与本项目无关，不动）。

## 自测

- 仓库 `list-tree`：34 个文件（含本文件），与本地一致
- tag `v0.1.0`：第 5 步时指向 main 的 SHA e651de59（已核对一致）；但该旧 commit 含脱敏泄漏，
  第 6 步已把 tag 重指到最终 main SHA，见文末附录
- README 里的命令都跑过，结果见上
- 脱敏复查：grep 真实主机名、用户名、尾网名、内网 IP、邮箱、私钥头 0 命中
  （2026-12-07 22:07 补查发现第 38 行曾写真实主机名/用户名，已改成占位符；
  注意：旧 commit 里那行真实值还在，公开前须重建干净历史或删库重推）

## 附录：第 6 步审核修复后复验（2026-12-07 22:15–22:30 CST）

按专用审核旁聊的报告逐项修完后的复验结果：

- S2 `config/mcp.json.example`：已按 PC 真实 `%APPDATA%\1mcp\mcp.json`（SSH 只读读出全文）
  逐项重写——六后端齐全，每个都有 `"type": "stdio"` 和 tags；
  serena args 与真实一致（`uvx --python 3.13 --from git+https://github.com/oraios/serena
  serena start-mcp-server --context desktop-app`）；files / dc / ctx7 的 args 是
  1mcp-lab 下 `node_modules` 里绝对 `dist/index.js` 路径（模板里用 `<PATH>` 标路径段）；
  顶上非标准键 `_how_to_use` 已删，用法改写进 `docs/setup-1mcp.md`。
  核对：按模板配完、`list-tools` 能通 77 个（真实客户端跑过，见下）。
- S3 `force_terminate`：已从白名单删掉，与 `kill_process` 同等待遇。
  仓库 `client/1mcp-client.py` 与真实 VM 客户端两处同步，白名单重数 49 个
  （files 13 / dc 19 / git 10 / serena 3 / ctx7 2 / win 2）；
  `docs/tools.md`、根 `ARCHITECTURE.md`、工具表全库统一，工具表已重生成。
- S4 安全章节：`docs/security.md`、`docs/architecture.md`、根 `ARCHITECTURE.md` §8.3
  已改写——白名单是自我约束、不是防线；真正防线只有尾网成员身份；
  直接调 `:9443/mcp` 能用全部 77 个工具；已补尾网新设备免批
  （`devicesApprovalOn=false`，第 6 步经 Tailscale API 再验）与密钥有效期 180 天
  两个叠加风险；长期不接 OAuth 的风险敞口已写清。
- S5 README 快速开始：§2 第 4 步已改成可复制的完整命令链（`MCP_CLIENT` /
  `PC_SSH` / `TAILSCALE_CLIENT` 环境变量写法），每步写了预期输出；
  §5 状态页 7 项与 `check-status.sh` 的 7 项已对齐（脚本第 6 步补了 watchdog /
  muselink / pc 三项探测，Tailscale 改成逐台验 `authorized=true`）；
  `docs/setup-1mcp.md` 已补 1MCP 安装命令（`npm install`，在 `D:\Workspace\Muse\1mcp-lab` 里装）。
  快速开始逐命令跑过：`list-tools` 77 个，`check-status.sh` 7 项全绿。
- S1 脱敏：全库重查真实主机名、用户名、尾网名、内网 IP、邮箱、私钥头 0 命中。
  脱敏 grep 清单已把主机名、用户名明确列入 pattern（`STRUCTURE.md` §6 检查方法、
  本文件自测段）。历史问题仍在：旧 commit 含泄漏，tag 已重指到最终 main SHA，
  但旧 commit 还在历史里；公开前二选一（重建干净历史 / 删库重推）待小文定，本步不动历史。
- G1 MuseLink 清理状态：topology.mmd、topology.md、status-page.md、ports.md、
  ports-diagram.md、troubleshooting.md（#3/#4 已关闭）、tools.md、security.md、
  README、根 `ARCHITECTURE.md` 全库同步成已清理过去时；18790 行已改成
  “曾冲突，现 MuseLink 已清理，端口仍被独立项目 hub 占着”；README 图与 topology.mmd 一致。
- G2 看门狗：已改成“12-07 当天 `watchdog.log` 有 5 条拉起记录（00:01、00:15、01:43、
  04:09、14:13），是否 5 次独立故障待核实，死因未查”；LastRunTime 已核对
  （`1MCP-Lab` 2026-12-07 14:13:26、`1MCP-Watchdog` 2026-12-07 22:19:19，
  核对时间 2026-12-07 22:20 CST）；看门狗状态灯附注不标纯绿。
- G3 速度：4.5 秒 vs 9.0 秒已降级为“一次实测，仅供参考”，注明是不同操作对比；
  `docs/setup-ssh.md` 的“更快”同理。
- G4 项目记录：根 `ARCHITECTURE.md` 来源表 9 条连线改 6 条；`STRUCTURE.md` 已删
  `start-muselink.ps1` 引用（该文件从未进仓库）、LICENSE 改成已批 MIT；
  `INVENTORY.md` 已加注“快照时间 2026-12-07 21:25，之后变化见 PROJECT-RECORD”。
  （`PROJECT-RECORD.md` 本步不动。）
- G5：`check-status.sh` 已补探测项（watchdog / muselink / pc）并逐台验 authorized，
  与状态页文案对齐；Tailscale 判绿现在是真验授权，不再只认设备数。
- G6：本文件数字已逐一核对改掉——第 5 步修了 5 个问题（不是 4 个）、
  `BLOCKED_NOTES` 第 5 步时 12 个（不是 11 个）、tag 句改成本段的已核实状态。
- G7：`dc-client.py` 白名单实数 24 个（不是文档写的 25 个）；逐个数过是 24，
  差 1 个无法从离线的远程版服务器（2026-12-03 返回 35 个工具）对应出具体是哪一个，
  以文件实数为准；文件头已写明“实验/离线/勿直接启用”，文件保留（理由：它是真实连接器
  客户端的脱敏复制，删了就没对照；头上已标明别直接启用）。
- G8：本地无 `__pycache__` / `.pyc`；推送前用 `list-tree` 核对远端文件清单（见下）。
- G9：工具表末尾 prose 已补全 13 个一直拦着的项（第 6 步起含 `force_terminate`），
  另加 win 桌面控制类一组。
- 单文件读上限：仍待核实，保持诚实写法，不编数字（`docs/tools.md` 已写明）。
- 重推与 tag：全部修完推到 ASTACLE/MuseBridge main，`list-tree` 核对 34 个文件；
  tag `v0.1.0` 已重指到最终 main SHA（DELETE 旧 tag 再 POST 新 tag），GET 核对
  tag SHA 与 main 一致。最终 SHA 不写进本文件：写 SHA 就要再推一次文件，
  main SHA 又会变；最终 SHA 见第 6 步给监督员的汇报。
  （旧 tag 曾指 `e651de59ce96fa5e9694b2d4065568335bbeb47c`。）
