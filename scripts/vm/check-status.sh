#!/usr/bin/env bash
# MuseBridge 连接状态探测（只读）
#
# 只做只读探测：不改 PC 配置、不改白名单、不启停任何服务。
# 失败只标红，不重试风暴。动态状态页每 5 分钟跑一次本脚本。
#
# 用法：
#   bash scripts/vm/check-status.sh
#   bash scripts/vm/check-status.sh --json   # 输出一行 JSON（给状态页用）
#
# 依赖（按需）：
#   client/1mcp-client.py  —— 1MCP list-tools（期望 77 个工具）
#   client/tailscale-api.py —— 尾网设备数（期望 2 台）与每台 authorized=true
#   client/pc-ssh.sh        —— SSH 只读探测（whoami / hostname / 计划任务 / 端口 / 日志）
# 注意：仓库里的 client/* 是脱敏骨架，endpoint / 用户名 / IP 都是占位符，
# 直接跑会报红——先把占位符换成真实值再跑。
# 自测时可用环境变量指向真实客户端（只读，不改仓库文件）：
#   MCP_CLIENT=~/workspace/custom-connectors/custom.1mcp-lab/bin/client.py \
#   PC_SSH=~/workspace/ssh-setup/pc-ssh.sh \
#   TAILSCALE_CLIENT=~/workspace/custom-connectors/custom.tailscale/bin/tailscale_api.py \
#   bash scripts/vm/check-status.sh
#
# 探测项（7 项，与 README §5 / docs/visualization/status-page.md 的状态页一致，
# 第 6 步补齐：之前脚本只探 4 项，watchdog / muselink / pc 三项是文案先行）：
#   1mcp / tailscale / ssh / tasks / watchdog / muselink / pc
# tailscale 不只数设备数：逐台验 authorized=true 才判绿（第 6 步改，之前只认数）。
# watchdog 读 watchdog.log 最近一条 + 当天拉起条数；muselink 验任务与目录均已清理；
# pc 由 ssh 结果推导（SSH 通 = 开机；睡了则 SSH 不通）。
#
# 占位符：<TAILNET_HOST> 是尾网主机名，<PC_TAILNET_IP> 是 PC 的尾网 IP。
set -u

MCP_CLIENT="${MCP_CLIENT:-client/1mcp-client.py}"
TAILSCALE_CLIENT="${TAILSCALE_CLIENT:-client/tailscale-api.py}"
PC_SSH="${PC_SSH:-client/pc-ssh.sh}"

JSON=0
[ "${1:-}" = "--json" ] && JSON=1

# 每项一个状态灯：ok=绿，fail=红，skip=灰（没配依赖或没跑）
declare -A S
declare -A D

probe_1mcp() {
  local out n
  if [ -f "$MCP_CLIENT" ]; then
    out=$(python3 "$MCP_CLIENT" list-tools 2>/dev/null) || { S[1mcp]=fail; D[1mcp]="list-tools 调用失败"; return; }
    n=$(printf '%s' "$out" | python3 -c "import json,sys; print(len(json.load(sys.stdin).get('result',{}).get('tools',[])))" 2>/dev/null || echo "?")
    if [ "$n" = "77" ]; then S[1mcp]=ok; D[1mcp]="list-tools 返回 77 个工具"; else S[1mcp]=fail; D[1mcp]="list-tools 返回 $n 个工具（期望 77）"; fi
  else
    S[1mcp]=skip; D[1mcp]="MCP 客户端不在 $MCP_CLIENT"
  fi
}

