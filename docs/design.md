# MuseBridge 重做设计（第 1 步：只出设计，不写代码）

- 日期：2026-12-08
- 状态：设计稿，第 1 步产出；不写代码、不改现有文件、不碰 PC、不碰 GitHub
- 修订：2026-12-08 审核打回第 1 次重派后修过一次（严重 1、一般 2、建议 5 条，逐项见 §8 后的修订记录）
- 仓库：沿用 MuseBridge 仓库，当前已交付 v0.2.0（52 个文件：Python 状态页 + 网页仪表盘）
- 下个版本建议：**v0.3.0（需小文确认）**，见 §6
- 依据：`PROJECT-RECORD.md`、`ARCHITECTURE.md`、`INVENTORY.md`、`muselink-swap-design.md`；
  壳子参考只看了 `axonhub-wails-src/cmd/axonhub-wails/` 的 main / server 模式
  （单实例、托盘、关窗藏托盘、内嵌前端），不照搬它的框架
- 脱敏：本文不含真实主机名、用户名、尾网名、内网 IP、邮箱、密钥、令牌明文；
  一律用占位符 `<TAILNET_HOST>`、`<PC_HOSTNAME>`、`<WINDOWS_USER>`、`<PC_TAILNET_IP>`。
  `127.0.0.1` 是本机回环地址，不是内网 IP。

## 0. 一句话与已定方向

**一句话：从零重做一个真正的桌面程序——有界面、每个 Muse 一个令牌、跑命令要审批、
只走内网、命令直接跑（沙箱已砍）；发动机还是 1MCP（77 个工具），外壳全部自己写。**

已定方向 A（小文 2026-12-08 04:14 点的）：**Go 后端 + React 前端 + MyGo 原生窗口壳**
（AxonHub 桌面版同款路子，2026-12-03 已在小文电脑上验证跑通过）。
MyGo 壳的意思：Go 程序用 MyGo 库（`github.com/egoist/mygo`，AxonHub 桌面版用 v0.10.0，
见 `axonhub-wails-src/ref/go.mod`）起一个原生窗口，窗口里嵌 React 前端，
Go 后端和窗口在同一个进程里，后端只听本机回环地址，前端从后端取数据。
窗口渲染机制：系统 WebView，不捆浏览器引擎——Windows 上是 WebView2 Runtime
（MyGo 的 `WebViewAvailable()` 报告系统 WebView 是否可用；Windows 上对应 WebView2 Runtime，
没有它或没有随程序放的 `WebView2Loader.dll` 时窗口打不开，第 2 步先查 PC 上有没有装，
没装就先报出来，不静默弹空窗）。入口复用 AxonHub 桌面版
`cmd/axonhub-desktop/main.go`（`stage2` / `ref` 里那份）的模式：
`mygo.App.Run()` + `mygo.App.WhenReady(...)` + `mygo.NewWindow(mygo.WindowOptions{URL: 本机后端地址})`，
关窗藏托盘用 `OnClose` 里 `e.PreventDefault()` + `Hide()`（`panel.go` 里就是这么写的），
只复用这个壳子模式，不搬 AxonHub 的服务器代码，也不接 MyGo 的更新器插件
（AxonHub 的 `mygo.Use(updater.Plugin)` 在这版里不用）。
Wails 壳子只当参考（单实例、托盘、内嵌前端的写法），**默认方案不是 Wails，不改成 Wails**。
MyGo 还有没确认的，见 §7 第 6 条。

砍掉的（之前小文定的，继续砍）：公网 Funnel、Cloudflare 隧道、自动更新、
日韩界面、旧版 `/api`、Everything 索引、日志页、连接切换、设备改名。
多语言只留中文和英文，默认中文。

留下的：远程审批台、本机审批弹窗、执行命令、托盘和通知（含开机自启）。
以后编程仪表盘直接加页面，不在这版里做。

总共 8 步：1 设计（就是本文）、2 骨架（Go 后端 + React 空界面 + MyGo 窗口能打开）、
3 网关（接 1MCP：列目录 / 读 / 写 / 建目录 / 搜）、4 令牌、5 审批、6 执行、
7 联网托盘、8 打包验收。本文只定第 1 步的事，不提前写第 2–8 步的代码。

非目标（这版不做）：多台 PC、多账号共用、公网暴露、自动更新、日志页、
Everything / Spotlight 索引、连接切换、设备改名、编程仪表盘。

---

## 1. 模块清单

硬性要求：**单个文件不许超过约 500 行**。超了就拆文件，不许把逻辑全塞一个文件。
数法写清：用 `wc -l` 数，每个文件的行数，含空行与注释，第 2 步照此执行，
提交前跑一遍，超过 500 行的文件不合入，拆完再交。
这是对 MuseLink 单文件四千行的直接纠正，见 §5。

| # | 模块 | 干什么 | 文件放哪（第 2 步起照此建） |
|---|---|---|---|
| 1 | 后端 Go | HTTP 服务、路由、鉴权中间件、限流、审计写盘；只听本机回环地址 | `cmd/musebridge/main.go`（只做启动）；`internal/gateway/*.go`；`internal/config/*.go`；`internal/audit/*.go` |
| 2 | 前端 React | 令牌页、审批页、连接状态页、设置页；中文默认、英文第二；不引重框架 | `web/src/App.tsx`、`web/src/main.tsx`、`web/src/pages/*.tsx`、`web/src/components/*.tsx`、`web/src/lib/api.ts`、`web/src/lib/i18n.ts`；`web/package.json`、`web/vite.config.ts` |
| 3 | MyGo 窗口壳 | 原生窗口 + 单实例 + 托盘 + 关窗藏托盘 + 内嵌前端 + 开机自启开关；渲染用系统 WebView2，不捆浏览器引擎 | `cmd/musebridge/main.go`、`internal/shell/*.go`（窗口、托盘、单实例锁）；前端构建产物由 Go `go:embed` 内嵌；MyGo 库 `github.com/egoist/mygo`（AxonHub 用 v0.10.0，第 2 步钉死本项目用的版本） |
| 4 | 网关 | 唯一对外入口：验令牌、验目录范围、验操作开关，通过了才调 1MCP；把 1MCP 的结果翻译成 §2 的接口返回；探活、限流；执行由网关直接起启动器（见 §1.7），不走 1MCP、不直接起子进程 | `internal/gateway/*.go`（路由、鉴权、限流）；`internal/mcp/*.go`（1MCP 客户端）；`internal/exec/*.go`（作业表、超时、取消、长轮询；网关侧拼启动器参数、直接起启动器、映射退出码） |
| 5 | 令牌 | 每个 Muse 一个令牌；建 / 轮换 / 停用 / 撤销；磁盘只存 SHA-256 哈希；操作开关 + 目录子树按令牌管 | `internal/token/*.go`；数据文件在程序数据目录（见 §3、§4） |
| 6 | 审批 | 命令执行按风险分流；本机审批弹窗 + 远程审批台；配对码、PIN、限时免批；审批凭证与 Muse 令牌走两套 | `internal/approval/*.go`；远程审批台前端在 `web/src/pages/Approvals.tsx` 与独立静态页 `internal/approval/web/*`（只做审批，不做文件操作） |
| 7 | 执行器 | 命令直接跑；网关直接起启动器，启动器再起子进程；作业对象限制（内存 / 进程数硬限制，杀整棵树）；启动器不可用时直接拒绝，不静默跑裸命令 | `cmd/launcher/main.go`（启动器入口）；`internal/exec/run_windows.go`（启动器侧：建作业对象、起子进程、转发 I/O，仅 Windows 编译）；`internal/exec/validate.go`（校验与常量，含退出码 125 的约定）；`internal/exec/runner.go`（网关侧：拼启动器参数、直接起启动器、核对哈希、取消 / 超时杀启动器）；`internal/exec/job.go`（作业表、命令翻译） |
| 8 | 联网 / 托盘 | 只走内网（Tailscale Serve，尾网内可达）；连接状态探测；托盘菜单、通知、开机自启 | `internal/net/*.go`（连接状态、Serve 状态只读探测）；`internal/shell/tray.go`、`internal/shell/notify.go`、`internal/shell/autostart.go` |

### 1.1 后端 Go

- 职责：起 HTTP 服务、注册路由、跑鉴权和限流中间件、写审计日志、读配置、管理数据目录。
- 只听本机回环地址，提议端口 `127.0.0.1:18080`（沿用 v0.2.0 状态页的本机端口，熟悉、
  目前空着，第 2 步以本机 `netstat` 为准，有冲突就换，不改设计）。
  第 8 步 Go 后端接管 18080 时，旧的 Python 状态服务 / exe 要先停掉，避免两边抢端口。
- 不直接读写用户文件：文件一律走网关 → 1MCP。
  进程也不直接起：进程由网关直接起启动器，启动器再起子进程（见 §1.7），
  网关自己不调系统接口起进程，不绕开 1MCP。
- 文件：`internal/gateway/server.go`（建服务）、`internal/gateway/router.go`（路由表）、
  `internal/gateway/frontend.go`（内嵌前端的服务）、`internal/gateway/middleware.go`（鉴权、限流）、
  `internal/config/config.go`（配置与数据目录）、`internal/audit/audit.go`（只追加审计日志文件，不做日志页）。
  （第 2 步骨架已有 server.go、router.go、frontend.go；middleware.go 在第 4 步、audit.go 在第 5–6 步才加，骨架阶段没有是正常的。）

### 1.2 前端 React

- 职责：本机 UI，四页：令牌、审批（本机待批列表）、连接状态、设置（托盘 / 自启）。
- 技术：TypeScript + React + Vite，不引重框架；文案走 `web/src/lib/i18n.ts`，中文默认、英文第二。
- 前端只调本机后端，不直接调 1MCP、不直接调 Tailscale、不存令牌明文。
- 令牌明文只在新建 / 轮换成功后那一页显示一次，关掉页面就不再显示；前端不把明文写进本地存储。
- 文件：`web/src/App.tsx`、`web/src/pages/Tokens.tsx`、`web/src/pages/Approvals.tsx`、
  `web/src/pages/Status.tsx`、`web/src/pages/Settings.tsx`、`web/src/components/*.tsx`、
  `web/src/lib/api.ts`、`web/src/lib/i18n.ts`。

### 1.3 MyGo 窗口壳

- 职责：原生窗口（标题、尺寸、居中）、单实例（第二个启动直接退出，唤起已开的窗口）、
  托盘（图标、菜单：打开主窗口 / 退出）、关窗藏托盘（不退出服务）、内嵌前端（`go:embed` 前端构建产物）。
