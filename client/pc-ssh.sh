#!/usr/bin/env bash
# SSH to Xiaowen's Windows PC (<PC_HOSTNAME> / Tailscale device <PC_HOSTNAME>) via the runtime Tailscale proxy.
# Usage: pc-ssh.sh "PowerShell command"   (no args = interactive shell)
exec ssh -i ~/.ssh/id_ed25519 -o IdentitiesOnly=yes \
  -o UserKnownHostsFile=~/.ssh/known_hosts -o StrictHostKeyChecking=accept-new \
  -o ProxyCommand="python3 ~/workspace/ssh-setup/proxy-connect.py %h %p" \
  -o BatchMode=yes -o ConnectTimeout=30 \
  <WINDOWS_USER>@<PC_TAILNET_IP> "$@"
