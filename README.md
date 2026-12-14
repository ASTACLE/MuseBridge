# MuseBridge

> **项目定位（2026-12-12 定）：只为作者本人个人服务。** 这是作者自用的
> 个人工具，不面向公众、不做推广、不承诺对他人可用或提供支持。仓库保持
> 公开仅为了让作者自己的新 Muse 账号能读取接入文档（ONBOARDING.md），
> 发行包（Releases）只供作者自己的其他电脑安装。

把作者的 Muse 连到他 Windows 电脑的桌面程序。核心三件事：**看得见**
（Muse 在干什么、哪一步、改了什么）、**连得稳**（断了自动恢复）、
**传得快**（git 同步代替传文件）。批准在 Muse 里完成；MuseBridge
管账号、授权目录、工具开关和强制汇报。发动机是 1MCP，外壳全部自己写。

当前版本见 `version.txt` 与 [CHANGELOG.md](CHANGELOG.md)。

## 现在能干什么

- **任务页（反馈流）**：计划清单打钩、工具活动分组折叠成灰字小结行、
  改动汇总 + diff + 可撤销、一行活状态；可发纠偏、暂停、停止。
  写/执行类调用必须先报计划领任务编号，不汇报网关拒绝（403）。
- **账号管理**：连接列表一行一个 Muse（头像、在线状态、最后活动、
  当前任务、权限人话一行），点行展开改权限目录，停用/移除直接可见。
  添加 = 发邀请：点一下自动复制接入提示词，对方敲门自报名字头像设备后
  变待批准行，批准时选权限（默认只读、执行不勾）与目录；邀请一次
  性、30 分钟过期，不能提前批准。接入说明见 [ONBOARDING.md](ONBOARDING.md)。
- **工具**：只管理已安装工具（按来源分组，开关真生效、同步 1MCP
  配置热加载，关掉工具消失、调用被拒；一键测试真调用并说清测了什么；
  可卸载）。没有插件市场——个人专用，要装新插件叫 Muse 装。
- **网关**：Go 后端监听 `127.0.0.1:18080`，经 EasyTier 虚拟
  局域网（Link，唯一远程通道；尾网备用已于 2026-12-13 移除，
  不再挂 Tailscale Serve、没有备用入口）供 Muse 调用；文件读写、
  搜索、命令执行都过授权目录硬边界。
- **原生窗口**：MyGo 壳，双击打开，关窗藏托盘，单实例。

## MuseMesh（多 Muse 矩阵互联）

