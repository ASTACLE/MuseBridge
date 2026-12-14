# deploy.ps1: one-command local deploy of MuseBridge.
#
#   scripts\deploy.ps1
#
# Pipeline (fail-fast; build runs before stopping the old version,
# so a build failure leaves the old version serving):
#   1. preflight  - resolve paths/version, optional proxy
#   2. build      - scripts/build.ps1 (frontend + Go + package);
#                   old version stays up during the slow build
#   3. stop       - stop the running musebridge.exe (only the one
#                   under the deploy dirs)
#   4. deploy     - copy musebridge.exe + musebridge-launcher.exe
#                   to BOTH the v03 root and the release runtime
#                   dir (release/MuseBridge-<version>/)
#   5. verify     - SHA256 of both copies must match the built exe
#   6. restart    - scheduled task MuseBridge-Launch when present,
#                   else start the release-dir exe directly
#   7. health     - poll /api/v1/health until ok=true or timeout
#
# Paths are parameters so the same script works when the repo and
# the running install are different directories:
#   scripts\deploy.ps1 -DeployRoot D:\Workspace\Muse\MuseBridge-v03
#
# Proxy is opt-in, never hardcoded: pass -Proxy or set the
# MUSEBRIDGE_PROXY environment variable, e.g.
#   $env:MUSEBRIDGE_PROXY = "http://127.0.0.1:7890"
#   scripts\deploy.ps1
# With neither set, the inherited HTTP(S)_PROXY (if any) is used
# as-is. Loopback is always added to NO_PROXY so the health check
# never goes through a proxy.
param(
    # Repo checkout containing scripts/build.ps1. Default: the
    # parent of this script's folder.
    [string]$RepoRoot = "",
    # v03 root the exes are deployed to. Default: same as RepoRoot.
    [string]$DeployRoot = "",
    # Release runtime dir. Default:
    # <DeployRoot>\release\MuseBridge-<version from version.txt>
    [string]$ReleaseDir = "",
    # Optional proxy for the build's network calls.
    [string]$Proxy = $env:MUSEBRIDGE_PROXY,
    [string]$HealthUrl = "http://127.0.0.1:18080/api/v1/health",
    [int]$HealthTimeoutSec = 60,
    # Scheduled task that launches the app; empty string forces a
    # direct Start-Process of the release-dir exe.
    [string]$TaskName = "MuseBridge-Launch",
    # Re-deploy the exes already built in RepoRoot (no rebuild).
    [switch]$SkipBuild,
    # Relaunch detached (own process, log file) and return at
    # once. Root fix: when deploy runs as an MB exec job, stopping
    # MB killed the deploy child mid-switch. Detached survives.
    [switch]$Detached,
    [switch]$DetachedChild,
    # Detached child writes its transcript here (no cmd.exe
    # redirection shell: that was the black-window source).
    [string]$LogFile = ""
)

if ($Detached -and -not $DetachedChild) {
    $logDir = Join-Path $env:TEMP "musebridge-deploy"
    New-Item -ItemType Directory -Path $logDir -Force | Out-Null
    $log = Join-Path $logDir ("deploy-" + (Get-Date -Format "yyyyMMdd-HHmmss") + "-$PID.log")
    $deployArgs = @("-NoProfile", "-WindowStyle", "Hidden", "-ExecutionPolicy", "Bypass", "-File", $PSCommandPath, "-DetachedChild", "-LogFile", $log)
    foreach ($kv in $PSBoundParameters.GetEnumerator()) {
        if ($kv.Key -eq "Detached" -or $kv.Key -eq "LogFile") { continue }
        if ($kv.Value -is [switch]) { if ($kv.Value) {  $deployArgs += "-$($kv.Key)" } }
        else {  $deployArgs += "-$($kv.Key)";  $deployArgs += [string]$kv.Value }
    }
    # Launch via one-shot scheduled task: Start-Process children
    # stay in the caller's job object (MB exec sandbox) and get
    # killed when the job ends; WMI create is access-denied under
    # the restricted token. A scheduled task runs in the user
    # session, outside the job.
    # NEVER make cmd.exe/powershell.exe the task action: in the
    # interactive session Windows allocates a visible console
    # before -WindowStyle Hidden can apply (Win11 hands it to
    # Windows Terminal) — that was the recurring black window
    # (2026-12-14 screenshot, title cmd.exe). conhost --headless
    # creates no window at all; same form as the git-mirror task.
    # The child logs via Start-Transcript (-LogFile), so no
    # cmd redirection shell is needed.
    $taskName = "MuseBridge-DeployOnce"
    $argLine = '--headless powershell.exe ' + (($deployArgs | ForEach-Object { if ($_ -match '[\s"]') { '"' + ($_ -replace '"', '\"') + '"' } else { $_ } }) -join ' ')
    $action = New-ScheduledTaskAction -Execute "conhost.exe" -Argument $argLine
    $trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(5)
    Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Force | Out-Null
    Start-ScheduledTask -TaskName $taskName
    Start-Sleep -Seconds 3
    $info = Get-ScheduledTaskInfo -TaskName $taskName
    Write-Host "detached deploy via scheduled task $taskName (last result $($info.LastTaskResult)), log $log"
    return
}

