# git 同步链（2026-12-09 已打通：电脑已登录 GitHub，自动镜像）

拓扑：**云电脑 Muse →（EasyTier Link 内网 SSH）→ 小文电脑仓库 →（小文自己的凭据）→ GitHub**。
（尾网已移除，不要再走尾网 SSH。）
云端不存 GitHub 凭据；GitHub 那条腿失败不阻塞云电脑↔电脑同步，排队重试。

## 一次性搭建（小文在场时做，约 10 分钟）

1. 电脑上建裸仓库中转站（每个项目一个）：
   `powershell -File scripts\git-sync\pc-setup-mirror.ps1 -Project MuseBridge -GitHubRepo ASTACLE/MuseBridge -Public`
   它做三件事：建 `D:\Workspace\Muse\git-mirror\MuseBridge.git` 裸仓库、
   装 post-receive 钩子（收到推送自动镜像 GitHub）、把 GitHub 设为裸仓库的 remote。
   公开仓库加 `-Public`：镜像前脱敏扫描，命中就拦下并写日志，不往外发；
   还可加 `-RequireApproval`：每次镜像前等小文在电脑上确认（生成待批文件，
   删掉批准文件才放行——机制见脚本注释，默认关）。
2. 云电脑仓库加 remote 指向电脑裸仓库（Link 内网 SSH）：
   `git remote add pc ssh://<电脑用户>@<电脑 Link 地址>/D:/Workspace/Claude/git-mirror/MuseBridge.git`
   （主机名/路径按实际改；第一次连接的批准卡小文点一次。）
3. 电脑工作区仓库把裸仓库加为 remote，平时 `git pull pc main` 拉 Muse 的提交，
   自己改的提交 `git push pc main`，钩子自动镜像 GitHub。

## 日常流程

- Muse：改代码 → 本地提交 → `scripts/git-sync/vm-push.sh`（推 pc remote，
  带超时与失败提示）。只推这一条腿。
- 电脑：post-receive 钩子只写待推标记并启动 worker 计划任务（交互会话，
  `conhost --headless` 无头运行，不弹终端窗口）：脱敏扫描 → 推 GitHub。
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

2026-12-09 已部署：电脑裸仓库 `D:\Workspace\Muse\git-mirror\MuseBridge.git`
（家目录 junction `git-mirror` 供 SSH 相对路径）、post-receive 钩子、脱敏扫描、
失败排队重试（无周期轮询）、电脑工作副本 `MuseBridge-repo`。
云电脑已真推 main + v0.3.0 tag 到电脑裸仓库。
只差电脑首次登录 GitHub 一次（凭据管理器弹窗点登录），之后镜像全自动。