- 窗口渲染机制（已确认的部分）：用 MyGo 库 `github.com/egoist/mygo`，
  AxonHub 桌面版用的版本是 v0.10.0（`axonhub-wails-src/ref/go.mod` 里写死的，
  本项目第 2 步钉死自己用的版本，不默认照抄 v0.10.0）。
  Windows 上渲染靠系统 WebView2 Runtime，不是捆一个 Chromium，也不是 Electron：
  MyGo 的 Windows 后端就是 WebView2（`mygo/internal/windows`），
  `mygo.WebViewAvailable()` 能查系统 WebView 是否可用；没装 WebView2 Runtime、
  且程序目录旁没有 `WebView2Loader.dll` 时窗口打不开，第 2 步先在 PC 上查到底有没有装，
  没装就报出来，不静默弹空窗。
  窗口与前端的关系：`mygo.NewWindow(mygo.WindowOptions{URL: 本机后端地址})`，
  前端就是 React 构建产物，由 Go 后端在 `127.0.0.1:18080` 上吐出来，窗口只负责显示，
  不自己存数据、不直接调 1MCP。
- 入口复用 AxonHub 桌面版 `cmd/axonhub-desktop/main.go`（`stage2` / `ref`）的模式：
  `mygo.App.Run()` + `mygo.App.WhenReady(...)` + `mygo.NewWindow(...)` +
  `mygo.App.OnWindowAllClosed(func() {})`（窗口全关了进程也不退，靠托盘退出），
  托盘用 `mygo.NewTray(mygo.TrayOptions{...})`，关窗藏托盘用 `OnClose` 里
  `e.PreventDefault()` + `Hide()`。只复用这个壳子模式，不搬 AxonHub 的服务器代码
  （那边的 fx、数据库、账号体系一律不要），也不接 MyGo 的更新器插件。
- 启动顺序：查 WebView 可用 → 读配置 → 起 Go 后端（本机回环）→ 等后端监听成功 →
  开窗口加载本机地址 → 注册托盘。任何一步失败，窗口不弹空壳，直接报错退出并写日志。
- 参考 AxonHub Wails 壳的模式（单实例锁、托盘、关窗藏托盘），但框架用 MyGo，
  不把 Wails 当默认方案。
- 文件：`cmd/musebridge/main.go`（启动编排，约 200 行以内）、`internal/shell/window.go`、
  `internal/shell/tray.go`、`internal/shell/single.go`（单实例锁，用 MyGo 自带的文件锁
  `mygo.App.RequestSingleInstanceLock`，不占端口；原提议的锁端口 `127.0.0.1:18091` 已废弃，
  第 2 步实测通过，18091 继续空着）。
- 没确认的见 §7 第 6 条（MyGo 版本钉死、PC 上 WebView2 装没装、托盘接口对不对得上）。

### 1.4 网关

- 职责：§2 那一套接口的唯一实现层。顺序固定：验令牌 → 验操作开关 → 验目录范围 →
  验路径（防 `..` 逃逸、防重解析点、防受保护路径）→ 调 1MCP → 翻译返回。
  任何一步不过直接拒绝，不调 1MCP，不弹审批。
- 调 1MCP 的办法：Go HTTP 客户端 POST 到 1MCP 的 `/mcp`（Streamable HTTP / JSON-RPC，
  与 VM 客户端同款做法）；网关在 PC 本机，走 Tailscale Serve 地址调 1MCP
  （`https://<尾网域名>:9443/mcp`，真实域名不进仓库，走 `MUSEBRIDGE_MCP_ADDR`
  环境变量或配置文件），不走本机回环 `:3050`。回环走不通：1MCP 0.40.3 的 legacy
  交互租约机制堵死了回环会话的 dc 工具（`-32000 interaction_capacity_exceeded`），
  只有 Serve 会话能进 modern bridge 才调得通（第 3 步实测，见 §13）。
  客户端不走本机代理（`Proxy: nil`）：PC 上的代理会把尾网地址送错地方。
  执行不直接调系统接口起进程：网关用 Go 的 `os/exec` 直接起启动器
  `musebridge-launcher.exe`，启动器再起受限子进程（见 §1.7）。
- 探活：网关自己调 1MCP `tools/list` 做健康检查，不依赖 1MCP 有没有健康检查工具。
- 文件：`internal/gateway/*.go`、`internal/mcp/client.go`（1MCP 客户端）、
  `internal/mcp/tools.go`（工具名映射表）、`internal/files/pathguard.go`（路径校验）、
  `internal/files/roots.go`（授权根与别名）。

### 1.5 令牌

- 职责：每个 Muse 一个令牌；建、轮换、停用、撤销；每个令牌独立的操作开关
  （搜 / 读 / 写 / 执行各开不开）与目录子树（指定文件夹，可逐个子目录勾）。
- 存储：磁盘只存 SHA-256 哈希，明文只在新建 / 轮换成功时显示一次，
  之后任何地方（磁盘、日志、接口返回、审计）都不再出现明文。
  比对用恒定时间比较；停用 / 轮换 / 撤销只影响该令牌名下的作业与会话。
- 令牌管理只走本机 UI，不走给 Muse 的 HTTP 接口：Muse 不能给自己建令牌、不能改自己的权限。
- 文件：`internal/token/token.go`、`internal/token/store.go`、`internal/token/scopes.go`。

### 1.6 审批

- 职责：命令层每次提交按风险分流（见 §3）；本机审批弹窗 + 远程审批台；
  配对、PIN、限时免批、收回、紧急停用单个令牌。
- 隔离（最不能拆的一点）：审批凭证与 Muse 令牌走两套；审批台只能批、不能调文件接口、
  不能改本机授权目录；Muse 令牌绝对进不了审批台。
- 文件：`internal/approval/policy.go`（三档风险）、`internal/gateway/approvals_local.go`（本机审批接口）与 `web/src/pages/Approvals.tsx`（本机审批页）、
  `internal/approval/remote.go`（远程审批台路由与会话）、`internal/approval/pairing.go`（配对码）、
  `internal/approval/grants.go`（限时免批，只存内存）。

### 1.7 执行器（网关直接起启动器，无沙箱）

为什么要启动器：作业对象和输出管道只能在创建进程那一刻加上，
1MCP 起的进程外壳加不上，1MCP 的 `start_process` 也没有这些参数。
第 1 步原定的路线是网关经 1MCP 起启动器，
第 6 步改了：PC 本机发起的 1MCP dc 调用一律被 legacy 交互租约堵死
（见 §3 第 12 条；VM 侧调 dc 是通的，但网关在 PC 上跑，绕不过去），
所以网关用 Go 的 `os/exec` 直接起启动器，不走 `start_process`。
沙箱已砍（2026-12-08 小文定，见 §17）：原来这节写的受限令牌 + 低完整性
那套没有了，启动器只剩作业对象 + 转发 I/O；命令直接跑，靠审批把关。
文件网关继续走 1MCP 的 files 后端
（files 不受这堵墙影响），只有执行这一路改成直起。

- 启动器是什么：一个随程序一起装的小程序，叫 `musebridge-launcher.exe`，
  Go 写，与主程序同一安装目录，只干一件事：起子进程 + 转发 I/O。
  它建作业对象、起子进程，但它不联网、不写文件、不读令牌、不调 1MCP、
  不接受除 argv 以外任何输入。
- 命令怎么传：argv 数组传参，不走 shell 字符串拼接。网关拼好 argv 数组直接起
  启动器，启动器收到的就是程序名 + 参数数组，不经过 `cmd /c`、
  不经过 `powershell -Command` 字符串，命令里带空格、引号、`&`、`|` 也不会被 shell 再解释一次。
  命令字符串（mode=`powershell` / `cmd` 的 `command` 字段）也不拼成 `-Command`：
  网关把它原样写进工作目录下的一个临时脚本文件（`.ps1` / `.bat`，跑完即删），
  再让 shell 跑这个文件——powershell 用 `-File <文件>`（另附一行 `exit $LASTEXITCODE`，
  让退出码反映最后一条本地命令），cmd 用 `/c <文件>`。启动器放行这两例外的
  条件是：`-File` 后面必须是工作目录内的 `.ps1` 文件，`/c` 后面必须是工作目录内的
  `.bat` / `.cmd` 文件；其余位置的 `/c`、`-Command`、`-c` 一律拒绝。
  argv 的具体格式（第 6 步照此实现）：
  `musebridge-launcher.exe --root <本次作业的授权根绝对路径> --cwd <工作目录绝对路径> -- <程序> <参数…>`，
  `--` 后面是程序名 + 参数数组，`--` 前面是启动器自己的选项。
  禁止的是 `cmd /c` 与 `powershell -Command` 的单字符串形式，
  shell 本身当程序名、带数组参数时允许：mode=`powershell` / `cmd` 两档就是这么用的，
  启动器直接起 `powershell.exe` / `cmd.exe`，参数走 argv 数组，不拼成 `-Command "..."` 字符串。
  启动器先校验：工作目录必须在本次作业的授权根之内，`--` 后面不得出现 `/c`、`-Command`、
  `-c` 这类把字符串当命令跑的开关，校验不过直接拒绝退出，不起子进程。
