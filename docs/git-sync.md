# git 同步链（2026-12-09 已打通：电脑已登录 GitHub，自动镜像）

拓扑：**云电脑 Muse →（SSH）→ 小文电脑裸仓库 →（小文自己的凭据）→ GitHub**。
按社区共识不留应用内 GitHub 同步工具（工具页入口与后端接口
2026-12-15 已撤）：同步就是标准 git 推分支 + tag，GitHub 收到
push 后由 CI（main 与 v* tag）与 release（v* tag）工作流自动触发。
脱敏门禁保留在推前检查：vm-push.sh 推前先扫待推树，命中不推；
电脑镜像推 GitHub 前再扫一次。
云端不存 GitHub 凭据；GitHub 那条腿失败不阻塞云电脑↔电脑同步，排队重试。

## 一次性搭建（小文在场时做，约 10 分钟）

1. 电脑上建裸仓库中转站（每个项目一个）：
   `powershell -File scripts\git-sync\pc-setup-mirror.ps1 -Project MuseBridge -GitHubRepo ASTACLE/MuseBridge -Public`
   它做三件事：建 `<授权根目录>\git-mirror\MuseBridge.git`（或 `MB_GIT_MIRROR` 指定） 裸仓库、
   装 post-receive 钩子（收到推送自动镜像 GitHub）、把 GitHub 设为裸仓库的 remote。
   公开仓库加 `-Public`：镜像前脱敏扫描，命中就拦下并写日志，不往外发；
   还可加 `-RequireApproval`：每次镜像前等小文在电脑上确认（生成待批文件，
   删掉批准文件才放行——机制见脚本注释，默认关）。
2. 云电脑仓库加 remote 指向电脑裸仓库（SSH，Windows 盘符路径
   用 scp 写法 `用户@主机:D:/...`，不要加前导斜杠）：
   `git remote add pc <电脑用户>@<电脑地址>:D:/Workspace/Muse/git-mirror/MuseBridge.git`
3. 电脑工作区仓库把裸仓库加为 remote，平时 `git pull pc main` 拉 Muse 的提交，
   自己改的提交 `git push pc main`，钩子自动镜像 GitHub。

## 日常流程

- Muse：改代码 → 本地提交 → `scripts/git-sync/vm-push.sh`（推 pc remote
  的分支 **和全部 tag**，带超时；推完 `ls-remote` 回读比对分支+每个
  tag，不一致非零退出、不许报已同步。`--dry-run` 只演练不真推）。
  只推这一条腿。2026-12-14 根因：旧脚本只推分支不推 tag、且不回读，
  裸仓库一度停在 v0.6.1、本地领先 14 个提交、tag 到 v0.6.3 没人发现。
- 电脑：post-receive 钩子只写待推标记并启动 worker 计划任务（交互会话，
  `conhost --headless` 无头运行，不弹终端窗口）：脱敏扫描 → 推 GitHub
  main+tag → `ls-remote` 回读比对一致才清待推标记、写已镜像状态；
  回读不一致按推送失败排队重试，不报成功。
  有新版本才跑（钩子触发 + 登录时补查一次），没有周期轮询；推送失败
  才由 worker 自己安排 5 分钟后重试，直到成功；脱敏拦截不重试，
  修好再推新版本时重新触发。
- 小文：手机/网页看 GitHub 提交记录；电脑上 pull 后编译验收。

## 规矩

- 编译产物、大文件、密钥不进 git（.gitignore 挡）；exe 在电脑本地编。
- 不强推（no force-push）；冲突在电脑工作区解决后正常提交。
- 脱敏扫描命中 = 停下查，不许加白名单绕过；真误报改扫描规则并记一笔。
- 同步的是已提交状态；没提交的半成品不同步（逼每步做完就提交）。

## 状态

2026-12-09 已部署：电脑裸仓库 `<授权根目录>\git-mirror\MuseBridge.git`（或 `MB_GIT_MIRROR` 指定）
（家目录 junction `git-mirror` 供 SSH 相对路径）、post-receive 钩子、脱敏扫描、
失败排队重试（无周期轮询）、电脑工作副本 `MuseBridge-repo`。
云电脑已真推 main + v0.3.0 tag 到电脑裸仓库。
只差电脑首次登录 GitHub 一次（凭据管理器弹窗点登录），之后镜像全自动。

## 本地提交门（lefthook）

每个 clone 装一次，一条命令（版本锁死，不用 `@latest`，各机器同一道门）：

- 云端/Linux：`bash scripts/install-lefthook.sh`
- Windows：`powershell -ExecutionPolicy Bypass -File scripts\install-lefthook.ps1`

需要 Go（lefthook v2.3.2 要求 go≥1.27.4，旧 Go 会自动切工具链下载）。
脚本装好后回读确认 `.git/hooks/pre-commit` 真存在，装不上会明确报错、
不假报成功。注意 Muse 云端 VM 的系统 git 配置把 `core.hooksPath`
强制设为 `/dev/null`（沙箱禁用仓库钩子，本地改配置也被剥掉），云端
clone 里 lefthook 装不上是预期行为、脚本会说清原因，云端靠 CI 把关；
电脑上的 clone 正常安装。没装 lefthook 的 clone 只是没有本地
pre-commit 快检查，CI 照常把关，其余功能不降级。
单次紧急绕过：`LEFTHOOK=0 git commit`。
