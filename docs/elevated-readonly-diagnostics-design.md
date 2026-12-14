# 提权助手只读诊断动作 — 设计（小文 2026-12-14 确认，开工落地）

背景：2026-12-14 排查 D 盘程序目录被删，读 USN 变更日志、列 Defender
隔离都需要管理员权限；提权助手现有动作只有改防火墙、启停服务，
只能让小文手动在管理员窗口跑脚本。小文明确不想再这样。

## 社区同类做法（2026-12-14 查）

- Admin Broker 模式是共识：主程序普通权限，提权操作拆到独立
  requireAdministrator 小程序，runas 拉起弹 UAC；只传类型化请求，
  永不传原始命令字符串；助手侧再校验一遍；IPC 用命名管道并用
  调用方 SID/PID 限制谁能连（comcomponent.com admin broker 深挖）。
- 白名单命令代理（uac-broker 类）：整串锚定匹配、拒绝词优先于
  模式、元字符强制转人工、审计日志留全命令与结果。
- 特权助手设计文档共识：不接受任意提权命令、不接受调用方选的
  信任根、不静默提权；策略封在本体里，调用方只能填枚举。
- Defender 只读查询 Get-MpThreatDetection / Get-MpThreat /
  Get-MpComputerStatus 是官方只读 cmdlet；隔离列表可用
  MpCmdRun -Restore -ListAll 只列不恢复；Defender 目录与排除项
  注册表键 2022 年后仅管理员可读，这正是需要提权的原因。
- USN 日志 fsutil usn readjournal 需管理员；事件日志
  Get-WinEvent / wevtutil qe 只读。

MB 现状已对齐大半：internal/elevated 白名单动作、参数正则校验、
批准后命令行传参（防临时文件在 UAC 等待期被同用户进程调包）、
助手侧 ParseArgs 再校验、24h 过期、审计日志。缺口两处：
1. 没有只读诊断动作（本设计补）。
2. 结果回传：runElevated 用 Start-Process -Verb RunAs -Wait，
   助手 stdout 没有回传通道，Finish 里只有 PowerShell 自身输出，
   诊断结果回不来。必须补安全回传（见下）。

## 设计

### 动作与白名单（模板写死本体，参数仅枚举）

新增 action=diagnose，diag_kind 枚举，参数全部枚举/有界整数：

| diag_kind | 模板（本体写死） | 参数枚举 |
|---|---|---|
| usn-journal | fsutil usn readjournal <盘> csv（只读） | drive ∈ 本机固定盘字母枚举（助手侧枚举校验存在且为固定盘） |
| defender-detections | Get-MpThreatDetection + Get-MpThreat 关联名称 | 无 |
| defender-quarantine | MpCmdRun -Restore -ListAll（只列） | 无 |
| defender-status | Get-MpComputerStatus / Get-MpPreference 摘要字段 | 无 |
| event-log | Get-WinEvent 指定日志最近 N 条 | log ∈ {System, Application, Microsoft-Windows-Windows Defender/Operational}；count ∈ {20,50,100,200}；level ∈ {全部, 错误警告} |
| services | 列服务名/状态/启动类型 | 无（或 state ∈ {全部, 运行中, 已停止}） |
| scheduled-tasks | 列计划任务名/状态/上次结果 | 无 |
| registry-read | 读指定键值 | key ∈ 本体白名单键清单（如 Defender Exclusions、Run/RunOnce、Uninstall 摘要），不接受任意路径 |

明确不做：任意命令字符串、任意文件路径读取、任意注册表路径、
导出/恢复隔离、清日志、改任何设置。需要新诊断项 = 改本体加枚举
+ 发版，不开后门参数。

### 流程

1. 云端 Muse 经网关发起：POST 诊断申请（diag_kind + 枚举参数 +
   purpose 人话为什么读）。网关校验枚举，生成待批请求。
   注：现有 elevated 接口在 /local/v1 下，云端账号能否发起需核
   路由权限；设计要求云端可申请、本地可批准，申请者身份记审计。