- 子进程怎么起：启动器建作业对象（Job Object），设内存 /
  进程数硬限制（实测值：作业内存与单进程内存各 2 GiB，活动进程数 128），
  并设 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`，把子进程挂进作业对象再起。
  子进程以网关的用户账号直接跑，没有受限令牌、没有低完整性，
  读、写、执行、联网都不受限；把关只靠审批（§3 第 5 条）。
  每工作区独立标识。
  （原来这节写过受限令牌 + Low 完整性的沙箱做法，第 6 步实测过：
  `WRITE_RESTRICTED` 令牌会让子进程启动即死（0xC0000142），
  只开 `DISABLE_MAX_PRIVILEGE` 的受限令牌 + Low 完整性可以跑，
  但连工作目录都写不了——这就是小文 2026-12-08 决定把沙箱砍掉的原因。
  旧做法的实测记录见 §16，留着当历史，不再是现行机制。）
- 输出和退出码怎么回：启动器原样转发子进程的 stdout / stderr（字节原样，不改写、不截断、
  不混进启动器自己的日志），子进程退出后，启动器以子进程的退出码退出。
  启动器自己起不来子进程时，退出 125 并在 stderr 写一行以 `musebridge-launcher: ` 开头的错误。
  退出码 125 会和子进程的真实退出码撞上（子进程自己退出 125 时，启动器原样透传也是 125），
  所以网关认启动器失败要同时看码和 stderr 里的启动器那行错，两个都对上才算启动器失败：
  退出码是 125 且 stderr 里有 `musebridge-launcher: ` 开头的那行，才算启动器失败；
  退出码是 125 但 stderr 里没有那行，就是子进程自己退了 125，按子进程的返回算。
  子进程的 stderr 里若恰好有同一行字也不算数——网关只认启动器在起不来子进程时写的那行，
  子进程跑起来之后启动器不再往 stderr 写自己的话。
- 取消怎么杀：杀整棵进程树，不只杀单个 PID。网关拿着启动器的进程句柄
  （Go `os/exec` 的 `*exec.Cmd`），取消 / 超时时直接杀启动器进程；
  启动器一死，它持有的作业对象句柄随之关闭，
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 让作业对象里的整棵进程树一起死，
  子进程再 fork 出来的孙进程也跑不掉。超时归网关管（网关拿着句柄，
  到点直接杀启动器，作业状态记 `timeout`）；启动器自己没有计时器，
  但子进程退出后它会先调 `TerminateJobObject` 再退出，
  让子进程留下的孙进程不逃出作业。
- 失败即拒绝：启动器起不来，就拒绝执行，不静默改跑裸命令。
- 网关要验一下启动器二进制：网关启动时记下安装目录里
  `musebridge-launcher.exe` 的 SHA-256，每次执行前重算核对，
  对不上不启动、直接拒绝执行并写进审计，防安装目录里的启动器被人换掉。
- 文件：`cmd/launcher/main.go`（启动器入口，只做参数解析 + 调执行器起进程）、
  `internal/exec/run_windows.go`（启动器侧：建作业对象、起子进程、转发 I/O，
  仅 Windows）、`internal/exec/validate.go`（通用校验与常量，含退出码 125 的约定：
  码 + stderr 里 `musebridge-launcher: ` 开头那行同时对上才算启动器失败）、
  `internal/exec/run_other.go`（非 Windows 直接返回不可用）、
  `internal/exec/runner.go`（网关侧：拼启动器 argv、
  直接起启动器、映射退出码、取消 / 超时杀启动器、执行前核对启动器二进制哈希）、
  `internal/exec/job.go`（作业结果与命令翻译：脚本文件、禁用的字符串命令开关）。
- 执行器落地核实见 §7 第 7 条（第 6 步实测）；沙箱已砍，见 §17。

### 1.8 联网 / 托盘

- 职责：只走内网。Muse 从云端经 Tailscale Serve（尾网内可达）到本机网关；
  不开公网 Funnel、不接 Cloudflare 隧道、不做自动更新。
- 托盘：图标、菜单、通知（待审批、令牌被停用、高风险执行被拒）、开机自启开关（默认关，用户在设置页自己开）。
- 连接状态：只读探测 `tailscale serve status`、1MCP 监听、网关监听；状态页只显示结果，不改任何配置。
- 文件：`internal/net/status.go`、`internal/net/serve.go`（只读探测，不改 Serve 配置）、
  `internal/shell/tray.go`、`internal/shell/notify.go`、`internal/shell/autostart.go`。
- 提议的 Serve 映射（第 7 步核对、由小文在 Tailscale 侧确认，不写进代码）：
  尾网端口提议 `:9444` → 本机 `127.0.0.1:18080`；1MCP 的 Serve `:9443` → `:3050` 不动。
  映射有冲突时第 7 步改映射，不改代码。

---

## 2. 接口清单（只一套，给 Muse 用的 HTTP 接口）

**只一套，不许出现旧版 / 新版两套并存。** 旧版 `/api/*`（MuseLink 的 0.3 协议）直接砍掉，
不保留、不兼容、不留开关；新版也不另起 `/agent/v1/*` 与之并存。
给 Muse 的接口只有下面这一套，统一前缀 `/api/v1/`。

- 基地址：Muse 从云端经 Tailscale Serve 到本机网关（尾网内可达，提议尾网端口 `:9444`，见 §1.8）。
  网关本身只听 `127.0.0.1:18080`，不听 `0.0.0.0`。
- 鉴权：每个请求头 `Authorization` 带令牌；服务端只存 SHA-256 哈希比对。
  无令牌 401；令牌停用 403；操作没开 403；目录越界 400；路径逃逸 400。
  健康检查例外：`GET /api/v1/health` 只返回 ok 与版本，不暴露任何信息，不验令牌。
- 通用错误：`400` 参数 / 路径错、`401` 未鉴权、`403` 无权限、`404` 不存在、
  `409` 路径已变 / 正在被改、`412` 写冲突（见写接口）、`429` 限流、`502` 1MCP 不通。
- 未鉴权限流：1000 次 / 60 秒，只对未鉴权请求生效（沿用 MuseLink 实测值，第 3 步复核）。
- 大小上限（第 3 步已实测定数）：整读 1.5 MB（超限 413）、写 10 MiB、
  分片读暂不支持（本机 dc 已堵，见 §3 第 12 条）、原生二进制直传单次上限 32 MiB、列目录上限 5000 条、
  搜索默认 30 条、上限 100 条。
- 每个接口最后一列写 1MCP 对应工具；没有对应的写“无对应、放外壳做”，不硬凑。

### 2.1 Muse 接口表（共 11 个）

| 方法与路径 | 作用 | 参数 | 返回 | 1MCP 对应工具 |
|---|---|---|---|---|
| `GET /api/v1/health` | 健康检查，只返回 ok 与版本，不暴露目录、令牌 | 无 | `{"ok":true,"version":"1"}` | 无对应、放外壳做：网关调 `tools/list` 探活 |
| `GET /api/v1/roots` | 返回按操作分的授权根：`search` / `read` / `write` 各一组别名，外加 `exec` 是否可用 | 无 | `{"search":[…],"read":[…],"write":[…],"exec":true/false,"version":"1"}` | `files_1mcp_list_allowed_directories`（只有目录清单，按操作分组放外壳做） |
| `GET /api/v1/list` | 列目录 | `root`（别名）、`path`（相对路径）、`with_sizes`（是否带大小与 mtime，默认 false） | `{"entries":[{"name","mtime","size","type"}…],"truncated":true/false}`，上限 5000 条；`with_sizes=false` 时只回 `name` + `type`，一次 1MCP 调用；`with_sizes=true` 时大小取自 `list_directory_with_sizes`，mtime 逐文件调 `files_1mcp_get_file_info` 拿，5000 条目录就是最多 5000 次额外调用，开销大、会慢，调用方只在确实要 mtime 时才开 | `files_1mcp_list_directory_with_sizes`、`files_1mcp_list_directory`（另有 `dc_1mcp_list_directory` 备用）；mtime 来源：`files_1mcp_get_file_info`，只在 `with_sizes=true` 时逐文件调 |
| `GET /api/v1/read` | 读文件，支持分片 | `root`、`path`、`offset`（默认 0）、`limit`（默认 2 MiB、上限 4 MiB）、`raw`（`1` 为原生二进制，单次上限 32 MiB） | `{"content":"…","edit_version":"<内容哈希>","size":…,"truncated":true/false}`；整读上限 1.5 MB（第 3 步实测），超限返回 413（写清 1.5MB 限额，分片读暂不支持，不报含糊的 502） | `files_1mcp_read_text_file`（分片读靠 dc 按行窗口拼装，原设计如此；第 3 步本机 dc 已堵，暂不支持，见 §3 第 12 条） |
| `POST /api/v1/write` | 写文件 / 编辑已有文件，带乐观锁 | JSON：`root`、`path`、`content`（字符串）、`if_version`（可选，编辑已有文件时传上次读到的 `edit_version`） | `{"edit_version":"<新内容哈希>","size":…}`；`if_version` 对不上返回 412，不覆盖；上限 10 MiB | `files_1mcp_write_file`、`files_1mcp_edit_file`（另有 `dc_1mcp_write_file`、`dc_1mcp_edit_block` 备用） |
| `POST /api/v1/mkdir` | 建目录 | JSON：`root`、`path` | `{"ok":true,"path":"…"}` | `files_1mcp_create_directory`（另有 `dc_1mcp_create_directory` 备用） |
| `POST /api/v1/search` | 按文件名或内容检索 | JSON：`root`、`path`（可选，子目录范围；默认整根别名）、`name`（文件名片段）、`extensions`（可选）、`limit`（默认 30、上限 100）、`cursor`（可选，分页）、`mode`（`name` 按文件名 / `content` 按内容，默认 `name`） | `{"results":[{"path","name","size","mtime"}…],"cursor":"…"}` | 文件名与内容都走网关侧（临时）：递归列目录 + Go 里匹配——文件名按片段（不区分大小写）或 glob，内容按不区分大小写子串读文件匹配；跳过 >1.5MB 的文件、生成目录（`.git`、`node_modules`、`dist`、`.venv`、`__pycache__`）。内容搜只读文本扩展名白名单里的文件（`.txt` `.md` `.go` `.js` `.json` `.ps1` 等 + LICENSE/Makefile 等无扩展名文本文件），其余文件不读——因为 1MCP files 后端读二进制会崩（见 §3 第 13 条）。读后仍做二进制嗅探。`path` 限定搜索范围：整根是 `D:\Workspace\Muse`，含浏览器配置等大杂烩，整根内容搜实测 16 分钟多没跑完，没法用；正常用法是搜单个项目目录（须 1 分钟内出结果）。原因：`files_1mcp_search_files` 在整根下 100000 条就停（`stopped after visiting 100000 entries`），整根搜不动；内容搜的原生工具是 dc，本机又调不通（见 §3 第 12 条）。等 1MCP 修好再换回原生工具；注意 `files search_files` 只按文件名搜，不读文件内容，不能拿它搜内容 |
| `POST /api/v1/exec` | 提交命令执行，返回作业；先过审批，不过不执行 | JSON：`root`、`cwd`（相对路径）、`mode`（`powershell` / `cmd` / `direct`）、`program`、`args`、`command`、`reason`、`timeout_sec`（默认 60、上限 300）、`wait_ms`（默认 3000、上限 10000） | `{"job_id":"…","status":"pending_approval"/"running"/"done","output":"…"}`；Auto 档短等待内直接返回 200 和完整输出；Session / Always 档先返回 `pending_approval`，批了才执行 | 无对应、放外壳做：网关直接起启动器 `musebridge-launcher.exe`（Go `os/exec`，不走 1MCP），启动器再起子进程，argv 数组传参；风险分流、作业表放外壳做，见 §1.7 |
| `GET /api/v1/exec/{job_id}` | 长轮询查作业状态 / 结果 | `wait_ms`（默认 20000，上限 20000） | `{"job_id":"…","status":"running"/"done"/"failed"/"cancelled"/"timeout","exit_code":…,"output":"…"}`；启动器失败时 `status` 为 `failed`，网关的判定是退出码 125 且 stderr 里有 `musebridge-launcher: ` 开头的那行，两个都对上才算；只退出 125、stderr 里没有那行，就是子进程自己退了 125，按子进程的返回算 | 无对应、放外壳做：外壳记作业表与输出，网关读启动器转发的子进程输出 |
| `POST /api/v1/exec/{job_id}/cancel` | 取消作业，杀整棵进程树 | 无（路径带 `job_id`） | `{"ok":true,"status":"cancelled"}` | 无对应、放外壳做：外壳拿着启动器的进程句柄，直接杀启动器进程，作业对象 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 连带杀整棵进程树，不只杀单个 PID；不走 1MCP 的 `kill_process`（白名单已拦，本机 dc 也调不通） |
| `GET /api/v1/connection` | 只读查当前连接方式、暴露面、就绪标记 | 无 | `{"mode":"tailnet","exposed":"tailnet_only","ready":true/false}`；绝不返回域名、隧道 ID、本机路径 | 无对应、放外壳做：连接方式是桌面端自己的状态，1MCP 没有这个概念 |

不提供的接口（明确不做，不留入口）：日志查询、连接切换、设备改名、
Muse 上报名称同步、旧版 `/api/health`、`/api/list`、`/api/read`、`/api/write`、
`/api/mkdir`、`/api/rotate-token`。令牌的建 / 轮换 / 停用只走本机 UI，不走 Muse 接口。

### 2.2 远程审批台（不是第二套 Muse 接口）

远程审批台是给人在浏览器里批命令用的，不是给 Muse 调的，所以不计入 §2.1 的 11 个。
它与 Muse 接口严格隔离，见 §3。
同源校验：只写 `SameSite=Strict` Cookie 不够。所有 `/approval/api/*` 的写请求
（批 / 拒、开 / 收限时免批、收回会话、停用令牌）必须同时过两道：
请求头 `Origin` 必须等于审批台自己的源，且必须带自定义头 `X-MuseBridge-CSRF`；
缺一道直接拒绝。读请求（`state`、`poll`）有 `Origin` 时同样核对。

| 方法与路径 | 作用 | 鉴权 |
|---|---|---|
| `GET /approval/`、`/approval/app.css`、`/approval/app.js` | 审批台页面与静态资源 | 独立会话 Cookie，不认 Muse 令牌 |
| `GET /approval/api/state` | 审批台状态（待审批、限时免批、会话、令牌、最近执行） | 独立会话 Cookie |
| `GET /approval/api/poll?since=&wait_ms=` | 长轮询（默认等 20 秒，上限 25 秒） | 独立会话 Cookie |
| `POST /approval/api/pair` | 用 3 分钟一次性配对码绑定浏览器，换独立会话 Cookie | 配对码，用后即焚 |
| `POST /approval/api/logout` | 登出并撤销本设备 | 独立会话 Cookie |
| `POST /approval/api/approvals/{id}/decide` | 批 / 拒一条命令（`deny` / `allow_once` / `allow_session`，高风险须验 PIN） | 独立会话 Cookie + 高风险 PIN |
| `POST /approval/api/timed-grants` | 开限时免批（档位 + 时长，须二次确认） | 独立会话 Cookie + 档位 3 须 PIN |
| `POST /approval/api/timed-grants/revoke` | 收回限时免批 | 独立会话 Cookie |
| `POST /approval/api/sessions/revoke` | 收回会话授权 | 独立会话 Cookie |
| `POST /approval/api/tokens/{id}/disable` | 紧急停用单个 Muse 令牌 | 独立会话 Cookie |

---

## 3. 安全边界清单

1. **令牌磁盘只存 SHA-256 哈希，明文只在新建时显示一次。**
   建 / 轮换成功后，本机 UI 显示一次明文，关掉页面就不再显示；
   磁盘、日志、接口返回、审计里都不存、不记明文。比对用恒定时间比较。
2. **审批凭证与 Muse 令牌走两套。**
   Muse 令牌是请求头里的令牌，只能调 §2.1 的接口；
   审批凭证是独立 `HttpOnly; SameSite=Strict` 会话 Cookie，只能进审批台。
   审批台强制拒绝任何带 `Authorization` 头的请求；Muse 令牌绝对进不了审批台、
   自批命令、开免审批。审批台只能批，不能调文件接口，不能改本机授权目录。
   只靠 Cookie 的 `SameSite=Strict` 不够：审批台写请求另校验 `Origin` 同源 +
   自定义头 `X-MuseBridge-CSRF`，见 §2.2。
3. **1MCP 鉴权是 OFF 的，所以网关只在外壳验过令牌和目录范围后才调 1MCP。**
   1MCP 本身不验令牌、不验目录树、不验操作开关（它的 files 作用域只固定在约定工作目录，
   默认就是工作目录，见 §3 第 7 条）。
   网关收到请求先验令牌、操作开关、目录范围、路径，通过了才调 1MCP；
   校验不过直接拒绝，不调 1MCP，不弹审批。
4. **执行直接跑，沙箱已砍。**
   命令直接跑（作业对象内存 / 进程数硬限制，每工作区独立标识）。
   执行不是外壳直接起进程实现的：
   网关直接起启动器 `musebridge-launcher.exe`（Go `os/exec`，不走 1MCP），启动器再起子进程，
   机制见 §1.7；启动器不可用直接拒绝，不静默跑裸命令。
5. **文件层一次授权，命令层每次按风险分流。**
   文件（列目录、读、写、建目录、搜）按令牌权限一次批完，不逐次弹窗；
   之后每次调用只做校验，不弹窗。命令每次提交按三档分流：
   Auto 自动放行（项目内常见只读与标准开发构建 / 测试命令，如 `git status`、`cargo test`、
   `pnpm build`、`pytest` 等）；Session 项目会话免打扰（首次在某项目目录用 `powershell` / `cmd`、
   纯只读系统诊断、装 / 改依赖或 `git push` 时弹本机审批窗或推远程审批台，
   3 分钟未确认自动拒绝；可选“仅允许这一次”或“本次会话允许该项目”，4 小时有效、按目录严格隔离、
   可一键收回）；Always 强制单次确认（碰敏感目录、命令含跨目录路径、强制推送、
   递归 / 强制删除、系统修改工具、混淆脚本、远程下载即执行时，
   始终要求单次确认，不给会话免打扰）。
6. **路径守卫。**
   相对路径归一化，`..` 逃出授权根直接 400；重解析点 / 符号链接逃出授权根直接 400；
   受保护路径默认写保护（凭证目录、系统目录、程序自身目录、配置文件所在目录等，
   具体清单第 3 步写进 `internal/files/pathguard.go`）；只读模式下写直接 403。
7. **目录范围默认只在约定工作目录。**
   每个令牌的授权根默认只在 `D:\Workspace\Muse` 之内；不默认给整盘。
   超出工作目录的授权根保留选项，但只在本机 UI 勾选还不够：须先扩 1MCP 的 files 作用域
   （PC 配置改动，改 1MCP 的 files 后端允许目录），并写进审计。
   没扩之前，网关直接拒绝超出工作目录的根（建令牌时就拒绝，不等到调用时才拦），
   因为 1MCP 的 files 作用域固定在工作目录，超出工作目录的根经 1MCP 根本读不到。
   网关怎么知道扩没扩：建令牌时网关调 `files_1mcp_list_allowed_directories` 核对，
   里面没有要扩的目录就拒绝，有才放行。
8. **限时免批只存内存，零持久化。**
   可为单个令牌临时开“档位 2 · 免审批”或“档位 3 · 高风险完全免审批”，
   15 / 30 / 60 分钟预设或自定义 1–24 小时（档位 3 超 4 小时须输时长数字二次确认）；
   重启、暂停连接、关闭命令执行、停用令牌立即清空；所有执行仍完整写审计日志。
9. **配对码与 PIN。**
   远程审批台配对码 3 分钟一次性、用后即焚；高风险批复须验独立 PIN，
   PIN 磁盘只存加盐哈希（10 万次迭代）；配对码与 PIN 都不走 Muse 接口。
10. **审计只追加，不做日志页。**
    每次令牌校验、文件写、命令提交、批复、执行结果、取消、停用都写一条审计记录
    （时间、令牌 ID、操作、路径 / 命令摘要、结果）；审计文件只追加、不改写、不删；
    日志页已砍，不做查询接口、不做前端日志页，排障时由本机读审计文件。
11. **脱敏。**
    密钥、令牌明文、真实尾网主机名、真实内网 IP、邮箱、PC 用户名一律不进仓库、
    不进文档、不进日志、不进汇报、不进截图；配置只放 `.example` 模板；
    公开前按脱敏清单逐项验。
12. **本机发起的 1MCP dc 调用一律被堵（第 3 步实测，2026-12-08）。**
    `dc_1mcp_read_file` / `write_file` / `start_search` / `start_process`
    从 PC 本机发起的会话调一律报 `-32000 interaction_capacity_exceeded`
    （1MCP 0.40.3 的 legacy 交互租约：legacy 后端一次只能一个 interaction，
    而本机会话进不了 modern bridge）；回环与 Tailscale Serve 地址都一样堵。
    决定性对照：同款 Python 客户端、同一个 Serve 地址，在 VM（远程尾网节点）
    上调 dc 次次成功，在 PC 本机上次次失败；PS 客户端与 Go 网关在 PC 上也一样失败；
    两个 VM 客户端并行调 dc 都成功（不是并发上限）。
    因此第 3 步网关只用 files 后端：大文件分片读暂不支持（超 1.5MB 返回 413）、
    内容搜索改网关侧 grep（见 §2.1）。第 6 步执行不再等 dc：网关直接起启动器
    （见 §1.7），文件网关继续用 files 后端——files 不受这堵墙影响。

13. **files 后端读二进制会崩（第 3 步实测，2026-12-08）。**
    网关内容搜读到 `archive\...\chrome-bot3\CrashpadMetrics-active.pma`
    （1,048,576 字节，Chrome Crashpad 二进制）后，读调用立即报 `-32603`，
    随后全部 files 工具报 `gateway_internal_error`，工具数 77→61，
    必须杀 agent 进程 + `Start-ScheduledTask 1MCP-Lab` 重启恢复。
    无扩展名的 Chrome 扩展缓存文件读后只报 `-32000 schema_budget_exceeded`，
    后端还活着（单文件跳过可继续）。结论：网关绝不能让 files 后端读二进制；
    内容搜只读文本扩展名白名单（见 §2.1），读前按名判断，读后仍嗅探；
    `schema_budget_exceeded` 按单文件失败跳过，`gateway_internal_error` /
    `-32603` / 连不上才算后端死亡，搜到一半遇上就报 502，不交残缺结果。
    同理，`GET /api/v1/read` 的 `raw=1` 保持 501（无安全的二进制读法）。

---

## 4. 目录树（从零开始的新目录结构）

新树从零建，不沿用 v0.2.0 的 Python `server/` 结构，也不沿用 MuseLink 的 `app/` 结构。
v0.2.0 的文件留在 git 历史和 v0.2.0 tag 里，不搬进新树。

```
MuseBridge/
  README.md                  # 中文为主，12 节不变：定位、快速开始、架构、安全、故障排查
  LICENSE                    # MIT（已定）
  CHANGELOG.md               # 每版记一笔；v0.3.0 一节待小文确认后写
  .gitignore                 # 数据目录、令牌文件、构建产物、前端依赖一律忽略
  go.mod / go.sum            # Go 后端依赖；版本第 2 步钉死
  cmd/
    musebridge/
      main.go                # 启动编排：读配置 → 起后端 → 开窗口 → 注册托盘（约 200 行以内）
    launcher/
      main.go                # 启动器入口：只做参数解析 + 调执行器起子进程 + 转发 I/O
  internal/
    gateway/                 # HTTP 服务、路由表、鉴权与限流中间件
      server.go  router.go  middleware.go
    mcp/                     # 1MCP 客户端：POST /mcp、tools/list、工具名映射
      client.go  tools.go
    token/                   # 令牌建 / 轮换 / 停用 / 撤销、SHA-256 存储、操作开关与目录子树
      token.go  store.go  scopes.go
    approval/                # 风险三档、本机弹窗、远程审批台、配对码、PIN、限时免批
      policy.go  jobs.go  service.go  remote.go  pairing.go  grants.go
      web/                   # 远程审批台静态页（只做审批，不做文件操作）
    exec/                    # 作业表、起进程、读输出、超时强杀、取消、长轮询；启动器侧起进程 + 转发 I/O
      job.go  runner.go  validate.go  run_windows.go  run_other.go
    files/                   # 路径守卫、授权根与别名、内容哈希（edit_version）
      pathguard.go  roots.go  version.go
    net/                     # 连接状态、Serve 状态只读探测
      status.go  serve.go
    shell/                   # MyGo 窗口壳：窗口、托盘、通知、开机自启、单实例锁
      window.go  tray.go  notify.go  autostart.go  single.go
    config/                  # 配置文件与数据目录、默认值
      config.go
    audit/                   # 只追加审计日志文件
      audit.go
  web/                       # React 前端
    package.json  vite.config.ts  tsconfig.json
    src/
      App.tsx  main.tsx
      pages/                 # Tokens.tsx  Approvals.tsx  Status.tsx  Settings.tsx
      components/            # 通用组件（令牌卡片、审批卡片、状态灯等）
      lib/                   # api.ts（调本机后端） i18n.ts（中文默认、英文第二）
    public/                  # 图标等静态资源
  scripts/
    build.ps1                # 前端构建 + Go 构建 + 打包（第 8 步用）
    dev.ps1                  # 本机开发启动（前端开发服务 + Go 后端）
  docs/
    design.md                # 本文的仓库内副本（第 2 步建骨架时放进来）
    security.md              # 安全边界的使用说明（给用户看的大白话版）
    setup.md                 # 安装与首次配对步骤
  tests/
    gateway_test.go  token_test.go  approval_test.go  pathguard_test.go
                             # Go 单元测试；前端测试放 web/src/**/*.test.tsx