probe_tailscale() {
  local out verdict
  if [ -f "$TAILSCALE_CLIENT" ]; then
    out=$(python3 "$TAILSCALE_CLIENT" list-devices 2>/dev/null) || { S[tailscale]=fail; D[tailscale]="list-devices 调用失败"; return; }
    # 不只数设备数：2 台且逐台 authorized=true 才判绿。
    verdict=$(printf '%s' "$out" | python3 -c "
import json,sys
d=json.load(sys.stdin)
devs=d.get('devices',[])
print('ok' if d.get('count')==2 and len(devs)==2 and all(x.get('authorized') for x in devs) else 'fail')
" 2>/dev/null || echo "?")
    if [ "$verdict" = "ok" ]; then S[tailscale]=ok; D[tailscale]="尾网 2 台设备，均已授权"; else S[tailscale]=fail; D[tailscale]="尾网设备数或授权状态异常（期望 2 台且均已授权）"; fi
  else
    S[tailscale]=skip; D[tailscale]="Tailscale 客户端不在 $TAILSCALE_CLIENT"
  fi
}

probe_ssh() {
  local out
  if [ -x "$PC_SSH" ] || [ -f "$PC_SSH" ]; then
    out=$(bash "$PC_SSH" "hostname; whoami" 2>/dev/null) || { S[ssh]=fail; D[ssh]="SSH 连不上"; S[pc]=fail; D[pc]="PC 状态未知（SSH 不通，可能是睡了）"; return; }
    if [ -n "$out" ]; then S[ssh]=ok; D[ssh]="SSH 能连上，hostname/whoami 有回包"; S[pc]=ok; D[pc]="开机（SSH 有回包；睡了则 SSH 不通）"; else S[ssh]=fail; D[ssh]="SSH 回包为空"; S[pc]=fail; D[pc]="PC 状态未知（SSH 回包为空）"; fi
  else
    S[ssh]=skip; D[ssh]="pc-ssh.sh 不在 $PC_SSH"
    S[pc]=skip; D[pc]="pc-ssh.sh 不在 $PC_SSH"
  fi
}


probe_tasks() {
  if [ -f "$PC_SSH" ]; then
    local out
    out=$(bash "$PC_SSH" "Get-ScheduledTask 1MCP-Lab,1MCP-Watchdog | Select-Object TaskName,State | Format-Table -AutoSize | Out-String" 2>/dev/null) || { S[tasks]=fail; D[tasks]="Get-ScheduledTask 调用失败"; return; }
    # 两个任务都要 Ready：只 grep 一个 "Ready" 会漏掉另一个没 Ready 的情况。
    if [ "$(printf '%s' "$out" | grep -c "Ready")" -ge 2 ]; then S[tasks]=ok; D[tasks]="1MCP-Lab / 1MCP-Watchdog 均 Ready"; else S[tasks]=fail; D[tasks]="计划任务状态异常，见输出"; fi
  else
    S[tasks]=skip; D[tasks]="pc-ssh.sh 不在 $PC_SSH"
  fi
}

probe_watchdog() {
  if [ -f "$PC_SSH" ]; then
    local out last n
    # 输出 "最近一条|当天拉起条数"：当天条数按日志行首日期等于今天计。
    out=$(bash "$PC_SSH" "\$log='D:\Workspace\Muse\1mcp-lab\watchdog.log'; \$today=(Get-Date).ToString('yyyy-MM-dd'); \$lines=@(Get-Content \$log -ErrorAction SilentlyContinue); \$n=@(\$lines | Where-Object { \$_.StartsWith(\$today) }).Count; \$last=if (\$lines.Count) { \$lines[-1] } else { '' }; Write-Output (\$last + '|' + \$n)" 2>/dev/null) || { S[watchdog]=fail; D[watchdog]="watchdog.log 读不到"; return; }
    out="${out//$'\r'/}"  # PowerShell 回包带 CRLF，先去掉回车再拆
    last="${out%%|*}"; n="${out##*|}"
    if [ -n "$last" ]; then S[watchdog]=ok; D[watchdog]="最近一条 $last；当天拉起 $n 条（死因未查）"; else S[watchdog]=fail; D[watchdog]="watchdog.log 为空"; fi
  else
    S[watchdog]=skip; D[watchdog]="pc-ssh.sh 不在 $PC_SSH"
  fi
}

probe_muselink() {
  if [ -f "$PC_SSH" ]; then
    local out
    out=$(bash "$PC_SSH" "if ((Test-Path 'D:\Workspace\Muse\MuseLink') -or (Test-Path 'D:\Workspace\Muse\MuseLink-test') -or (Get-ScheduledTask MuseLink-Test -ErrorAction SilentlyContinue)) { Write-Output 'present' } else { Write-Output 'cleaned' }" 2>/dev/null) || { S[muselink]=fail; D[muselink]="MuseLink 清理状态查不到"; return; }
    out="$(printf '%s' "$out" | tr -d '\r' | tr -d '[:space:]')"  # 回包带 CRLF，去干净再比对
    if [ "$out" = "cleaned" ]; then S[muselink]=ok; D[muselink]="已清理（2026-12-07 21:47），任务与目录均无"; else S[muselink]=fail; D[muselink]="MuseLink 残留还在（任务或目录未清干净）"; fi
  else
    S[muselink]=skip; D[muselink]="pc-ssh.sh 不在 $PC_SSH"
  fi
}

probe_1mcp
probe_tailscale
probe_ssh
probe_tasks
probe_watchdog
probe_muselink

NOW=$(date -u +"%Y-%m-%dT%H:%M:%SZ")

if [ "$JSON" = 1 ]; then
  printf '{"checked_at":"%s","mode":"read-only","1mcp":"%s","tailscale":"%s","ssh":"%s","tasks":"%s","watchdog":"%s","muselink":"%s","pc":"%s"}\n' \
    "$NOW" "${S[1mcp]:-skip}" "${S[tailscale]:-skip}" "${S[ssh]:-skip}" "${S[tasks]:-skip}" "${S[watchdog]:-skip}" "${S[muselink]:-skip}" "${S[pc]:-skip}"
  exit 0
fi

echo "MuseBridge 连接状态（只读探测，$NOW）"
echo "----------------------------------------"
for k in 1mcp tailscale ssh tasks watchdog muselink pc; do
  case "${S[$k]:-skip}" in
    ok)   lamp="● 绿" ;;
    fail) lamp="● 红" ;;
    *)    lamp="○ 灰" ;;
  esac
  printf '%-10s %s  %s\n' "$k" "$lamp" "${D[$k]:-未探测}"
done
echo "----------------------------------------"
echo "检查方式：只读。失败只标红，不重试。"
