# MuseMesh 节点工具 — 使用说明

设计定版见 `docs/cloud-agent-design.md`；社区查证见
`docs/musemesh-research.md`。本文只说这个工具怎么装、怎么跑、
不用时降级成什么样。

## 为什么需要

每个 Muse 的云端电脑装一个节点工具（单文件 `musemesh`），它在
云端当 MuseBridge 的眼线并组网成矩阵：内嵌/托管 EasyTier
no-tun 进 Link、哨兵盯项目真改动、心跳与叙事汇报、持有节点
身份（Muse 本人不碰密钥）。没有它，MB 看不见云端本地改码/
测试/思考，只能按静默猜，误报黄条；新账号接入也要人肉组网。

## 怎么启动

构建（仓库内，Go 1.27+）：

```sh
go build -o musemesh ./cmd/musemesh
```

配置 `~/.musemesh/config.json`（全部参数化，不写死本机信息；
`MUSEMESH_HOME` 或 `--home` 可改状态目录）：

```json
{
  "node_name": "给这个节点起的名字",
  "device": "cloud",
  "mb_url": "http://127.0.0.1:18080",
  "listen": "127.0.0.1:18081",
  "watch_dir": "/path/to/project",
  "network": {
    "enabled": true,
    "core_path": "/path/to/easytier-core",
    "network_name": "Link",
    "virtual_ip": "10.0.0.21/24",
    "peers": ["tcp://初始节点:443"],
    "mb_virtual_ip": "10.0.0.1",
    "mb_port": 18080,
    "forward_port": 18080
  }
}
```

接入三步（密钥不进聊天、不进命令行参数）：

```sh
echo <MB 邀请码> | musemesh knock  # 敲门（邀请码走 stdin），等用户在 MB 点批准
musemesh set-key                    # 从 stdin 读接入密钥（第2行可选 Link 密码），加密落盘
musemesh run                        # 常驻：组网+哨兵+心跳+本地 API
musemesh status                     # 查节点/MB 可达/组网状态（分开如实报）
```

本地 API（仅回环，Muse 进程用）：`GET /status`、
`POST /report`（转发汇报到 MB）、`POST /watch {dir,task_id}`、
`POST /knock {code}`。

身份存储：`identity.enc`（AES-256-GCM）+ `identity.key`（0600
随机密钥文件）。防的是状态文件单独泄露与明文落盘；防不住已
拿到同一 OS 用户的人——真正的吊销开关在 MB 账号页。

自启（云端实测结论，2026-12-13）：Muse 云端 VM 有 guest
systemd 系统服务但无 user bus、无系统 cron，且服务拿不到运行时
代理环境、VM 换机后 /etc 里的 unit 会丢。标准落法两层：
systemd 系统服务管进程存活（Restart 策略）+ Muse 定时任务
兜底恢复（带代理环境重拉）。只靠一层都不够；两层都装不上时
降级为 Muse 每次开工先查 `musemesh status`、没起就拉起，
代价是节点只在 Muse 活动时在线。

## 不用时降级成什么样

- 手动组网：装官方 EasyTier、手动填 Link 密码与虚拟 IP
  （ONBOARDING 手动版）。
- 手动汇报：连接器直连 MB 汇报，`scripts/mb-sentinel.py`
  单独跑哨兵。
- 矩阵能力（文件互传、远程文件夹、跨账号执行、节点总控页
  真数据）全部没有；MB 本体功能不缺。

## 当前状态（2026-12-13 第一期推进中）

已落地：节点骨架、加密身份、敲门对接 MB 现有邀请/批准接口、
本地回环 API（强制回环）、哨兵/心跳/汇报转发、EasyTier
no-tun 托管（密钥走环境变量不进 argv；转发目标是配置值，
「只到 MB」是接入配置约定而非代码常量；故意不提供 socks5，
它会破坏单目标保证）、MB 侧节点注册表
（`POST /api/v1/node/status` + `GET /local/v1/nodes`）。
`onboarded` 只在接入密钥经 MB 鉴权验证通过后才为真，
`key_stored` 单独表示存了密钥。
未落地：文件互传、远程文件夹、跨账号执行、自动更新、
easytier-core 随单文件打包方式（查证中）、全新账号一条命令
部署实测（等用户醒后走安全对话框）。
