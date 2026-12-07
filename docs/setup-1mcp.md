# 1MCP 安装与启动手册

## 前置条件

- Windows PC，已装 Tailscale 并进了尾网（见 `docs/setup-tailscale.md`）。
- PC 上已装 Node、Python 3.13（uvx）、git。
- 工作目录：`D:\Workspace\Muse`。

## 安装

1. 在 PC 上建目录 `D:\Workspace\Muse\1mcp-lab`，装 `@1mcp/agent` 0.40.3
   （PC 上实际装法，2026-12-07 第 6 步核对过 `D:\Workspace\Muse\1mcp-lab\package.json`）：
   ```powershell
   cd D:\Workspace\Muse\1mcp-lab
   npm install @1mcp/agent@0.40.3 @modelcontextprotocol/server-filesystem@2.4.1 @upstash/context7-mcp@4.9.2 @wonderwhy-er/desktop-commander@0.3.4
   ```
   装在哪：就在 PC 的 `D:\Workspace\Muse\1mcp-lab` 里（`npm install`，不是全局装，
   不是 `npx` 临时跑）。serena / git / win 三个后端不走 npm，走 `uvx --python 3.13`
   （PC 上要有 Python 3.13 与 uv；`uvx` 在 PATH 里就能用）。
2. 配 PC `%APPDATA%\1mcp\mcp.json`：模板见 `config/mcp.json.example`，
   六后端 files / dc / serena / ctx7 / git / win，作用域只限 `D:\Workspace\Muse`
   （git 只限 `D:\Workspace\Muse\playground` 仓库）。
   真实文件不要提交进仓库。模板里的 `<PATH>` 填 `D:\Workspace\Muse\1mcp-lab`
   （即 files / dc / ctx7 的 `node_modules\...\dist\index.js` 所在的目录）；
   serena / git / win 的 `command` 写 `uvx` 就行（PC 真实文件里是 uvx.exe 的绝对路径，
   模板里不写那条带用户名的路径，改用 PATH 里的 `uvx`）。
   模板第 6 步已按 PC 真实 `%APPDATA%\1mcp\mcp.json` 逐项核对过：
   每个后端都有 `"type": "stdio"` 和 tags，serena 的 args 是
   `uvx --python 3.13 --from git+https://github.com/oraios/serena serena start-mcp-server --context desktop-app`。
   注意：旧模板顶上的 `_how_to_use` 是非标准键，已删掉——用法写在这份手册里，不写进配置文件。
3. 已知坑：绑非 loopback 主机（尾网 IP / `0.0.0.0`）起不来，
   即使加 `--allow-unauthenticated-network`；`--enable-auth` + http external-url 也失败；
   auth + https external-url + loopback 才行；Host 头校验要求 `--external-url` 写尾网名。

## 启动

- 手动起（前台测试用）：
  ```powershell
  1mcp serve --host 127.0.0.1 --port 3050 --external-url https://<TAILNET_HOST>
  ```
- 正式启动走计划任务 `1MCP-Lab`：登录时触发，静默起
  `wscript start-1mcp-hidden.vbs` → `powershell start-1mcp.ps1` → `1mcp serve`，
  日志 `D:\Workspace\Muse\1mcp-lab\serve-task.log`。
  脚本见 `scripts/pc/start-1mcp.ps1` 与 `scripts/pc/start-1mcp-hidden.vbs`。
  静默起是为了让 Snapshot 能在交互会话里工作。
- 看门狗：计划任务 `1MCP-Watchdog`，每 2 分钟跑 `scripts/pc/watchdog-1mcp.ps1`：
  3050 没监听就记 `watchdog.log` 并 `Start-ScheduledTask 1MCP-Lab`；
  以 SYSTEM（session 0）跑，不弹窗口。

## 验证

```bash
# VM 侧，期望 77 个工具。仓库里的 client/1mcp-client.py 是脱敏骨架
# （endpoint 是占位符，直接跑会失败），先用环境变量指向真实客户端：
MCP_CLIENT=<真实客户端路径> python3 "$MCP_CLIENT" list-tools
```

验不过先看 `docs/troubleshooting.md` 的兜底链：先经 SSH 唤醒
`Start-ScheduledTask 1MCP-Lab`，再不通直接用 SSH 干活并告诉用户 1MCP 掉了。