```

每个目录只放它自己模块的东西：网关不放令牌存储、审批不放文件读写、
执行器不放托盘代码。跨模块只走导出的函数，不直接读对方的内部文件。

---

## 5. 和 MuseLink 对照

### 5.1 哪些学（令牌、审批两样安全设计）

| 学什么 | MuseLink 的做法 | 重做时怎么做 |
|---|---|---|
| 令牌 | 磁盘只存 SHA-256 哈希，明文只在新建 / 轮换时一次性展示；每个令牌独立操作开关与目录子树，停用 / 轮换 / 撤销只影响该令牌 | 原样学，见 §1.5、§3 第 1 条；令牌管理只走本机 UI |
| 审批 | 文件层一次授权、命令层每次按风险分流（Auto / Session / Always 三档）；本机弹窗 + 远程审批台；审批凭证与 Muse 令牌走两套，审批台强制拒绝带 `Authorization` 头的请求 | 原样学，见 §1.6、§3 第 2、5 条；远程审批台保留，配对码 3 分钟一次性、高风险须 PIN |

### 5.2 哪些不学（要补的三样 + 不要的一样）

| 不学 / 要补 | MuseLink 的缺口 | 重做时怎么做 |
|---|---|---|
| 大文件分片要补 | MuseLink 有分片读（默认 2 MiB、上限 4 MiB，`raw=1` 32 MiB），但 1MCP 侧上次实测 8.4 MB 文件三种读法全报错；MuseLink 自己读大文件也不稳 | §2.1 的读接口自带 `offset` / `limit` / `raw` 分片；第 3 步先实测 1MCP 的单次上限，再定分片大小与重试，不一次读整文件 |
| 写冲突 412 乐观锁要补 | MuseLink 有 `edit_version` / `if_version`、冲突回 412；1MCP 没有， 并发写会丢改动 | §2.1 的写接口自带 `if_version`，读返回 `edit_version`（内容哈希）；对不上回 412，不覆盖；锁只在外壳内有效，外部编辑器不参与，要在文档里写明 |
| 作业取消要补 | MuseLink 有作业取消接口；1MCP 只有起进程，没有作业状态查询，白名单内也没有取消工具 | §2.1 自带 `GET /api/v1/exec/{job_id}` 长轮询 + `POST /api/v1/exec/{job_id}/cancel`；外壳自己记作业表与启动器的 PID 再杀，杀启动器后作业对象 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 连带杀整棵进程树，不只杀单个 PID，不走白名单外的 `kill_process` |
| 更新器不要 | MuseLink 的更新器指着上游的 Releases 与公钥，fork 后直接打包会去上游查更新、甚至装回上游的程序 | 整套不要：不写更新器、不留更新入口、不留更新配置；以后要更新再另起设计，由小文定 |

### 5.3 哪些坑不踩

| 坑 | MuseLink 的教训 | 重做时的硬性要求 |
|---|---|---|
| 单文件四千行 | MuseLink 后端有单个文件上千行、前端也有大文件，改一处怕牵全身 | §1 硬性要求：单个文件不许超过约 500 行；超了拆文件；提交前数行数 |
| 三套接口并存 | MuseLink 同时有旧版 `/api`、新版 `/agent/v1`、远程审批台 `/approval` 三套，旧版默认关闭但还在，新版与旧版语义还不一样 | 只留 §2.1 的一套 `/api/v1/` 给 Muse；旧版直接砍，不保留、不兼容；远程审批台是另一套凭证的审批系统，不计入 Muse 接口，见 §2.2 |
| 更新器指着上游 | 更新地址与公钥都是上游的，fork 后不改就会装回上游 | 更新器整套不要，见 §5.2；打包脚本里不写任何更新地址 |

---

## 6. 版本号建议

- 沿用 MuseBridge 仓库，不建新仓库。
- 下个版本：**v0.3.0（需小文确认）**。
- 理由：v0.2.0 是 Python 状态页 + 网页仪表盘；v0.3.0 是 Go 后端 + React 前端 +
  MyGo 原生窗口壳 + 网关 + 令牌 + 审批，是大改、不是修 bug，按语义化版本升中间位。
- 版本号放哪：第 2 步建骨架时写进 `go.mod` 旁的版本文件 / `README.md` /
  `CHANGELOG.md` 的 v0.3.0 一节，三处一致；打 tag 的事等第 8 步打包验收时再做，
  本文不打 tag、不推代码。
- 提醒：v0.3.0 只是建议，**需小文确认**后才算定；他点头前，第 2 步先按 v0.3.0 写，
  他改主意就按他说的改。

---

## 7. 后续步骤对应关系与遗留问题

| 步 | 做什么 | 对应本文哪节 |
|---|---|---|
| 2 骨架 | Go 后端 + React 空界面 + MyGo 窗口能打开；单文件 500 行检查先跑起来 | §1、§4 |
| 3 网关 | 接 1MCP：列目录 / 读 / 写 / 建目录 / 搜；先实测 1MCP 单次读上限与 `start_process` 返回形状 | §2.1 前 7 个接口、§3 第 3、6 条 |
| 4 令牌 | 令牌建 / 轮换 / 停用；磁盘只存哈希 | §1.5、§3 第 1 条 |
| 5 审批 | 三档风险、本机弹窗、远程审批台、配对码、PIN、限时免批 | §1.6、§2.2、§3 第 2、5、8、9 条 |
| 6 执行 | 作业表、长轮询、取消（杀整棵树）、超时强杀、启动器 | §1.7、§2.1 后 3 个接口、§3 第 4 条 |
| 7 联网托盘 | Serve 映射核对（提议 `:9444` → `127.0.0.1:18080`）、托盘、通知、开机自启 | §1.8 |
| 8 打包验收 | 前端构建 + Go 构建 + 打包、按 README 实测、打 v0.3.0 tag（需小文确认） | §4 `scripts/build.ps1`、§6 |

遗留问题（这步不定，留给后步）：

1. 1MCP 的 `read_text_file` / `read_file` 单次大小上限、超限报什么错，第 3 步实测后再定最终分片数。
   （第 3 步已实测：files 整读上限约 1.5MB，2MB 起报 `-32000 schema_budget_exceeded`，
   8MB 整读曾把 files 后端读崩（工具数 77→61，重启恢复）；files 单写上限 64KB，
   超了报 HTTP 500 且一个字节都不写；网关定为整读上限 1.5MB，超限返回 413
   （写清 1.5MB 限额、分片读暂不支持），不走 dc 按行拼装（本机 dc 已堵，见 §3 第 12 条）；
   写分块 48KB，首块 write_file、后续块 append_file。）
2. `dc_1mcp_start_process` 返回里有没有进程句柄 / PID，第 3 步跑一次 `list-tools` 看参数与返回形状，再定作业取消的具体杀法。
   （第 3 步已确认：返回纯文本里有 PID，如 `Process started with PID 36376`，
   第 6 步取消靠解析这个 PID，没有结构化句柄。）
   （第 6 步结论：执行改走网关直起启动器，不再用这个 PID——网关直接拿启动器的进程句柄杀，见 §16。）
3. 1MCP 的 files 服务有没有句柄校验（防逃逸、防 `..`、防重解析点），第 3 步核实；
   如果没有，网关层自己加路径校验，不直接把相对路径透传给 1MCP。
   （第 3 步已核实：files 服务自带逃逸校验，目录外拒绝、指向外面的联接拒绝跟随；
   网关层仍按本设计加了自己的路径守卫，不透传相对路径。）
4. 本机后端端口 `18080` 与 Serve 映射 `:9444` 都是提议值，第 2 步 / 第 7 步以本机
   `netstat` 与 Serve 状态核对为准，有冲突就换，不改设计。单实例锁原提议的端口 `18091`
   已废弃：第 2 步改用 MyGo 自带的文件锁实测通过，18091 继续空着（见 §1.3）。
   第 8 步 Go 后端接管 18080 时，旧的 Python 状态服务 / exe 要先停掉，避免两边抢端口。
5. 前端构建工具链（Node / pnpm 版本）与 Go 工具链版本，第 2 步在 PC 上以实装版本为准写进 `docs/setup.md`。
6. MyGo 窗口壳待确认（第 2 步确认）：本项目钉死用的 MyGo 版本（AxonHub 用 v0.10.0，
   不默认照抄，要以第 2 步在 PC 上能编过、能跑起来的版本为准）；
   PC 上 WebView2 Runtime 到底装没装（没装的话，是随程序放 `WebView2Loader.dll`，
   还是先装 Runtime，第 2 步查完再定）；MyGo v0.10.0 的托盘接口
   （`NewTray`、点击、右键菜单、关窗藏托盘）与本设计 §1.3 的用法对不对得上，
   对不上第 2 步改 §1.3，不硬套。（第 2 步已确认：go.mod 钉死 v0.10.0，在 PC 上编过、跑起来了；
   WebView2 Runtime 已装，158.0.4370.61，窗口能渲染；托盘接口全对得上，工人与审核都亲手验过。
   第 3 步不用再查。）
7. 沙箱机制落地（第 6 步已实测，结论如下，§1.7 已按此改）：本机 dc 仍堵，
   执行改走网关直起启动器（Go `os/exec`），不再经 1MCP；启动器的进程句柄
   就是网关手里的 `*exec.Cmd`，取消 / 超时直接杀启动器进程；
   启动器在网关起的进程里能建受限令牌（去特权）、降完整性到 Low、建作业对象
   （实测：沙箱内写工作目录被拒、不进沙箱的同一条命令写成功，证明 Low 完整性
   在生效；取消后父子进程全无，
   证明 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 连带杀整棵树）；
   超时强杀与退出码 125 的双条件判定（码 + stderr 里 `musebridge-launcher: ` 开头那行）
   实测对得上，子进程自己退 125 时不误判成启动器失败。
   实现注意点（第 6 步已验到）：启动器持有的作业句柄不让子进程继承
   （建作业对象时句柄不可继承），启动器死后整棵树真死了，
   不只启动器自己的进程没了。网关启动时记下启动器的 SHA-256，
   每次执行前重算核对，对不上不启动（见 §1.7）。
   Low 完整性下子进程连工作目录也写不了（这就是沙箱的写边界），
   所以沙箱内要写文件的构建命令会失败，须走 `unsandboxed=true`（Always 档 + PIN）；
   以后如需沙箱内写项目目录，另起设计给目录加低完整性写授权，不在这步做。
8. 网关调 1MCP 的新依赖（第 3 步新增）：网关走 Tailscale Serve 地址调 1MCP，
   Tailscale 必须在线——Tailscale 一掉，网关就断（第 4 步令牌校验在网关本地，
   不依赖这条链路）。等 1MCP 修好回环 dc 再回来评估要不要改回回环；
   在那之前不要把回环当成备用链路悄悄接回去。
   打包时（第 8 步）启动器必须给网关供 `MUSEBRIDGE_MCP_ADDR`（环境变量或配置文件），
   真实尾网域名绝不进仓库。
9. 1MCP 重启后 mcp 会话失效、无自动重连（第 3 步审核一般项，第 4 步已修）：
   `Initialize` 只跑一次，会话 ID 存下再也不重置，重启完网关一直 502、得手动重启
   网关才恢复。第 4 步修法：会话类错误（HTTP 404/410、会话找不到、连接被拒）触发
   重置会话 + 重初始化、重试一次；其余错误原样返回，不重试（写操作不重复执行）。
   第 4 步实测：重启 1MCP 后网关一次调用即恢复，不用手动重启网关。

---

## 8. 自测记录（写完对照验收标准逐项核对，2026-12-08 已核过；打回修完后 2026-12-08 又核过两次）

- [x] 1. 模块清单：后端 Go、前端 React、MyGo 窗口壳、网关、令牌、审批、沙箱、联网 / 托盘，
  各自职责和文件位置齐全；“单个文件不许超过约 500 行”已写进 §1。
- [x] 2. 接口清单：只一套 `/api/v1/`（11 个），无旧版 / 新版两套并存；
  每个接口写了方法、路径、作用、参数、返回；每个接口写了 1MCP 对应工具或“无对应、放外壳做”。
- [x] 3. 安全边界清单：令牌磁盘只存 SHA-256 哈希、明文只在新建时显示一次；
  审批凭证与 Muse 令牌走两套，审批台只能批、不能调文件接口；
  1MCP 鉴权 OFF，网关只在外壳验过令牌和目录范围后才调 1MCP；执行默认进沙箱。
  全部在 §3，共 11 条。
- [x] 4. 目录树：从零开始的新目录结构，每个目录放什么已写清，见 §4。
- [x] 5. 和 MuseLink 对照：学三样（令牌、审批、沙箱）、不学四样
  （大文件分片要补、写冲突 412 要补、作业取消要补、更新器不要）、
  不踩三坑（单文件四千行、三套接口并存、更新器指着上游），见 §5。
- [x] 6. 版本号建议：沿用 MuseBridge 仓库，下个版本 v0.3.0，并标明“需小文确认”，见 §6。
- [x] 脱敏 grep：全文 grep 真实主机名、用户名、尾网名、内网 IP、邮箱、密钥、令牌明文，
  0 命中（自测命令与结果见汇报；打回修完后又 grep 过两次，仍是 0 命中）。

## 9. 修订记录（审核打回第 1 次重派，2026-12-08）

审核结果：致命 0、严重 1、一般 2、建议 5 条，全部修进本文，只改本文档，不写代码。

- 严重：exec 沙箱与“只走 1MCP”自相矛盾。按监督员定的方案②修，不选方案①
  （exec 绕开 1MCP，等于两个发动机）、不选方案③（放弃默认沙箱）。
  改了 §1.1（“进程一律走 1MCP”改成“进程经 1MCP 起沙箱启动器”）、§1.4、§1.7
  （整节重写：启动器 `musebridge-launcher.exe` 是什么、放哪、argv 数组传参、
  输出原样转发、退出码映射、退出 125 是启动器失败、取消杀启动器后作业对象
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 连带杀整棵树、启动器本身不进沙箱但只干一件事）、
  §2.1 的 exec / 取消两行、§3 第 4 条、§4 目录树（加 `cmd/launcher/`）、
  §7 第 7 条（沙箱机制到底怎么落到 1MCP 起的进程上，第 6 步实测）。
- 一般 1：§3.7 与 §3.3 不一致。修了 §3 第 7 条：超出工作目录的授权根保留选项，
  但须先扩 1MCP 的 files 作用域（PC 配置改动）并写进审计，没扩之前网关建令牌时就拒绝。
- 一般 2：MyGo 窗口壳没定义。修了 §0、§1.3、§1 模块表第 3 行：
  写死 MyGo 库 `github.com/egoist/mygo`（AxonHub 用 v0.10.0）、Windows 渲染靠系统
  WebView2 Runtime、入口复用 AxonHub 桌面版 `cmd/axonhub-desktop/main.go` 的模式
  （`mygo.App.Run()` + `WhenReady` + `NewWindow` + 关窗藏托盘）、不接更新器插件；
  没确认的三件事补进 §7 第 6 条。
- 建议 1：§2.1 list 的映射栏补了 mtime 来源（逐文件调 `files_1mcp_get_file_info`），
  并改成 mtime 只在 `with_sizes=true` 时给，注明 5000 条目录最多 5000 次额外调用、开销大。
- 建议 2：exec 取消写明杀整棵进程树，不只杀单个 PID（§2.1 取消行、§1.7、§5.2）。
- 建议 3：审批台加了 Origin / 同源校验（§2.2、§3 第 2 条）：写请求须同时过
  `Origin` 同源 + 自定义头 `X-MuseBridge-CSRF`。
- 建议 4：§1.1 的 18080“无冲突”改成“目前空着，第 2 步以 netstat 为准”，
  并补了第 8 步 Go 后端接管 18080 时旧的 Python 状态服务 / exe 要先停掉（§1.1、§7 第 4 条）。
- 建议 5：500 行的数法写清了（`wc -l`，含空行与注释），第 2 步照此执行（§1 开头）。

## 10. 修订记录（审核第 2 轮通过后、给小文看之前，第 2 次重派，2026-12-08）

审核结果：致命 0、严重 0、一般 1、建议 4 条，全部修进本文，只改本文档，不写代码。

- 一般：§1.7“程序名不得是 shell 本身”和 §2.1 的 mode=powershell/cmd 对不上。
  修了 §1.7：改成“禁止的是 `cmd /c` 与 `powershell -Command` 的单字符串形式，
  shell 本身当程序名、带数组参数时允许”，mode 里的 powershell、cmd 两档留着，
  启动器直接起 `powershell.exe` / `cmd.exe`，参数走 argv 数组；
  校验改成拦 `--` 后面的 `/c`、`-Command`、`-c` 这类把字符串当命令跑的开关。
  没选另一条路（mode 只能 direct、删掉 powershell/cmd 两档）。
- 建议 1：退出码 125 会和子进程的真实退出码撞上。修了 §1.7、§2.1 的 exec 查询行、
  §1.7 文件清单：网关认启动器失败要同时看码和 stderr 里启动器那行错，
  退出码 125 且 stderr 里有 `musebridge-launcher: ` 开头的那行，两个都对上才算启动器失败；
  只退出 125、stderr 里没有那行，就是子进程自己退了 125。
- 建议 2：启动器 argv 的具体格式没写。修了 §1.7：补了约定
  `musebridge-launcher.exe --root <授权根绝对路径> --cwd <工作目录绝对路径> -- <程序> <参数…>`，
  第 6 步照此实现。
- 建议 3：§3.7“建令牌时就拒绝”没写网关怎么知道 1MCP 的作用域扩没扩。
  修了 §3 第 7 条：建令牌时网关调 `files_1mcp_list_allowed_directories` 核对，
  里面没有要扩的目录就拒绝。
- 建议 4：启动器本身不进沙箱，网关起它之前最好验一下二进制。修了 §1.7、
  §1.7 文件清单、§7 第 7 条：启动时核对一次安装目录里启动器的哈希或签名，
  对不上不启动、直接拒绝执行并写进审计；低优先级，第 6 步顺手做。
- 实现注意点（不用改设计，已写进 §7 第 7 条实测项）：启动器持有的作业句柄不能让子进程继承过去，
  否则启动器死了句柄还在、连带杀不触发；第 6 步实测要验启动器死后整棵树是不是真死了，
  不只验启动器自己的进程没了。

## 11. 修订记录（第 2 步重派复验，2026-12-08）

- 单实例锁：§1.3 原提议的锁端口 `127.0.0.1:18091` 废弃，改用 MyGo 自带的文件锁
  `mygo.App.RequestSingleInstanceLock`（`internal/shell/single.go` 已按此实现，
  第二个启动直接退出、第一个窗口重新显示，第 2 步在 PC 上实测通过，18091 继续空着）。
  §7 第 4 条同步改掉，不再把 18091 列为提议值。按 §7 第 6 条“对不上第 2 步改 §1.3，
  不硬套”处理。

## 12. 修订记录（第 2 步审核通过后，监督员按审核建议补，2026-12-08）

- §7 第 6 条：MyGo 三件事记成第 2 步已确认（版本 v0.10.0、WebView2 已装 158.0.4370.61、
  托盘接口对得上），第 3 步不用再查。
- §1.1 网关文件清单：补上已有的 `frontend.go`（内嵌前端的服务）；注明 middleware.go 在第 4 步、
  audit.go 在第 5–6 步才加，骨架阶段没有是正常的。

## 13. 修订记录（第 3 步网关改走 Serve，2026-12-08）

- §1.4：网关调 1MCP 从本机回环 `:3050` 改成 Tailscale Serve 地址
  （`https://<尾网域名>:9443/mcp`，真实域名走 `MUSEBRIDGE_MCP_ADDR` 环境变量，
  不进仓库）。原因：第 3 步实测，回环会话调 dc 工具必败（`-32000
  interaction_capacity_exceeded`），1MCP 0.40.3 源码证实是 legacy 交互租约机制
  （`legacyInteractionLease.js`、`privateInteractionConnection.js`、
  `requestInteractionScope.js`：legacy 后端一次只能一个 interaction，名额 128，
  transport 不关闭就永久占着）；Serve 会话进 modern bridge（`canonicalSchemaProjection`
  为真）才调得通。已排除：重启 agent、发 `notifications/initialized`、空 capabilities、
  加 `X-Forwarded-*` 头、重试——全失败；`inboundHttpEra` 只有 `dual` 与 `legacy-only`
  两档，改它逼不出 modern；现代协议头（`2026-07-28`）要求请求带 `_meta` 信封，
  等于按私有新协议重写客户端，不在第 3 步做。客户端 `Proxy: nil` 不变
  （PC 的代理会把尾网地址送错地方）。
