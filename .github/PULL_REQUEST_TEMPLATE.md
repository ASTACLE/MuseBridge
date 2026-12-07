## 改动说明

<!-- 这次改了什么，一句话说清 -->

## 脱敏自查（合入前必须全部打勾）

- [ ] 无密钥 / 令牌：全文 grep 无 `sk-`、API key、OAuth token、GitHub PAT、Tailscale auth key、SSH 私钥内容
- [ ] 无真实尾网名：全文无真实尾网主机名，只剩占位符 `<TAILNET_HOST>`
- [ ] 无真实内网 IP：全文无真实尾网 IP 与内网 IP，只剩 `<PC_TAILNET_IP>`、`<VM_TAILNET_IP>` 占位符
- [ ] 无邮箱：全文无真实邮箱地址（含 git 提交作者邮箱、截图、日志）
- [ ] 无 PC 用户名：全文无真实 Windows 用户名，只剩 `<WINDOWS_USER>` 占位符
- [ ] 无真实 PC 主机名：全文无真实主机名，只剩 `<PC_HOSTNAME>` 占位符
- [ ] 配置全是模板：`config/` 下只有 `.example` 文件，无真实 `mcp.json`、无真实 SSH config、无真实 Tailscale 配置
- [ ] 日志已脱敏：日志里的主机名 / IP / 用户名已替换或删除
- [ ] 工具表无敏感参数：工具名与分组齐全，但不含真实 token、真实 URL、真实路径外的私人信息

## 版本

- [ ] 版本号在 `package.json` 已更新（如需），`CHANGELOG.md` 已同步记一笔
- [ ] 推前已确认分支和仓库（`git remote -v` + 当前分支）
