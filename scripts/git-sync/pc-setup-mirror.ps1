# pc-setup-mirror.ps1 — one-time setup on Xiaowen's PC (run with
# Xiaowen present). Creates the bare mirror repo, points its
# "github" remote at GitHub (Xiaowen's own git credentials push),
# and installs the post-receive hook that mirrors after every
# push from the cloud Muse or from Xiaowen's worktree.
# Usage:
#   powershell -File pc-setup-mirror.ps1 -Project MuseBridge `
#     -GitHubRepo ASTACLE/MuseBridge -Public
param(
  [Parameter(Mandatory = $true)][string]$Project,
  [Parameter(Mandatory = $true)][string]$GitHubRepo,
  [string]$MirrorRoot = "D:\Workspace\Muse\git-mirror",
  [switch]$Public
)
$ErrorActionPreference = "Stop"
$bare = Join-Path $MirrorRoot "$Project.git"
New-Item -ItemType Directory -Force $MirrorRoot | Out-Null
if (-not (Test-Path (Join-Path $bare "HEAD"))) {
  git init --bare $bare
}
$githubUrl = "https://github.com/$GitHubRepo.git"
$remotes = git -C $bare remote
if ($remotes -contains "github") {
  git -C $bare remote set-url github $githubUrl
} else {
  git -C $bare remote add github $githubUrl
}
$publicFlag = if ($Public) { " -Public" } else { "" }
$hook = @"
#!/bin/sh
# MuseBridge git-sync: mirror to GitHub after every push.
powershell -NoProfile -ExecutionPolicy Bypass -File "$PSScriptRoot\pc-mirror.ps1" -BareRepo "$bare"$publicFlag
"@
$hookPath = Join-Path $bare "hooks\post-receive"
Set-Content -Path $hookPath -Value $hook -Encoding ascii
Write-Host "mirror ready: $bare -> $githubUrl"
Write-Host "cloud side: git remote add pc ssh://<windows-user>@<tailnet-name>/$($bare -replace '\\','/')"
Write-Host "worktree side: git remote add pc $bare ; git pull pc main"