- §7 第 1–3 条：记成第 3 步已实测的结论（整读上限约 1.5MB、单写上限 64KB、
  `start_process` 返回文本里有 PID、files 服务自带逃逸校验）。
- §7 新增第 8 条：网关依赖 Tailscale 在线；打包时启动器要供 `MUSEBRIDGE_MCP_ADDR`；
  等 1MCP 修好回环 dc 再评估改回。
- 2026-12-08 07:15 更正：改走 Serve 后，网关初始化通了、files 全通，
  但 dc 仍不通——同款 Python 客户端在 VM 上调 dc 次次成功，在 PC 本机上
  （同一份代码、同一个 Serve 地址）次次报 `-32000`；PS 客户端在 PC 上走 Serve
  也一样失败。结论：dc 只有从远程尾网节点调才通，PC 本机发起的会话
  （回环与 Serve 都一样）一律被 legacy 交互租约堵死。网关跑在 PC 上，
  所以第 3 步的大文件分片读与按内容搜索目前无解，等监督员定新方向；
  上面“Serve 会话能进 modern bridge 才调得通”一句只对远程节点成立，
  在此更正。
- 2026-12-08 07:20 监督员定方向：第 3 步先交 files 版，不重写协议、也不等 dc。
  内容搜索改网关侧 grep（§2.1 已改），大文件读超 1.5MB 返回 413（§7 第 1 条已改），
  本机 dc 被堵的结论与对照证据记入 §3 第 12 条。第 6 步执行也要 dc，到时再定说法。
