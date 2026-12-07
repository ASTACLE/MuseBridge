# Tailscale 组网手册

## 前置条件

- 一个 Tailscale 账号（尾网所有者 `<TAILNET_OWNER>`）。
- PC（Windows）与 Muse VM 都要进同一个尾网。

## 入网

- PC：装标准 Tailscale 客户端，登录后进尾网。
- Muse VM：用 Muse 内置 Tailscale 连接器接入，VM 经运行时代理（端口 3130）访问尾网。
- 尾网成员（2026-12-07 实测）：2 台，均已授权——PC（Windows，`<PC_HOSTNAME>` /
  `<TAILNET_HOST>`，客户端 1.106.3）与 Muse VM（`muse`）。
  尾网设置：新设备不用手动批（`devicesApprovalOn=false`），密钥有效期 180 天。

## Serve / Funnel 分工（别弄混）

- **Serve（仅尾网）**：`https://<TAILNET_HOST>:9443` → `127.0.0.1:3050`，
  是 **1MCP** 的入口。8443 曾有个残留监听，已废弃不用。
- **Funnel（公网）**：`https://<TAILNET_HOST>`（即 `:443`）→ `127.0.0.1:18791`，
  是独立项目 muse-hub 的入口，不属于 MuseBridge，别动。

配置说明模板见 `config/tailscale-serve.example`。

## 验证（只读）

```bash
python3 client/tailscale-api.py list-devices   # 期望 2 台，均已授权
bash client/pc-ssh.sh "tailscale serve status" # Serve :9443 → 3050；Funnel :443 → 18791
bash client/pc-ssh.sh "tailscale status"
```

## 注意

- PC 睡眠会断掉所有远程通道；Wake-on-LAN 未配，睡了只能等小文手动唤醒。
- PC 偶发断联（非睡眠，怀疑与 FlClash TUN 有关，未证实），小文 2026-12-03 说先不用管，除非他再提。
