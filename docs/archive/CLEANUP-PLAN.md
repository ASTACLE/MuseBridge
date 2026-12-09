# 项目目录清理清单（待小文批准，2026-12-09）

原则：`v03/` 是唯一源码仓库（git 唯一事实源）。本清单只列建议，
**没有小文点头，不删、不移任何东西**。批准后归档统一进
`~/workspace/projects/muse-pc-bridge/archive/`（保留原名），
删除项先移回收站式归档一个月再真删。

盘点对象：`~/workspace/projects/muse-pc-bridge/`（VM 侧）。
你电脑 D 盘的旧目录不在本清单内，部署验收时另列。

## 保留

| 路径 | 大小 | 理由 |
|---|---|---|
| `v03/` | 273M（含 node_modules） | 唯一源码仓库，现行版 |
| `PROJECT-RECORD.md` | 76K | 项目全程记录，接续上下文靠它；建议日后并入 v03/docs |
| `logo/` | 3.5M | logo 母版与参考图，v03/assets 是成品；母版只此一份 |
| `WINDOWS-VERSION-FINISH-LINE.md` | 3K | 已搁置的方案，留作决策记录；可并入 v03/docs |

## 归档（移进 archive/，不删）

| 路径 | 大小 | 理由 |
|---|---|---|
| `MuseBridge/` | 328K | 旧版（v0.2.0 时代）源码，GitHub 上有对应版本，本地留一份归档 |
| `step2-work/` ~ `step6-work/` | 合计约 10.6M | 每步的工作区与 v03-backup 快照；git 历史已覆盖，归档备查 |
| `.backup-step6/` | — | 第 6 步备份，同上 |
| `9.1-backup/`、`9.2-backup/` | 52K | 界面改版前备份 |
| `server-backup-9.4-before-local.tar.gz` | 23K | 旧服务端备份包 |
| `ARCHITECTURE.md`、`INVENTORY.md`、`STRUCTURE.md` | 合计 87K | 旧版架构文档，已被 v03/docs 取代，归档备查 |
| `musebridge-redesign-design.md`、`muselink-swap-design.md` | 合计 107K | 历史设计稿，决策记录价值，归档 |
| `transfer-to-pc.py` | 7K | 旧分片传输脚本，git 同步链建成后淘汰；先归档 |

## 删除候选（批准后先归档一个月）

| 路径 | 大小 | 理由 |
|---|---|---|
| `9.1-screenshots/`、`9.1b-screenshots/`、`9.2-screenshots/`、`9.4-screenshots/` | 合计约 2.8M | 界面核验截图，结论已记进项目记录，图本身无长期价值 |
| `.push-state-musebridge.json` | 866B | 旧 API 按文件推送的状态文件，git 同步链替代后无用 |

## v03 仓库内已处理（本次）

- `web/package-lock.json`：项目用 pnpm（`pnpm-lock.yaml` 已入库），
  这是误生成的 npm 锁文件。已加进 `.gitignore`，文件本身未删。
- `.gitignore` 补：`web/package-lock.json`、任务存档点临时文件、
  同步链队列状态文件。
- 仓库内无已入库的 exe/log/bmp/dist/node_modules（已核查）。

## 执行记录（2026-12-09 小文授权全权处理）

已执行：归档项全部移入 ../archive/，删除候选移入 ../archive/delete-candidates/（保留一个月再真删）。项目目录现只剩 v03/、archive/、logo/、PROJECT-RECORD.md、WINDOWS-VERSION-FINISH-LINE.md。