- 2026-12-08 补记：按文件名搜也改网关侧——`files_1mcp_search_files` 在整根
  `D:\Workspace\Muse` 下 100000 条就停（`stopped after visiting 100000 entries`），
  整根搜不动。网关侧搜跳过生成目录（`.git`、`node_modules`、`dist`、`.venv`、
  `__pycache__`），见 §2.1 搜索行。
- 2026-12-08 07:50 补记：内容搜读二进制会把 1MCP files 后端读崩。网关日志定位：
  读 `archive\...\chrome-bot3\CrashpadMetrics-active.pma`（1,048,576 字节，二进制）
  后立即 `-32603`，随后全部 files 调用报 `gateway_internal_error`，工具数 77→61，
  必须重启 1MCP 恢复。无扩展名的 Chrome 扩展缓存文件读后只报 `-32000
  schema_budget_exceeded`，后端还活着。修复：内容搜只读文本扩展名白名单
  （§2.1 搜索行），读前按名判断，读后仍嗅探；`schema_budget_exceeded` 不再算
  后端死亡（单文件跳过继续搜），只有 `gateway_internal_error`/`-32603`/连不上
  才算后端死亡，搜到一半遇上就报 502 而不是把残缺结果当完整结果交出去。
- 2026-12-08 08:34 监督员定：搜索加子目录范围参数 `path`（默认整根别名），
  不接受整根 16 分钟。整根是 `D:\Workspace\Muse`，含浏览器配置、node_modules
  等大杂烩，扫一次没法用；搜单个项目才是正常用法。网关侧 grep 只是临时方案，
  等 1MCP 修好本机 dc 就换回 `dc_1mcp_start_search`。测试改在 MuseBridge-v03
  上实测，须 1 分钟内出结果，并与系统搜索逐条对上。

