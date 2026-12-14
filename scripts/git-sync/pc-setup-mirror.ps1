# pc-setup-mirror.ps1 - one-time setup on Xiaowen's PC.
# Creates the bare mirror repo, points its "github" remote at
# GitHub, installs the enqueue-only post-receive hook, and
# registers the interactive-session mirror worker task.
#
# Why enqueue-only: Git Credential Manager's wincredman store
# does not work in SSH/network logon sessions (official GCM
# docs), and VM pushes arrive over SSH - so the hook only drops
# a queue marker and starts the worker task; pc-mirror-worker.ps1
# runs in the interactive session, reads the marker / reconciles
# state, and pushes main+tags to GitHub with Xiaowen's own
# credentials. Event-driven only: no periodic polling trigger
# (a 5-minute trigger flashed a terminal window every cycle).
# The task runs at logon (catch-up) and when the hook starts
# it; after a transient failure the worker schedules its own
# retry 5 minutes later. The action goes through
# `conhost --headless` so no terminal window ever appears
# (-WindowStyle Hidden still flashes Windows Terminal).
# Registering the root scheduled task needs an admin token;
# the worker itself runs Limited/Interactive and never pops a
# credential window.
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
$scripts = Join-Path $MirrorRoot "scripts"
New-Item -ItemType Directory -Force $MirrorRoot, $scripts | Out-Null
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
git -C $bare symbolic-ref HEAD refs/heads/main
# Install runtime scripts next to the bare repos (standard
# copies live in this repo under scripts/git-sync/).
foreach ($f in @("pc-mirror.ps1", "pc-mirror-worker.ps1", "desensitize-scan.ps1", "pc-setup-mirror.ps1", "post-receive")) {
  $src = Join-Path $PSScriptRoot $f
  $dst = Join-Path $scripts $f
  # Running this script from the mirror scripts dir itself
  # (the deployed copy) must not copy files onto themselves.
  if ([IO.Path]::GetFullPath($src) -ne [IO.Path]::GetFullPath($dst)) {
    Copy-Item $src $dst -Force
  }
}
Copy-Item (Join-Path $PSScriptRoot "post-receive") (Join-Path $bare "hooks\post-receive") -Force
# Register/refresh the worker task (idempotent).
$user = "$env:COMPUTERNAME\$env:USERNAME"
$action = New-ScheduledTaskAction -Execute "conhost.exe" -Argument "--headless powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$scripts\pc-mirror-worker.ps1`""
$tLogon = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -Hidden -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 15) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName "MuseBridge-GitMirror-Retry" -Action $action -Trigger @($tLogon) -Principal $principal -Settings $settings -Description "GitHub mirror worker: syncs git-mirror bare repos (main+tags) from queue markers, interactive session for wincredman credentials; event-driven (hook + logon), retries only after failure" -Force | Out-Null
Write-Host "mirror ready: $bare -> $githubUrl (worker task MuseBridge-GitMirror-Retry, event-driven, headless)"
Write-Host "cloud side: git remote add pc Celiitae@127.0.0.1:$($bare -replace '\\','/') with GIT_SSH_COMMAND -p 2222"