$ErrorActionPreference = "Stop"

if ($DetachedChild -and $LogFile) {
    Start-Transcript -Path $LogFile -Force | Out-Null
}

function Step($msg) { Write-Host "==> $msg" }

function Test-UnderDir($path, $dir) {
    $p = [IO.Path]::GetFullPath($path)
    $d = [IO.Path]::GetFullPath($dir).TrimEnd('\') + '\'
    return $p.StartsWith($d, [StringComparison]::OrdinalIgnoreCase)
}

function Test-SamePath($a, $b) {
    return [IO.Path]::GetFullPath($a) -ieq [IO.Path]::GetFullPath($b)
}

# True when some process holds the file open (copy would fail).
function Test-FileLocked($path) {
    if (-not (Test-Path $path)) { return $false }
    try {
        $fs = [IO.File]::Open($path, 'Open', 'ReadWrite', 'None')
        $fs.Dispose()
        return $false
    } catch {
        return $true
    }
}

# --- 1. preflight -------------------------------------------------
Step "preflight"
if (-not $RepoRoot)   { $RepoRoot = Split-Path -Parent $PSScriptRoot }
if (-not $DeployRoot) { $DeployRoot = $RepoRoot }
$RepoRoot   = [IO.Path]::GetFullPath($RepoRoot)
$DeployRoot = [IO.Path]::GetFullPath($DeployRoot)

$buildScript = Join-Path $RepoRoot "scripts\build.ps1"
if (-not (Test-Path $buildScript)) {
    throw "build script not found: $buildScript (check -RepoRoot)"
}
$versionFile = Join-Path $RepoRoot "version.txt"
if (-not (Test-Path $versionFile)) {
    throw "version.txt not found: $versionFile (check -RepoRoot)"
}
$version = (Get-Content $versionFile -Raw).Trim()
if (-not $ReleaseDir) {
    $ReleaseDir = Join-Path $DeployRoot "release\MuseBridge-$version"
}
$ReleaseDir = [IO.Path]::GetFullPath($ReleaseDir)

if ($Proxy) {
    $env:HTTPS_PROXY = $Proxy
    $env:HTTP_PROXY  = $Proxy
    Write-Host "proxy: $Proxy"
}
# Health check (and any loopback call) must bypass the proxy.
$noProxy = @($env:NO_PROXY -split ',' | Where-Object { $_ })
foreach ($h in @('127.0.0.1', 'localhost')) {
    if ($noProxy -notcontains $h) { $noProxy += $h }
}
$env:NO_PROXY = $noProxy -join ','

$exeNames = @('musebridge.exe', 'musebridge-launcher.exe', 'musebridge-elevated.exe')
Write-Host "version:    $version"
Write-Host "repo root:  $RepoRoot"
Write-Host "deploy to:  $DeployRoot"
Write-Host "release dir: $ReleaseDir"

# --- 2. build FIRST (old version stays up during the slow
# pnpm/go build; stopping first left MB offline for minutes and
# the scheduled task revived the old release mid-build) -------------------------------------------------------
if ($SkipBuild) {
    Step "build skipped (-SkipBuild)"
} else {
    Step "build (scripts/build.ps1)"
    Push-Location $RepoRoot
    try {
        & $buildScript
    } finally {
        Pop-Location
    }
}
foreach ($name in $exeNames) {
    $src = Join-Path $RepoRoot $name
    if (-not (Test-Path $src)) {
        throw "built exe missing: $src"
    }
}

# --- 2.5 stage new release dir + manifest + pointer (atomic) ---
Step "stage release dir (atomic)"
$releaseRoot = Split-Path -Parent $ReleaseDir
New-Item -ItemType Directory -Path $releaseRoot -Force | Out-Null
$staging = Join-Path $releaseRoot ".staging-$version"
if (Test-Path $staging) { Remove-Item $staging -Recurse -Force }
New-Item -ItemType Directory -Path $staging -Force | Out-Null
$manifestFiles = @()
foreach ($name in $exeNames) {
    Copy-Item (Join-Path $RepoRoot $name) (Join-Path $staging $name) -Force
    $h = (Get-FileHash (Join-Path $staging $name) -Algorithm SHA256).Hash.ToLower()
    $srcH = (Get-FileHash (Join-Path $RepoRoot $name) -Algorithm SHA256).Hash.ToLower()
    if ($h -ne $srcH) { throw "staging hash mismatch: $name" }
    $manifestFiles += [ordered]@{ name = $name; sha256 = $h; size = (Get-Item (Join-Path $staging $name)).Length }
}
$manifest = [ordered]@{ version = $version; files = $manifestFiles; issued_at = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() }
$manifest | ConvertTo-Json -Depth 4 | Set-Content (Join-Path $staging "update-manifest.json") -Encoding UTF8
$prevPointer = $null
$pointerFile = Join-Path $DeployRoot "current.json"
if (Test-Path $pointerFile) { try { $prevPointer = Get-Content $pointerFile -Raw | ConvertFrom-Json } catch {} }
$prevExe = $null
if ($prevPointer -and $prevPointer.prev) { $prevExe = Join-Path $prevPointer.prev "musebridge.exe" }
if ((-not $prevExe -or -not (Test-Path $prevExe)) -and $prevPointer -and $prevPointer.dir -and $prevPointer.dir -ne $ReleaseDir) {
    $prevExe = Join-Path $prevPointer.dir "musebridge.exe"
}
if (-not $prevExe -or -not (Test-Path $prevExe)) {
    # First pointer-era deploy: previous version is whatever is
    # running now (its dir survives; new version stages beside it).
    $runningNow = Get-Process musebridge -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($runningNow -and $runningNow.Path -and (Split-Path -Parent $runningNow.Path) -ne $ReleaseDir) {
        $prevExe = $runningNow.Path
    }
}
if ($prevExe -and -not (Test-Path $prevExe)) {
    throw "recorded previous version missing: $prevExe; aborting before touching the running version"
}
$stagedInPlace = $false
if ((Test-Path $ReleaseDir) -and -not (Test-SamePath $ReleaseDir $RepoRoot)) {
    $backup = "$ReleaseDir.prev-" + [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    try { Move-Item $ReleaseDir $backup -ErrorAction Stop; Write-Host "previous release backed up: $backup" }
    catch { Write-Host "release dir in use, deploying over it after stop: $($_.Exception.Message)" }
}
if (-not (Test-Path $ReleaseDir)) {
    Move-Item $staging $ReleaseDir
    $stagedInPlace = $true
}
$pointerTmp = "$pointerFile.tmp"
Write-Host "staged: $ReleaseDir (stagedInPlace=$stagedInPlace); pointer flips after health passes"

# --- 3. stop the running instance ---------------------------------
Step "stop running musebridge"
# A locked launcher means a job is running through it; abort
# before touching anything rather than half-deploying.
foreach ($dir in @($DeployRoot, $ReleaseDir)) {
    $launcher = Join-Path $dir 'musebridge-launcher.exe'
    if (Test-FileLocked $launcher) {
        throw "$launcher is in use (a job is running?); wait for it to finish and re-run"
    }
}
$running = @(Get-Process musebridge -ErrorAction SilentlyContinue)
$toStop = @()
foreach ($proc in $running) {
    $path = $proc.Path
    if (-not $path) {
        throw "musebridge pid $($proc.Id) is running but its path cannot be read (elevated?); close it manually and re-run"
    }
    if ((Test-UnderDir $path $DeployRoot) -or (Test-UnderDir $path $ReleaseDir) -or (Test-UnderDir $path $RepoRoot)) {
        $toStop += $proc
    } else {
        throw "musebridge is running from $path, outside the deploy dirs; close that instance first (it would answer the health check instead of the new build)"
    }
}
if ($toStop.Count -gt 0) {
    Write-Host ("stopping pid " + (($toStop | ForEach-Object { $_.Id }) -join ','))
    $toStop | Stop-Process -Force
    foreach ($proc in $toStop) {
        # Poll fresh process objects; Wait-Process/Get-Process on the
        # cached object can keep reporting a dead pid as alive.
        $deadline = (Get-Date).AddSeconds(30)
        while ((Get-Date) -lt $deadline) {
            if (-not (Get-Process musebridge -ErrorAction SilentlyContinue |
                    Where-Object { $_.Id -eq $proc.Id })) { break }
            Start-Sleep -Milliseconds 500
        }
        if (Get-Process musebridge -ErrorAction SilentlyContinue |
                Where-Object { $_.Id -eq $proc.Id }) {
            throw "musebridge pid $($proc.Id) did not exit within 30s"
        }
    }
    Start-Sleep -Seconds 1
} else {
    Write-Host "no running instance"
}

if (-not $stagedInPlace -and (Test-Path $staging)) {
    New-Item -ItemType Directory -Path $ReleaseDir -Force | Out-Null
    foreach ($name in $exeNames + @("update-manifest.json")) {
        Copy-Item (Join-Path $staging $name) (Join-Path $ReleaseDir $name) -Force
    }
    Remove-Item $staging -Recurse -Force
}

# --- 4. deploy to both places ---------------------------------------
Step "deploy exes to v03 root + release dir"
foreach ($dir in @($DeployRoot, $ReleaseDir)) {
    if (-not (Test-Path $dir)) {
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
    }
    $installerSrc = Join-Path $RepoRoot "bundle-staging\installer"
    if (Test-Path "$installerSrc\node.exe") {
        $installerDst = Join-Path $dir "installer"
        if (-not (Test-SamePath $installerSrc $installerDst)) {
            if (Test-Path $installerDst) { Remove-Item $installerDst -Recurse -Force }
            Copy-Item $installerSrc $installerDst -Recurse -Force
            Write-Host "copied installer: $installerDst"
        }
    }
    foreach ($name in $exeNames) {
        $src = Join-Path $RepoRoot $name
        $dst = Join-Path $dir $name
        if (Test-SamePath $src $dst) {
            Write-Host "already in place: $dst"
        } else {
            Copy-Item $src $dst -Force
            Write-Host "copied: $dst"
        }
    }
}

# --- 5. hash verify ---------------------------------------------------
Step "verify SHA256"
foreach ($name in $exeNames) {
    $srcHash = (Get-FileHash (Join-Path $RepoRoot $name) -Algorithm SHA256).Hash
    foreach ($dir in @($DeployRoot, $ReleaseDir)) {
        $dst = Join-Path $dir $name
        $dstHash = (Get-FileHash $dst -Algorithm SHA256).Hash
        if ($dstHash -ne $srcHash) {
            throw "hash mismatch: $dst`n  built:    $srcHash`n  deployed: $dstHash"
        }
        Write-Host "ok $dst $dstHash"
    }
}

# --- 6. restart -------------------------------------------------------
Step "restart"
$task = $null
if ($TaskName) {
    $task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
}
if ($task) {
    # The task may still point at an old release dir (v0.3.0-era
    # misalignment: health passed against the old exe). Repoint it
    # at this release before starting.
    $wantExe = Join-Path $ReleaseDir 'musebridge.exe'
    $curExe = $task.Actions[0].Execute
    $repointed = $true
    if ($curExe -ne $wantExe) {
        try {
            $action = New-ScheduledTaskAction -Execute $wantExe -WorkingDirectory $ReleaseDir
            Set-ScheduledTask -TaskName $TaskName -Action $action -ErrorAction Stop | Out-Null
            Write-Host "repointed scheduled task $TaskName : $curExe -> $wantExe"
        } catch {
            # Task owned by admin: normal-user deploy cannot repoint.
            # Start the new exe directly instead of reviving the old
            # release via the stale task (v0.5.2 deploy root cause).
            $repointed = $false
            Write-Host "scheduled task repoint denied ($($_.Exception.Message)); starting new exe directly"
        }
    }
    if ($repointed) {
        Start-ScheduledTask -TaskName $TaskName
        Write-Host "started scheduled task $TaskName"
    } else {
        Start-Process -FilePath $wantExe -WorkingDirectory $ReleaseDir
        Write-Host "started $wantExe directly (task still points at $curExe; repoint needs admin)"
    }
} else {
    $exe = Join-Path $ReleaseDir 'musebridge.exe'
    Start-Process -FilePath $exe -WorkingDirectory $ReleaseDir
    Write-Host "started $exe"
}

# --- 7. health check ----------------------------------------------------
Step "health check $HealthUrl (timeout ${HealthTimeoutSec}s)"
$deadline = (Get-Date).AddSeconds($HealthTimeoutSec)
$lastError = "no response yet"
while ((Get-Date) -lt $deadline) {
    try {
        $r = Invoke-WebRequest -Uri $HealthUrl -TimeoutSec 5 -UseBasicParsing
        if ($r.StatusCode -eq 200) {
            $body = $r.Content | ConvertFrom-Json
            if ($body.ok -eq $true) {
                # Health alone can pass against a stale exe; the
                # running process must be this release's binary.
                $wantExe = Join-Path $ReleaseDir 'musebridge.exe'
                $running = Get-Process musebridge -ErrorAction SilentlyContinue |
                    Where-Object { $_.Path -eq $wantExe }
                if (-not $running) {
                    $paths = (Get-Process musebridge -ErrorAction SilentlyContinue).Path -join ', '
                    throw "health ok but running musebridge is not $wantExe (running: $paths)"
                }
                $pointer = [ordered]@{ version = $version; dir = $ReleaseDir; prev = $(if ($prevExe) { Split-Path -Parent $prevExe } else { "" }); at = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() }
                $pointer | ConvertTo-Json | Set-Content $pointerTmp -Encoding UTF8
                Move-Item $pointerTmp $pointerFile -Force
                Write-Host "health ok: $($r.Content)"
                Write-Host "deploy complete: $version -> $DeployRoot + $ReleaseDir"
                return
            }
            $lastError = "health returned ok != true: $($r.Content)"
        } else {
            $lastError = "health returned HTTP $($r.StatusCode)"
        }
    } catch {
        $lastError = $_.Exception.Message
    }
    Start-Sleep -Seconds 2
}
# Health gate failed: roll back to the previous version and
# restart it, so a bad build never leaves MB offline.
Write-Host "health failed ($lastError); rolling back"
Get-Process musebridge -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -and (Test-UnderDir $_.Path $ReleaseDir) } |
    Stop-Process -Force -ErrorAction SilentlyContinue
if ($prevExe -and (Test-Path $prevExe)) {
    $rb = [ordered]@{ version = (Split-Path -Leaf (Split-Path -Parent $prevExe)); dir = (Split-Path -Parent $prevExe); prev = $ReleaseDir; at = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() }
    $rb | ConvertTo-Json | Set-Content $pointerTmp -Encoding UTF8
    Move-Item $pointerTmp $pointerFile -Force
    $prevDir = Split-Path -Parent $prevExe
    foreach ($name in $exeNames) {
        $srcPrev = Join-Path $prevDir $name
        if (Test-Path $srcPrev) { Copy-Item $srcPrev (Join-Path $DeployRoot $name) -Force -ErrorAction SilentlyContinue }
    }
    if ($TaskName) {
        try {
            $action = New-ScheduledTaskAction -Execute $prevExe -WorkingDirectory $prevDir
            Set-ScheduledTask -TaskName $TaskName -Action $action -ErrorAction Stop | Out-Null
        } catch { Write-Host "rollback task repoint denied: $($_.Exception.Message)" }
    }
    Start-Process -FilePath $prevExe -WorkingDirectory $prevDir
    $rbDeadline = (Get-Date).AddSeconds(60)
    $rbOk = $false
    while ((Get-Date) -lt $rbDeadline) {
        try {
            $rr = Invoke-WebRequest -Uri $HealthUrl -TimeoutSec 5 -UseBasicParsing
            if ($rr.StatusCode -eq 200 -and ($rr.Content | ConvertFrom-Json).ok -eq $true) { $rbOk = $true; break }
        } catch {}
        Start-Sleep -Seconds 2
    }
    throw "health check failed after ${HealthTimeoutSec}s ($lastError); rolled back to $prevExe, rollback health ok=$rbOk"
}
throw "health check failed after ${HealthTimeoutSec}s ($lastError); no previous version recorded for rollback"