## 14. 修订记录（第 4 步令牌，2026-12-08）

- 令牌落地：`internal/token/`（token.go 令牌与哈希比对、store.go 磁盘存储、
  scopes.go 操作开关与目录子树）；`internal/gateway/middleware.go`（鉴权与
  未鉴权限流 1000 次 / 60 秒）；`internal/gateway/tokens_local.go`（本机令牌管理，
  只走 `/local/v1/tokens`，不在 `/api/v1/` 里留任何建 / 改 / 删令牌的接口）；
  令牌页 `web/src/pages/Tokens.tsx`（建 / 轮换 / 停用 / 启用 / 撤销，明文只显示一次）。
- 鉴权规则写死：除健康检查外，每个 `/api/v1/` 接口都验令牌（无令牌 401、
  错令牌 401、停用 403、操作没开 403、目录越界 400）；比对用恒定时间比较，
  不用 `==` 比字符串；`GET /api/v1/health` 例外，只返回 ok 与版本（见 §2 开头）。
- 建令牌时调 `files_1mcp_list_allowed_directories` 核对目录在 1MCP 作用域内，
  在外的根建时就拒绝（§3 第 7 条的落地）。
- §7 新增第 9 条：1MCP 重启后会话失效已修（会话类错误重置重连、重试一次），
  不拖到第 7 步；`tools.go` 里 `Classify` 把任何“HTTP 500”都算后端死亡那条是
  低优先级，这步不动，留档以后收窄。
- §13“07:40 补记”时间戳写早了，改成只留日期（分钟去掉）。
- 窗口副标题“骨架版”已改掉：现在副标题不带版本号，只说“把个人 Muse 连到这台电脑的桌面程序”。
- 搜索比对脚本两侧用同一张扩展名表：compare-search.ps1 的系统侧改成网关
  `textExts`（103 种）+ `textNames`（16 个无扩展名文本文件），不再用 16 种的窄表。
- `middleware.go` 在第 4 步已加（§12 的注记兑现）；`audit.go` 仍在第 5–6 步。

## 15. 修订记录（第 5 步审批，2026-12-08）

- 审批落地：`internal/approval/`（policy.go 三档分类、jobs.go 待批作业与
  Session 档 3 分钟自动拒绝、grants.go 限时免批只存内存、pairing.go 配对码
  与会话与 PIN、service.go 提交与批复、remote.go 远程审批台路由与 Origin +
  CSRF 双校验、web/approval.html 远程审批台静态页）；`internal/audit/audit.go`
  （只追加审计日志，哈希链，改写 / 删除可被发现）；`internal/gateway/`
  （exec_handlers.go 提交 / 查询 / 取消作业、approvals_local.go 本机审批
  接口与配对码与 PIN 设置）；审批页 `web/src/pages/Approvals.tsx`
  （待批列表、仅允许这一次 / 本次会话允许该项目 / 拒绝、限时免批、配对码、PIN）。
- 分工写死：第 5 步只分类和把关，不真的起进程。`POST /api/v1/exec`
  提交后按风险分类：Auto 与免批覆盖的返回 approved（只记录“可直接放行”，
  不执行），Session / Always 返回 pending_approval，批了才放行；实际起进程、
  沙箱启动器、作业表执行、取消执行都是第 6 步的事。这步不写 launcher、
  不调 `dc start_process`。
- 隔离写死：审批凭证与 Muse 令牌走两套；审批台强制拒绝任何带
  `Authorization` 头的请求；审批台会话 Cookie 的 Path 只限 `/approval`，
  不会带到 `/api/v1/` 或 `/local/v1/`；审批台没有改本机授权目录的接口。
  写请求须同时过 Origin 同源 + `X-MuseBridge-CSRF` 头，缺一道直接拒绝；
  读请求有 Origin 时同样核对。
- PIN 落地：磁盘只存加盐哈希（PBKDF2-HMAC-SHA-256，10 万次迭代），
  高风险（Always）批复在远程审批台上须验独立 PIN；档位 3 限时免批也要 PIN。
  本机审批页不验 PIN（人在机器跟前）。配对码与 PIN 都不走 Muse 接口。
- 限时免批落地：只存内存，零持久化；档位 2 沙箱内免审批、档位 3 高风险
  完全免审批；15/30/60 分钟预设或自定义 1–24 小时；档位 3 超 4 小时须把
  时长数字输一遍二次确认；重启、停用、撤销令牌立即清空。
- 审计落地：每次令牌校验、文件写、命令提交、批复、取消、停用、限时免批、
  配对、会话收回、超时自动拒绝都写一条（时间、令牌 ID、操作、摘要、结果）；
  审计文件只追加，哈希链防改写 / 删除；不做日志页、不做查询接口。
- `audit.go` 在第 5 步已加（§12 的注记兑现）；`middleware.go` 的令牌校验
  现在每次写审计。`tools.go` 里 `Classify` 把任何“HTTP 500”都算后端死亡
  那条仍是低优先级，这步不动，留档以后收窄。

## 16. 修订记录（第 6 步执行与沙箱，2026-12-08）

