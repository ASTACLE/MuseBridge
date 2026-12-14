# install-launch-task.ps1: create (or migrate) the MuseBridge-Launch
# scheduled task ONCE, pointing at the stable-path launcher.
#
#   scripts\install-launch-task.ps1 [-DeployRoot <dir>] [-StartNow]
#
# Root cause this fixes: the task action used to point at a
# versioned release dir (release\MuseBridge-<version>\musebridge.exe),
# so every deploy had to repoint the task (Set-ScheduledTask).
# When the task was admin-owned, a normal-user deploy was denied
# and either revived the old release or had to bypass the task.
# Now the action is fixed forever:
#
#   <DeployRoot>\release\musebridge-launch.exe -pointer <DeployRoot>\current.json
#
# The launcher (cmd/stable-launcher, windowsgui build) reads the
# current.json pointer deploy.ps1 flips after each healthy deploy
# and starts that version, falling back to the previous version
# if it fails to start. Deploys never touch the task again; this
# script is only re-run to migrate an old task or move the deploy
# root. Migrating an admin-owned task needs one elevated run of
# this script; after that, deploys stay normal-user.
#
# No black window: the action executes the windowsgui launcher
# directly. Never make cmd.exe/powershell.exe a task action (in
# the interactive session Windows allocates a visible console
# before -WindowStyle Hidden can apply — the recurring black
# window, 2026-12-14). Script-style tasks use conhost --headless
# instead (see deploy.ps1 detached mode, git-sync mirror).
#
# Paths are parameters, nothing machine-specific is hardcoded:
#   scripts\install-launch-task.ps1 -DeployRoot D:\Apps\MuseBridge
[CmdletBinding(SupportsShouldProcess)]
param(
    # Deploy root holding current.json and release\. Default:
    # the parent of this script's folder (the repo checkout).
    [string]$DeployRoot = "",
    [string]$TaskName = "MuseBridge-Launch",
    # Stable launcher exe. Default:
    # <DeployRoot>\release\musebridge-launch.exe (deploy.ps1 keeps
    # this copy current; build.ps1 builds it at the repo root).
    [string]$LauncherPath = "",
    # Pointer file the launcher reads. Default:
    # <DeployRoot>\current.json
    [string]$PointerPath = "",
    # Extra root(s) pointer dirs may live under (comma-separated),
    # passed to the launcher as -allow-root. Required when
    # deploy.ps1 -ReleaseDir lives outside -DeployRoot: without
    # it the launcher rejects the pointer dir at logon and falls
    # back to the previous version.
    [string]$AllowRoot = "",
    # User the task runs as (interactive session, so the window
    # and tray appear). Default: the current user.
    [string]$User = "",
    # Start the task once right after registering it.
    [switch]$StartNow
)

$ErrorActionPreference = "Stop"

if (-not $DeployRoot) { $DeployRoot = Split-Path -Parent $PSScriptRoot }
$DeployRoot = [IO.Path]::GetFullPath($DeployRoot)
if (-not $LauncherPath) {
    $LauncherPath = Join-Path $DeployRoot "release\musebridge-launch.exe"
}
$LauncherPath = [IO.Path]::GetFullPath($LauncherPath)
if (-not $PointerPath) {
    $PointerPath = Join-Path $DeployRoot "current.json"
}
$PointerPath = [IO.Path]::GetFullPath($PointerPath)
if (-not $User) {
    $User = [Security.Principal.WindowsIdentity]::GetCurrent().Name
}

if (-not (Test-Path $LauncherPath)) {
    throw "stable launcher not found: $LauncherPath (run scripts\deploy.ps1 once, or scripts\build.ps1 and copy musebridge-launch.exe there)"
}
if (-not (Test-Path $PointerPath)) {
    Write-Warning "pointer not found yet: $PointerPath (the task will work after the first scripts\deploy.ps1 flips it; until then the launcher logs and exits)"
}

$taskArgument = "-pointer `"$PointerPath`""
if ($AllowRoot) { $taskArgument += " -allow-root `"$AllowRoot`"" }
$action = New-ScheduledTaskAction -Execute $LauncherPath `
    -Argument $taskArgument `
    -WorkingDirectory (Split-Path -Parent $LauncherPath)
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $User
$principal = New-ScheduledTaskPrincipal -UserId $User `
    -LogonType Interactive -RunLevel Limited
# The launcher exits seconds after starting the app (the app
# stays detached), so the time limit only bounds a hung launcher.
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable `
    -MultipleInstances IgnoreNew `
    -ExecutionTimeLimit (New-TimeSpan -Minutes 5) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries

$existing = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
if ($existing) {
    Write-Host "existing task action: $($existing.Actions[0].Execute) $($existing.Actions[0].Arguments)"
}
Write-Host "new task action:      $LauncherPath $taskArgument"

if ($PSCmdlet.ShouldProcess($TaskName, "Register scheduled task")) {
    try {
        Register-ScheduledTask -TaskName $TaskName -Action $action `
            -Trigger $trigger -Principal $principal -Settings $settings `
            -Description "Start MuseBridge via the stable launcher (reads current.json; deploys never repoint this task)" `
            -Force | Out-Null
    } catch {
        throw "registering $TaskName failed ($($_.Exception.Message)); if the existing task is admin-owned, run this script once from an elevated PowerShell — deploys never need elevation after that"
    }
    $task = Get-ScheduledTask -TaskName $TaskName
    Write-Host "task $TaskName now runs: $($task.Actions[0].Execute) $($task.Actions[0].Arguments)"
    if ($StartNow) {
        Start-ScheduledTask -TaskName $TaskName
        Write-Host "started $TaskName (launcher log: $(Join-Path $DeployRoot 'launcher.log'))"
    }
}
