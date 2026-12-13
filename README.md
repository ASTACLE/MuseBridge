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
- **网关**：Go 后端监听 `127.0.0.1:18080`，经作者的虚拟局域网
  （主通道）与 Tailscale Serve（备用）供 Muse 调用；文件读写、
  搜索、命令执行都过授权目录硬边界。
- **原生窗口**：MyGo 壳，双击打开，关窗藏托盘，单实例。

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
   它读 [ONBOARDING.md](ONBOARDING.md) 照做，你点两次允许即可。

## 从源码构建（开发）

1. 装好 Go、Node.js、pnpm（版本见 `docs/setup.md`），并准备好 1MCP。
2. `scripts/build.ps1`：装前端依赖、构建前端、编出 `musebridge.exe`。
3. 双击 `musebridge.exe`。日志在 `%AppData%\MuseBridge\musebridge.log`。

开发时用 `scripts/dev.ps1`：前端开发服务 + Go 后端。

## 架构

- `cmd/musebridge/`：启动编排（读配置 → 起后端 → 开窗口 → 注册托盘）
- `cmd/launcher/`：命令执行器（作业对象管进程树，取消/超时杀整棵树）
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
- `scripts/`：构建、开发、1MCP 打包与 git 同步脚本
- `assets/`：logo 等静态资源
- `docs/`：安装说明（`setup.md`）、git 同步方案（`git-sync.md`）、
  架构决策记录（`adr/`）；验收截图与过程证据不进仓库

仓库根目录只放说明与配置：`README.md`、`ONBOARDING.md`（给新 Muse
读的接入文档）、`CHANGELOG.md`、`LICENSE`、`version.txt`、`go.mod`。

单个文件不许超过约 500 行，超了就拆。

## 安全

- 只走作者的虚拟局域网与尾网，不开公网端口；本地接口带会话令牌
  并校验来源；批准在 Muse 自带审批卡完成。
- 每个账号独立权限与授权目录，目录外一律拒绝；执行权限默认不勾。
- 凭证磁盘只存 SHA-256 哈希；密钥不进仓库、不进日志。
- git 同步拓扑见 `docs/git-sync.md`：云端只推电脑一条腿，
  电脑用自己的凭据镜像 GitHub，推前脱敏扫描。

## 版本

语义化版本，记录见 [CHANGELOG.md](CHANGELOG.md)；版本号以根目录
`version.txt` 为唯一来源，构建时注入二进制（`internal/config.Version`
无硬编码副本），`web/package.json` 与它保持一致（有守门测试盯着，
不一致测试会红）。