- 路线改了（第 5 步派活时未定，第 6 步派活时定死）：网关用 Go 的 `os/exec`
  直接起沙箱启动器，不走 1MCP 的 `dc_1mcp_start_process`。原因：PC 本机发起的
  dc 调用被 1MCP 的 legacy 交互租约堵死（第 3 步已证实，报 `-32000
  interaction_capacity_exceeded`；VM 侧调 dc 是通的，但网关在 PC 上跑，
  绕不过去）。沙箱是启动器 `musebridge-launcher.exe` + 受限令牌
  （去特权）+ Low 完整性 + 作业对象（`KILL_ON_JOB_CLOSE`），只换
  “怎么把启动器起起来”这一跳；写边界为什么靠完整性而不是写受限令牌，
  见下面“沙箱的已知边界”。文件网关继续走 1MCP 的 files 后端（files 不受这堵墙影响）。
  改了 §1 表格第 4、7 行、§1.1、§1.4、§1.7、§2.1 exec 三行、§3 第 4、12 条、
  §4 目录树、§5.1 沙箱行、§7 第 2、7 条。
- 执行落地：`internal/exec/`（job.go 作业结果与命令翻译、runner.go 起进程、
  读输出、超时强杀、取消）；`internal/sandbox/`（sandbox.go 通用接口与
  125 双条件判定、run_windows.go 启动器侧：标准库 LazyDLL 直调 kernel32 /
  advapi32，不引新依赖、run_other.go 非 Windows 返回不可用）；
  `cmd/launcher/main.go`（启动器入口，只做参数解析 + 调沙箱起进程）；
  `internal/gateway/exec_handlers.go`（提交 / 长轮询查询 / 取消真的执行）；
  批了才执行：Auto 与免批覆盖的提交后立即起进程（`wait_ms` 内跑完直接返回
  完整输出），Session / Always 先返回 `pending_approval`，人批了才经
  `OnApproved` 钩子起进程；没批、拒了、过期的一律不执行。
- 命令字符串不拼 `-Command`：mode=`powershell` / `cmd` 的 `command` 字段由
  网关原样写进工作目录下的临时脚本文件（`.ps1` / `.bat`，跑完即删），
  再让 shell 跑这个文件（powershell `-File` 另附一行 `exit $LASTEXITCODE`，
  cmd `/c <文件>`）。启动器只放行这两例外的精确形式：`-File` 后面必须是
  工作目录内的 `.ps1` 文件，`/c` 后面必须是工作目录内的 `.bat` / `.cmd`
  文件；其余位置的 `/c`、`-Command`、`-c`、`-EncodedCommand` 一律拒绝。
  `direct` 只接受程序名 + 参数数组，不接受命令字符串。
- 超时归网关管：网关拿着启动器的进程句柄，到 `timeout_sec` 直接杀启动器，
  作业状态记 `timeout`。启动器自己没有计时器，但子进程退出后它先调
  `TerminateJobObject` 再退出，让子进程留下的孙进程不逃出作业。
  作业对象限额实测值：作业内存与单进程内存各 2 GiB，活动进程数 128。
- 启动器二进制核对：网关启动时记下安装目录里启动器的 SHA-256，
  每次执行前重算核对，对不上不启动、直接拒绝执行并写进审计。
- 审计补齐执行全程：`exec_submit`（提交，含沙箱不可用的拒绝）、
  `exec_start`（开始）、`exec_end`（结束，含启动器失败）、`exec_cancel`
  （取消）、`exec_timeout`（超时）；登出也记一条 `session_logout`
  （之前只有 `session_revoke`）。哈希链不断。
- 沙箱的已知边界（实测结论）：Low 完整性下子进程连工作目录也写不了，
  所以沙箱内要写文件的构建命令会失败，须走 `unsandboxed=true`
  （Always 档 + PIN，作业对象照样建、照样能连带杀树）；以后如需沙箱内
  写项目目录，另起设计给目录加低完整性写授权，不在这步做。
  为什么不用 `WRITE_RESTRICTED`（第 6 步实测三轮才定）：只开
  `DISABLE_MAX_PRIVILEGE` 时子进程正常起、但能写文件（不是沙箱）；
  加上 `WRITE_RESTRICTED` 后所有子进程启动即死
  （`STATUS_DLL_INIT_FAILED`，0xC0000142），连 `whoami.exe`、
  `cmd.exe` 都一样——写受限令牌在交互窗口站上拿不到写类权限；
  给 `WinSta0` 和 `Default` 桌面加用户 SID 的完全访问 ACE 也救不回来
  （令牌里用户 SID 本身就是写受限的）；另建窗口站也走不通，
  本机令牌没有建窗口站的权限（`CreateWindowStation` 报拒绝）。
  定案是受限令牌（去特权）+ Low 完整性（`S-1-16-4096`）+ 作业对象：
  子进程正常起、能读能跑、写工作目录被拒。排障时往交互窗口站和桌面上
  加过一条用户 SID 的完全访问 ACE（当时为验证窗口站假设），已留在本机，
  不影响正常使用；这步的沙箱不依赖它。
- 顺手修（第 5 步审核定的）：build.ps1 的 pnpm stderr 老毛病——pnpm 两行
  周围把 `$ErrorActionPreference` 临时改成 Continue，改看 `$LASTEXITCODE`
  判断真失败，修完 build.ps1 自己一遍跑通（另加编启动器与 console 版）；
  清 PC 上 v03 目录里多出来的 28 个文件（24 张第 4 步截图 BMP 原图、
  shot.py / click.py / probe-size.bmp、web/tsconfig.tsbuildinfo，JPG 证据留着）；
  设计稿 §1.6 文件清单：不存在的 local.go 改成
  `internal/gateway/approvals_local.go` + `web/src/pages/Approvals.tsx`，
  §4 目录树同步改掉；router.go、server.go 开头过时注释改掉；
  gw-test5 里 5 条 Always 分类检查重命名 `class-always-<命令>`；
  不做：Always 任务永不过期——这步不动。
- gw-test5 回归按第 6 步语义更新：Auto 与免批覆盖的提交不再只返回
  `approved`（短等待内跑完返回 `done` / `failed`，没跑完返回 `running`），
  回归检查改为等作业到终态、验输出真实；其余 82 项的检查点不变。
- 第 6 步第一轮自测（gw-test6，2026-12-08）5 项 FAIL 的定性与修法：
  产品 bug 1 项——运行中作业的输出不可见：Runner 只在 finish 时写
  Output，运行中查作业永远空输出，取消/超时测试拿不到子进程 PID。
  修法：Result 挂 stdout/stderr 的带锁缓冲，Get 在 running 时实时拼
  输出（1 MiB 截断不变）；并补单元测试 TestLiveOutputWhileRunning
  （Windows + 已编出启动器才跑）。
  产品小缺 1 项——取消竞态：Cancel 在启动器还没登记进程句柄时返回
  false，取消可能丢。修法：Cancel 先记 cancelling 再看句柄，没句柄
  也算取消成功；Start 登记句柄后如已取消立刻杀；启动前失败时如已
  取消记 cancelled 不记 failed。
  测试 bug 3 项——gw-test6 的 Submit-Direct 用 `$args` 当参数名，
  PowerShell 里 `$args` 是保留的自动变量，数组传不进去，direct
  提交实际是空 args（direct git status 被当 Session、-Command 没
  触发 400）；`exit 3` / `exit 125` 首词 exit 不在 Auto 表里，应是
  `echo x; exit 3` / `echo x; exit 125`；取消测试没拿到 PID 时
  `Get-Process -Id $null` 抛错把脚本打断（Phases G–L 没跑），改为
  有 PID 才验进程树。网关本身对 direct git status 与 -Command 的
  处理实测是对的（400 / Auto 失败 128）。
  gw-test5 回归的 5 处提交检查同步放宽：短等待内跑完失败的作业提交
  时返回 `failed` 也算批过（分档/免批看的是批没批，不是退出码）。
- 第 6 步收尾（2026-12-08）：gw-test6 第三轮 52/52 全过；手动重启验证
  6/6 全过（旧会话 401、限时免批重启后消失、待批任务 404、新配对
  可用）；窗口站 ACE 已撤回——排障时加的那条用户 SID 完全访问 ACE
  （WinSta0 与 Default 各一条，GENERIC_ALL 映射的满权限）按索引
  DeleteAce 删掉（WinSta0 18→17 条、Default 10→9 条），重查 DACL
  确认只剩原有条目，删后启动器 smoke 与网关执行都正常。

---

## 17. 修订记录（沙箱砍掉，2026-12-08）

- 小文 2026-12-08 定：沙箱砍掉。命令直接跑，不再进受限令牌 + Low 完整性；
  写文件不再受限；把关只靠审批（§3 第 5 条三档）。
- 砍掉的代码：`internal/sandbox/` 整个包（`sandbox.go`、`run_windows.go`、
  `run_other.go`、`sandbox_test.go`）；校验逻辑（禁字符串命令开关、工作目录
  不得出授权根）与启动器协议（退出码 125 + stderr 标记行）挪进 `internal/exec/`
  （`validate.go`）；启动器改普通执行器（`run_windows.go`：只留作业对象 +
  转发 I/O）；`unsandboxed` 参数全删（接口、审批、分类规则），Always 里
  “显式要求不进沙箱”那条触发条件跟着删了，危险命令仍按自己的特征进 Always。
- 留下的：Job Object（内存 2 GiB、进程数 128、`KILL_ON_JOB_CLOSE` 杀整棵树）、
  启动器二进制 SHA-256 核对、argv 数组传参、临时脚本文件、退出码 125 协议、
  取消 / 超时杀启动器、执行全程审计。
- 设计稿改动：§0、§1 表第 4、7 行、§1.1、§1.2、§1.7（整节改成执行器）、
  §2.1 exec 行（删 `unsandboxed` 参数）、§3 第 4、5、8 条、§4 目录树、§5.1
  （沙箱行删了，“三样”改“两样”）、§6、§7 第 6 步行。
  §9、§15、§16 与 §7 第 7 条是历史记录（第 5、6 步当时按沙箱做的），留着不动，
  不再是现行机制。

## §18 修订记录（大调整，2026-12-08 晚）

审批全撤出项目：批准走 Muse 自带审批卡。`internal/approval` 整包删除，
命令分级、审批收件箱、限时免批、PIN、配对码、远程审批台全部删除。
网关硬边界只剩：令牌开关、授权目录、工具三档（始终允许/需要批准/禁止，
「需要批准」= 必须有新鲜汇报 + 活动流高亮）、强制汇报
（`POST /api/v1/report`，模式控有效期 严格 5 / 标准 10 / 宽松 30 分钟，
不汇报或过期拒绝其他调用）。活动流记录每次调用的工具、目标、字节、
文件加减行、耗时。日常脸面是托盘浮窗（MyGo Flyout 托盘锚定，点开、
失焦收起、可展开大窗）。需求见 `docs/requirements.md` 第八节；
与本节冲突的旧章节（审批、沙箱）以 §17、§18 为准。
