# MuseBridge 接入说明

把一个 Muse 账号接入用户电脑上的 MuseBridge，用仓库里的脚本
`scripts/connect.py` 一次性完成。用户粘贴的接入提示词里会带邀请码
和 MuseBridge 地址。

## 怎么跑

把脚本下载到云电脑上运行（名字默认 Muse）：

```bash
curl -fsSL https://raw.githubusercontent.com/ASTACLE/MuseBridge/main/scripts/connect.py -o /tmp/connect.py
python3 /tmp/connect.py --code <邀请码> --gateway <MuseBridge地址> --name Muse
```

在后台运行并盯着输出：脚本打印尾网授权链接时，把原始地址单独
一行发到聊天里给用户点，然后继续等脚本跑完，不要结束回合。

## 脚本做什么

1. 查尾网状态；未入网则发起入网，打印授权链接，在进程内轮询
   等用户点完批准（卡在 retrying 出不了链接时先退旧登记再重试）。
2. 入网后向 MuseBridge 敲门，自报名字和头像，等用户在
   MuseBridge 账号页点允许（邀请 30 分钟有效，超时自动重试）。
3. 批准后从仓库拉取公开的 `scripts/connector.py`（网关只返回
   凭证，不返回任何代码），把连接器写到
   `~/workspace/custom-connectors/custom.musebridge/`
   （`bin/config.json` 权限 0600，凭证不打印、不进聊天）。
4. 汇报一次、列一次目录验证，打印「MuseBridge 已接通」。

脚本是单文件 Python 标准库，透明可读，可以先通读再运行。
`--dry-run` 只打印将要做的事。

## 接通之后

干活前先报计划领任务编号，写文件/跑命令带编号，细节见连接器
目录里的 `CONNECTOR.md`。
