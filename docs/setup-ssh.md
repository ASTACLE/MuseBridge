# SSH 备用通道手册

## 定位

备用门。装东西、修 1MCP、查计划任务 / 端口 / 日志都走它；
日常文件读写优先走 1MCP（一次实测中更快，仅供参考：2026-12-06 测到 1MCP 冷调用约 4.5 秒、
SSH `whoami` 约 9.0 秒，是不同操作对比，不是同操作计时）。

## 配置

- 入口脚本：`client/pc-ssh.sh`，用法：
  ```bash
  bash client/pc-ssh.sh "<PowerShell 命令>"   # 无参数 = 交互 shell
  ```
- 登录：以 `<WINDOWS_USER>@<PC_TAILNET_IP>` 登录。
- 认证：密钥-only（`~/.ssh/id_ed25519`，`IdentitiesOnly=yes`，`BatchMode=yes`，
  `StrictHostKeyChecking=accept-new`）；密码登录已禁。
- 传输：经运行时 Tailscale 代理——`client/proxy-connect.py` 对目标做
  `CONNECT <host>:22`，代理端口 3130；`HTTPS_PROXY` 从环境变量读，
  不在命令行放凭据。
- 配置模板见 `config/ssh-config.example`；真实文件不要提交进仓库。
- 仓库里的 `pc-ssh.sh` 引用的代理脚本路径是 VM 上的原始路径
  `~/workspace/ssh-setup/proxy-connect.py`；在仓库外单独用时，
  把 `proxy-connect.py` 放在 `pc-ssh.sh` 旁边并相应改 `ProxyCommand`。

## 验证（只读）

```bash
bash client/pc-ssh.sh "hostname; whoami"
bash client/pc-ssh.sh "Get-ScheduledTask 1MCP-Lab,1MCP-Watchdog | Select-Object TaskName,State"
```

## 注意

- SSH 会话没有交互桌面：有界面程序会立刻闪退（实测 exitCode 3221225477 / `0xC0000005`，
  无头则正常）。桌面可见的窗口必须走 `dc_1mcp_start_process` 起。
- 火狐崩溃后配置里会残留 `parent.lock` 与 `.startup-incomplete`，
  确认无 `firefox.exe` 在跑后可直接删掉再起。