2. MB 批准卡：标题人话「允许 Muse 读取 D 盘 USN 变更日志吗」，
   内容块写清读什么（模板展开的人话版 + 枚举参数）、为什么
   （purpose）、只读声明、结果去向（回传云端 Muse + 审计）。
   批准/拒绝两按钮，同现有批准卡形态，显示在胶囊上方。
3. 小文点批准 → 网关 Start-Process -Verb RunAs 拉助手 → UAC
   弹窗 → 小文点「是」→ 助手再校验枚举 → 执行写死模板。
4. 结果回传：命名管道（固定名，诊断串行）。管道名与任何秘密
   都不进命令行——非提权启动器命令行同用户可读，独立审查实证
   nonce 经命令行可伪造结果。防伪靠网关核验管道客户端进程
   映像就是提权助手本身（GetNamedPipeClientProcessId +
   QueryFullProcessImageName），管道 DACL 限 owner+admins、
   单实例、拒远程。助手模板全绝对路径 + 钉死
   PATH/PSModulePath，防同用户预埋模块借批准提权。
   禁止结果落共享临时文件。UAC 被拒/5 分钟超时：状态
   failed，人话原因回传，不重试不绕过。
5. 输出上限：单次 256KB 截断并明说「已截断，原始约 N KB」；
   USN/事件日志默认只回最近条目摘要，明细靠缩小枚举再查。
   输出脱敏：不回传凭据类字段（注册表白名单键不含密钥类）。

### 只读保证

- 模板逐条只读：fsutil readjournal、Get-*、ListAll、列举类；
  助手代码无写文件/改注册表/启停服务路径，diagnose 分支与
  现有写动作代码隔离，测试断言模板不含写动词。
- 超时 60s 强杀；助手单次运行即退出，不常驻提权进程。

### SSH 与新动作分工（定版建议）

SSH 是管理员令牌、能跑任意命令，能力远超只读诊断；但它绕过
MB 批准卡与审计，且依赖旧组网通道（已停用方向）。分工：
- 只读排查优先走新诊断动作：有批准、有 UAC、有审计、白名单。
- SSH 降为兜底：MB/提权助手本身坏了、或诊断白名单覆盖不了的
  紧急排查，才走 SSH，且用后在 MB 补记审计说明。
- 不两条都当主通道：新动作上线并真机验收后，日常只读排查
  不再走 SSH；SSH 通道保留但定位写死为兜底，不再扩功能。

### 验收（dev 流程）

- 后端 TDD：枚举校验、模板只读断言、截断、nonce 管道回传、
  UAC 拒绝路径、过期/重复批准。
- 独立审查：白名单绕过（参数注入、枚举外值、管道伪造）、
  批准卡文案与实际模板一致性。
- 真机验收：小文亲点批准卡 + UAC 实点「是」，USN 与 Defender
  两项真读回结果；再测一次 UAC 点「否」确认干净失败。
  未真测不报完成（此前 UAC 实点一直欠账，这次一并还）。

## 小文确认（2026-12-14「可以」）

1. 白名单八项照做；注册表键四项：defender-exclusions、run、runonce、uninstall-summary。
2. 输出上限 256KB、超时 60s 照做。
3. SSH 降兜底、只读排查优先新动作，认。

## 落地接口

- 云端申请：POST /api/v1/elevated/diagnose {action:"diagnose",diag_kind,枚举参数,purpose,task_id}
  （需 exec 开关 + 新鲜汇报；只接受 diagnose，写动作仍只走本地）。
- 结果轮询：GET /api/v1/elevated/{id}（仅申请账号本人）。
- 批准：MB 工具页提权助手卡批准 → UAC 点「是」→ 助手执行写死模板 →
  命名管道（客户端映像核验+owner/admins DACL）回传 → 审计只记种类与字节数。
- SSH 分工定版：只读排查优先本动作；SSH 管理员令牌仅兜底
  （MB/助手坏、白名单覆盖不了的紧急排查），用后补记审计。