每个 Muse 的云端电脑装一个节点工具（单文件 `musemesh`，独立仓库
[ASTACLE/MuseMesh](https://github.com/ASTACLE/MuseMesh)，独立版本号
管理），一条命令部署：托管 EasyTier no-tun 进 Link
内网、哨兵盯项目真改动、心跳与叙事汇报、加密持有节点身份；
MuseBridge 做星型总控中枢（邀请/批准/吊销、路由、审批、审计），
账号页即节点总控页。新账号接入只做两件事：粘贴账号页生成的短
提示词、在 MB 点批准——节点工具自生成密钥对经大阪 https 敲门
入口敲门，批准后 MB 把组网配置（接入密钥、Link 密码、虚拟
IP、初始节点）加密下发（协议 v2），密钥不进提示词、不进聊天、
不用填安全对话框。设计定版、接入步骤、节点工具手册见 MuseMesh
独立仓库（ONBOARDING.md / docs/）；本仓 [ONBOARDING.md](ONBOARDING.md)
只留短提示词与指针。两边协议 v2 同步规则见 MuseMesh 仓
`docs/protocol.md`。

如实说明成熟度，不夸大：

- **已落地**：节点骨架、加密身份、敲门对接现有邀请/批准接口、
  本地回环 API（`/status /report /watch /knock`，强制回环）、
  哨兵/心跳/汇报转发、EasyTier no-tun 托管、MB 侧节点注册表。
  `onboarded` 只在密钥经 MB 鉴权通过后为真。
- **已落地并经本地端到端实测，真机/副账号待验**：文件互传（经 MB 中继转发、
  SHA256 校验、落点限授权目录）、远程文件夹（默认只读、写/删
  单独授权）、任务下发、跨账号直连执行（逐节点默认关的实验项、
  每次批准或白名单、全审计）、自动更新（清单+校验+回滚）、
  吊销/轮换。接口形状以当前版本 `musemesh --help` 与本地 API
  实际返回为准；全新账号一条命令部署未经真机实测前不承诺。
- **数据面口径**：控制与审计永远经 MB；文件等数据面当前经 MB
  中继转发，**P2P 直连未承诺**（云端出网受限、直连成功率以
  实测为准），打不通经大阪中继兜底。大阪只保留初始节点/中继
  角色，不再需要公网网关入口。
- **不用时降级**：手动 EasyTier 组网、连接器汇报、哨兵脚本、
  分片传文件（见 ONBOARDING 附录）；矩阵能力全无，MB 本体
  功能不缺。节点工具是随仓库走的标准件（单文件、参数化、
  不写死本机信息），不是单台 VM 的特调。

## 下载安装（另一台电脑装这套）

1. 打开 [Releases](https://github.com/ASTACLE/MuseBridge/releases)，
   下载最新版 `MuseBridge-vX.Y.Z-Setup.exe`（可对照
   `SHA256SUMS.txt` 校验完整性），双击安装。装到当前用户目录
   （`%LOCALAPPDATA%\Programs\MuseBridge`），不用管理员权限；
   装完有开始菜单快捷方式，卸载在「设置 → 应用」里。
2. 包里带自带安装器，不用另装 Go/Node；第一次初始化会自动拉取
   最新版 1MCP 和各个工具并保持自动更新，等几分钟工具页齐全。
   窗口打不开先装 Microsoft Edge WebView2 Runtime。安装包未做
   代码签名，Windows 可能提示未知发布者，确认是本仓库下载的包后
   点「更多信息 → 仍要运行」。
3. 数据（账号、任务、日志）在 `%AppData%\MuseBridge\`，升级时
   下载新版安装包直接装（覆盖升级），数据不丢；卸载也不删数据。
4. 不想安装也可以下 `MuseBridge-vX.Y.Z-windows-amd64.zip` 便携版，
   解压到固定文件夹双击 `musebridge.exe`。
5. 接新 Muse 账号：账号页点「添加账号」，把一句话粘贴给它，
   它读 [ONBOARDING.md](ONBOARDING.md) 照做，你在账号页点一次批准即可（设置页先填好 Link 组网密码）。

## 从源码构建（开发）

1. 装好 Go 1.27.4、Node.js v26.13.1、pnpm 12.25.1（单一来源
   分别是 `go.mod`、仓库根 `.nvmrc`、`web/package.json` 的
   `packageManager`，CI 读同一来源；说明见 `docs/setup.md`），
   并准备好 1MCP。
2. `scripts/build.ps1`：装前端依赖、构建前端、编出 `musebridge.exe`。
3. 双击 `musebridge.exe`。日志在 `%AppData%\MuseBridge\musebridge.log`。

开发时用 `scripts/dev.ps1`：前端开发服务 + Go 后端。

## 架构

- `cmd/musebridge/`：启动编排（读配置 → 起后端 → 开窗口 → 注册托盘）
- MuseMesh 节点工具在独立仓库 ASTACLE/MuseMesh；本仓只留网关
  中枢（`internal/gateway/mesh.go`、`nodes.go`）与节点总控页
- `cmd/launcher/`：命令执行器（作业对象管进程树，取消/超时杀整棵树）
- `cmd/stable-launcher/`：稳定路径启动器（计划任务固定指向
  `release/musebridge-launch.exe`，读 `current.json` 指针拉起
  当前版本、失败回退上一版本；任务只用
  `scripts/install-launch-task.ps1` 建一次，部署不改指向）
- `internal/gateway/`：HTTP 服务、路由、任务汇报闸门、账号/插件本地接口
- `internal/activity/`：活动流记录与任务持久化
- `internal/checkpoint/`：任务开始存档点、改动汇总、撤销
- `internal/onboard/`：账号接入敲门与批准
- `internal/plugins/`：已装工具管理（分组、开关同步 1MCP、卸载）
- `internal/token/`：后台凭证（磁盘只存哈希，界面不暴露）
- `internal/mcp/`：1MCP 客户端（Streamable HTTP / JSON-RPC）
- `internal/files/`：授权根、路径守卫、读写、搜索
- `internal/exec/`：命令执行、超时与进程树取消
- `internal/audit/`：操作审计记录
- `internal/procwin/`：Windows 子进程隐藏窗口（防闪窗）
- `internal/shell/`：MyGo 窗口、托盘、单实例锁
- `internal/config/`：配置与数据目录
- `web/`：React 前端（TypeScript + Vite，pnpm 管理依赖）
- `scripts/`：构建、部署、计划任务安装、开发、1MCP 打包与 git 同步脚本
- `assets/`：logo 等静态资源
- `docs/`：安装说明（`setup.md`）、git 同步方案（`git-sync.md`）、
  账号页设计（`accounts-page-design.md`）、架构决策记录（`adr/`）；
  MuseMesh 设计/手册在独立仓库；验收截图与过程证据不进仓库

仓库根目录只放说明与配置：`README.md`、`ONBOARDING.md`（给新 Muse
读的接入文档）、`CHANGELOG.md`、`LICENSE`、`version.txt`、`go.mod`。

单个文件不许超过约 500 行，超了就拆。

## 机制说明：静默判定与 agent 侧配套（越少越好）

原则：能做进 MuseBridge 内部的都做在内部，云端/agent 侧配套
尽量少、且每件都是可选降级——不用任何配套，核心功能照常。

### MB 内部（零配套，开箱即有）

- **三态静默判定**：运行中任务静默 <1 分钟正常；1–3 分钟只在
  任务页弱黄提示（已静默多久 + 最后动作），不计数、不打断；
  ≥3 分钟才正式反馈：计数横幅「已向 Muse 反馈 N 次」+ 纠偏
  通道排队一条指令（下次汇报/调工具时送达）。判定由 MB 内置
  巡检 ticker（30 秒）驱动，不靠页面开着、不靠任何外部 cron。
- **降噪**：自动反馈永远不进反馈流大卡，只留一行灰色系统小字
  （同一静默期只一条）；真用户纠偏才是指令卡。事件带来源字段
  （user/system/stall-feedback），历史自动黄卡按文案识别折叠。
- **断网冻结**：页面与 MB 断开时显示「重连中」，静默计时冻结在
  最后一次成功读取的时刻，不拿旧数据误报卡住。
- **误报统计**：`GET /local/v1/stall-stats` 给出静默期数、反馈
  总数、误报数与误报率（误报 = 已在计数、哨兵却报来真实本地
  改动，说明它其实在干活）。
- **停滞状态机**：超过 5 分钟无任何生命迹象标「已停滞」并冻结
  时长；恢复租约接口（watchdog/tasks、claim）也在 MB 内。

### 通道与外部配套（复用口径）

远程通道只有 EasyTier（Link）一条，做在 MuseBridge 本体里
（监听地址经 `MUSEBRIDGE_EXTRA_ADDR` 参数化，不写死作者机器）。
尾网（Tailscale）备用已移除：本体不再挂 Serve 映射、不再发现
尾网设备、Host 白名单不再放行 `*.ts.net`。agent 侧旧的尾网
fallback（如 helper 里经尾网 9444 的备用路）随之失效——EasyTier
断时没有备用通道，Muse 连不上，直到主通道恢复；这正是移除
的取舍，不留假入口。换一台机器复用：装 EasyTier 入 Link、
设监听地址即可，不依赖作者的云端/单机配套。

### 配置（换机器复用）

机器相关的地址/路径一律是配置，没有写死在程序里的作者机器
默认值。统一规则：环境变量优先，其次数据目录的
`config.json`，都没有就是未配置（明确报错/降级，不猜地址）。

| 配置 | 环境变量 | `config.json` / 其它文件 | 未配置时 |
| --- | --- | --- | --- |
| MB 虚拟网监听地址 | `MUSEBRIDGE_EXTRA_ADDR`（如 `10.0.0.1:18080`，只许私网/回环） | `extra_addr` | 只听回环；新节点下发与接入文本明确报未配置 |
| 授权工作区根目录 | `MUSEBRIDGE_WORKSPACE_ROOT` | `workspace_root` | 文件路由拒绝该根；旧部署首次启动自动从现有账号记录的共同根目录迁移并落盘 |
| 中继成员地址（手机 UI 入口） | `MUSEBRIDGE_LOCAL_RELAY_IP`（`none` 关闭） | `local_relay_ip` | 用网段约定地址（中继成员的保留位） |
| Link 初始节点 | `MUSEBRIDGE_LINK_PEERS`（逗号分隔 `tcp://`/`udp://`） | `link-config.json` 的 `peers`（设置页保存时落盘，已保存的值优先于环境变量） | 保存 Link 密码/批准新节点时明确报未配置，不下发空节点包 |
| GitHub 镜像裸仓 | `MB_GIT_MIRROR` | 派生：`<授权根目录>/git-mirror/MuseBridge.git` | 镜像状态报未就绪 |

已有部署升级注意：Link 初始节点在当初保存 Link 密码时已落盘
到 `link-config.json`，工作区根目录首次启动自动迁移，两者都
不用手动补。唯一要确认的是虚拟网监听地址：以前靠程序里猜的
地址下发新节点，现在必须真配置（环境变量或 `extra_addr`），
没配时批准新节点会明确报错并保留敲门，配好重试即可。

### agent 侧配套（统一 MuseMesh 节点工具）

哨兵、心跳、汇报、组网都在 MuseMesh 节点工具内（见上
「MuseMesh」一节）。独立哨兵脚本 `mb-sentinel.py` 已于
2026-12-14 退役删除，不再保留降级脚本：节点哨兵报有效 diff
（注释/空白-only、临时/日志/缓存 churn 不算）+ 子进程 CPU/IO
增量 + 工具调用增量，MB 双时钟判定停滞。没装节点工具时没有
哨兵，本地长活可能被误判静默（下次汇报清零），这是明说的降级。

### 监督兜底（可选组件，不是产品机制）

MB 内置巡检只能判定与排队反馈，**做不到**查云端会话真状态、
替死掉的会话续命——那需要 agent 侧有个活着的进程。仓库带
`scripts/stall-watchdog.py` 作为可选组件：它查 MB 的停滞列表、
领恢复租约并打印上下文包，由调用它的 agent 接续。怎么调度它
（cron/计划任务/手动）由部署者决定，MB 不依赖它；不装它，
停滞任务就停在「已停滞」等人工处理，不会假装在跑。作者自己
云电脑上的定时巡检只是这件可选组件的一种调度方式，不是
产品机制的一部分。

- 依赖：agent 侧一个能调 MB 网关的 mb helper（支持
  `watchdog/tasks`、`watchdog/claim` 两个 op，stdout 打印一个
  `{"status":…,"result":…}` JSON）。helper 不随仓库分发、装在哪
  由部署者决定，所以脚本不写死任何机器的路径，必须显式指：
  `MB_HELPER=/path/to/mb.py python3 scripts/stall-watchdog.py`
  或 `python3 scripts/stall-watchdog.py --mb-helper /path/to/mb.py`。
  不填直接报错退出，不会去猜作者机器上的位置。退出码：0 无停滞、
  2 领到恢复任务（stdout 有 JSON 上下文包）、1 MB 连不上。


## 安全

- 只走 EasyTier 虚拟局域网（Link），不开公网端口；本地接口带会话令牌
  并校验来源；批准在 Muse 自带审批卡完成。
- 每个账号独立权限与授权目录，目录外一律拒绝；执行权限默认不勾。
- 凭证磁盘只存 SHA-256 哈希；密钥不进仓库、不进日志。
- git 同步拓扑见 `docs/git-sync.md`：云端只推电脑一条腿，
  电脑用自己的凭据镜像 GitHub，推前脱敏扫描。
- 审批三档（Codex 形态，胶囊按钮与设置页切换）：1 默认审批
  Ask for approval 越界问作者；2 自动审查 Approve for me；
  3 完全允许 Full access 多数动作不问直接放行（开启需明确
  确认、醒目状态、记审计；仍弹卡：读受保护路径、越界、
  跨节点；deny 硬线直接拒绝，沙箱开关独立分开）。
  自动审查档批准请求分三类——
  规则表明确安全（只读联网查询出网白名单地址）直接批；灰区
  送独立审查者；删除、公开推送、凭据敏感路径、改 MB 配置/
  审批规则、跨节点执行、装软件改系统、向未知地址发数据、
  结束进程永不自批，永远等作者。deny 硬拒绝审查者无权推翻。
  审查通道随仓库走、不写死任何机器：任一第二个 Muse 账号
  身份用自己的网关凭证轮询 `GET /api/v1/approvals/review-queue`
  领审，`POST /api/v1/approvals/{id}/review {approve,reason}`
  裁决。设置页显示审查者在线/未接入（最近 60 秒内有无轮询）
  与待审查队列深度；没审查者接入时灰区等作者，不自动批。
  审查者只看任务记录里的原指令（干活者上报、未经网关验证真伪，
  准则要求指令本身敏感或对不上就拒绝）、计划当前步和完整动作（隔离
  上下文，看不到干活者的自述与工具返回）；干活账号审自己
  会被网关拒绝。没人审查时批准卡就等作者，不降级无审查放行；
  审查拿不准拒绝转回作者，连续拒绝 3 次自动暂停（设置页恢复）。
  每次自批进审计、反馈流弱提示行、仪表盘自批记录含理由。

## 版本

语义化版本，记录见 [CHANGELOG.md](CHANGELOG.md)；版本号以根目录
`version.txt` 为唯一来源，构建时注入二进制（`internal/config.Version`
无硬编码副本），`web/package.json` 与它保持一致（有守门测试盯着，
不一致测试会红）。
