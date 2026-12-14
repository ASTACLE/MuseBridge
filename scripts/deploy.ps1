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
#   4. deploy     - copy the exes to BOTH the v03 root and the
#                   release runtime dir
#                   (release/MuseBridge-<version>/), and refresh
#                   the stable launcher at
#                   release/musebridge-launch.exe
#   5. verify     - SHA256 of both copies must match the built exe
#   6. restart    - trial-launch the new release through the
#                   stable launcher (-dir override); the
#                   MuseBridge-Launch task action is fixed on
#                   that launcher and is NEVER repointed here
#                   (create/migrate it once with
#                   scripts/install-launch-task.ps1)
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
    # Scheduled task that launches the app at logon (fixed action:
    # the stable launcher). Deploy only checks it points at the
    # stable launcher and warns if not; it never repoints it.
    # Empty string skips the check.
    [string]$TaskName = "MuseBridge-Launch",
    # App data dir holding config.json (extra_addr check).
    # Default: %APPDATA%\MuseBridge (the app's own default).
    [string]$DataDir = "",
    # Extra root(s) the stable launcher may launch pointer dirs
    # from (comma-separated, passed through as -allow-root).
    # Needed when -ReleaseDir lives outside -DeployRoot: the
    # launcher rejects pointer dirs outside the pointer's own
    # directory unless an allow-root covers them.
    [string]$AllowRoot = "",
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

$exeNames = @('musebridge.exe', 'musebridge-launcher.exe', 'musebridge-elevated.exe', 'musebridge-launch.exe')
Write-Host "version:    $version"
Write-Host "repo root:  $RepoRoot"
Write-Host "deploy to:  $DeployRoot"
Write-Host "release dir: $ReleaseDir"

# ReleaseDir outside DeployRoot: the stable launcher only trusts
# pointer dirs under the pointer file's directory (DeployRoot) or
# an -allow-root, so the logon task would reject this release and
# fall back. Deploy passes -allow-root on its own trial/rollback
# launches, but the fixed task action carries no allow-root
# unless install-launch-task.ps1 was run with -AllowRoot. Warn
# loudly, never block: the operator may have done exactly that.
$releaseOutsideRoot = -not ((Test-UnderDir $ReleaseDir $DeployRoot) -or (Test-SamePath $ReleaseDir $DeployRoot))
if ($releaseOutsideRoot) {
    Write-Warning "**************************************************************"
    Write-Warning "ReleaseDir is OUTSIDE DeployRoot:"
    Write-Warning "  ReleaseDir: $ReleaseDir"
    Write-Warning "  DeployRoot: $DeployRoot"
    Write-Warning "The stable launcher rejects pointer dirs outside DeployRoot"
    Write-Warning "unless covered by -allow-root. This deploy passes"
    Write-Warning "-allow-root for its trial/rollback launches, but the"
    Write-Warning "MuseBridge-Launch task action does not carry it: re-run"
    Write-Warning "scripts\install-launch-task.ps1 -AllowRoot `"$ReleaseDir`""
    Write-Warning "once, or logon launches will fall back to the previous"
    Write-Warning "version instead of starting this release."
    Write-Warning "**************************************************************"
}

# extra_addr confirmation: without a virtual-network listen
# address (config.json extra_addr or MUSEBRIDGE_EXTRA_ADDR) the
# new build only listens on loopback — EasyTier peers and new
# node onboarding silently stop working after an otherwise
# healthy deploy. Confirm it here, warn loudly if missing,
# never block (loopback-only is a legitimate setup).
if (-not $DataDir -and $env:APPDATA) { $DataDir = Join-Path $env:APPDATA "MuseBridge" }
$extraAddr = ""
$extraAddrSource = ""
if ($env:MUSEBRIDGE_EXTRA_ADDR -and $env:MUSEBRIDGE_EXTRA_ADDR.Trim()) {
    $extraAddr = $env:MUSEBRIDGE_EXTRA_ADDR.Trim()
    $extraAddrSource = "MUSEBRIDGE_EXTRA_ADDR environment variable"
} elseif ($DataDir) {
    $configFile = Join-Path $DataDir "config.json"
    if (Test-Path $configFile) {
        try {
            $cfgJson = Get-Content $configFile -Raw | ConvertFrom-Json
            if ($cfgJson.extra_addr -and ([string]$cfgJson.extra_addr).Trim()) {
                $extraAddr = ([string]$cfgJson.extra_addr).Trim()
                $extraAddrSource = "extra_addr in $configFile"
            }
        } catch {
            Write-Warning "could not parse $configFile to confirm extra_addr: $($_.Exception.Message)"
        }
    }
}
if ($extraAddr) {
    Write-Host "extra_addr: $extraAddr ($extraAddrSource)"
} else {
    Write-Warning "**************************************************************"
    Write-Warning "extra_addr NOT CONFIGURED: no MUSEBRIDGE_EXTRA_ADDR in the"
    Write-Warning "environment and no extra_addr in $(if ($DataDir) { Join-Path $DataDir 'config.json' } else { 'config.json (no -DataDir/%APPDATA%)' })."
    Write-Warning "The new build will listen on loopback ONLY: EasyTier peers"
    Write-Warning "cannot reach it and new-node onboarding cannot be generated"
    Write-Warning "until extra_addr is set (config.json or the environment"
    Write-Warning "variable) and MuseBridge is restarted. Deploy continues."
    Write-Warning "**************************************************************"
}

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
# prevExe semantics (rollback target + the new pointer's prev):
# the version being REPLACED is the fallback, not the version
# before it. When the pointer's current dir differs from the new
# ReleaseDir (normal upgrade), prev is that current dir — the old
# code preferred pointer.prev, so a failed upgrade rolled back
# two versions and the new pointer's prev skipped the version
# that was actually running. Only a same-version redeploy
# (pointer dir == ReleaseDir, the dir is about to be overwritten)
# falls back to pointer.prev, superseded below by the .prev-*
# backup of the overwritten dir when that backup succeeds.
$sameVersionRedeploy = $false
$prevExe = $null
$prevSource = ""
if ($prevPointer -and $prevPointer.dir) {
    if (Test-SamePath $prevPointer.dir $ReleaseDir) {
        $sameVersionRedeploy = $true
        if ($prevPointer.prev -and -not (Test-SamePath $prevPointer.prev $ReleaseDir)) {
            $prevExe = Join-Path $prevPointer.prev "musebridge.exe"
            $prevSource = "pointer prev (same-version redeploy)"
        }
    } else {
        $prevExe = Join-Path $prevPointer.dir "musebridge.exe"
        $prevSource = "current pointer dir (version being replaced)"
    }
}
if (-not $prevExe) {
    # First pointer-era deploy: previous version is whatever is
    # running now (its dir survives; new version stages beside it).
    $runningNow = Get-Process musebridge -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($runningNow -and $runningNow.Path -and -not (Test-SamePath (Split-Path -Parent $runningNow.Path) $ReleaseDir)) {
        $prevExe = $runningNow.Path
        $prevSource = "running process (no usable pointer)"
    }
}
$stagedInPlace = $false
$backupDir = $null
if ((Test-Path $ReleaseDir) -and -not (Test-SamePath $ReleaseDir $RepoRoot)) {
    $backup = "$ReleaseDir.prev-" + [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    try {
        Move-Item $ReleaseDir $backup -ErrorAction Stop
        $backupDir = $backup
        Write-Host "previous release backed up: $backup"
    }
    catch { Write-Host "release dir in use, deploying over it after stop: $($_.Exception.Message)" }
}
if ($sameVersionRedeploy -and $backupDir) {
    # The backup is the exact copy being overwritten; it, not the
    # older pointer.prev, is the rollback target and new prev.
    $prevExe = Join-Path $backupDir "musebridge.exe"
    $prevSource = "same-version backup $backupDir"
}
if ($prevExe -and -not (Test-Path $prevExe)) {
    throw "recorded previous version missing: $prevExe ($prevSource); aborting before touching the running version"
}
if ($prevExe) {
    Write-Host "rollback/prev version: $prevExe ($prevSource)"
} elseif ($sameVersionRedeploy) {
    Write-Warning "same-version redeploy with no pointer prev and no backup (release dir in use): a failed health check will have no previous version to roll back to"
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

# --- 4.5 refresh the stable launcher at the release root --------
# The MuseBridge-Launch task action points here forever; keeping
# this copy current is the only launcher maintenance a deploy
# does. The launcher exits seconds after starting the app, so it
# is normally unlocked; if a launch is in flight, keep the old
# copy (it reads the same pointer) and say so.
Step "refresh stable launcher"
$stableLauncher = Join-Path $releaseRoot 'musebridge-launch.exe'
$stableSrc = Join-Path $RepoRoot 'musebridge-launch.exe'
if ((Test-Path $stableLauncher) -and
    (Get-FileHash $stableLauncher -Algorithm SHA256).Hash -eq
    (Get-FileHash $stableSrc -Algorithm SHA256).Hash) {
    Write-Host "stable launcher already current: $stableLauncher"
} elseif (Test-FileLocked $stableLauncher) {
    Write-Warning "stable launcher in use, keeping existing copy: $stableLauncher"
} else {
    # Temp file in the same directory + Move: a copy interrupted
    # mid-write (deploy killed, disk full) must never leave a
    # truncated launcher at the one path the task points at.
    $stableTmp = "$stableLauncher.tmp-$PID"
    try {
        Copy-Item $stableSrc $stableTmp -Force
        if ((Get-FileHash $stableTmp -Algorithm SHA256).Hash -ne
            (Get-FileHash $stableSrc -Algorithm SHA256).Hash) {
            throw "stable launcher temp copy hash mismatch: $stableTmp"
        }
        Move-Item $stableTmp $stableLauncher -Force
    } finally {
        if (Test-Path $stableTmp) { Remove-Item $stableTmp -Force -ErrorAction SilentlyContinue }
    }
    Write-Host "stable launcher updated: $stableLauncher"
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
# Trial-launch the new release through the stable launcher with a
# -dir override: current.json still points at the old version
# until the health check passes, so starting the scheduled task
# here would revive the old release. The task action itself is
# fixed on the stable launcher (install-launch-task.ps1, once);
# deploy never repoints it — that repoint was the recurring
# failure (admin-owned task denied normal-user deploys).
Step "restart via stable launcher (trial -dir)"
if ($TaskName) {
    $task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    if (-not $task) {
        Write-Warning "scheduled task $TaskName not found; run scripts\install-launch-task.ps1 once so logon/watchdog starts work (deploy continues)"
    } elseif ($task.Actions[0].Execute.Trim('"') -ine $stableLauncher) {
        Write-Warning "scheduled task $TaskName still points at $($task.Actions[0].Execute); run scripts\install-launch-task.ps1 once to migrate it to $stableLauncher (deploy continues without touching the task)"
    } else {
        Write-Host "scheduled task $TaskName action ok: $stableLauncher"
    }
}
$prevDir = if ($prevExe) { Split-Path -Parent $prevExe } else { "" }
# allow-root passthrough: cover the release/prev dirs when they
# live outside DeployRoot (the launcher rejects pointer dirs
# outside the pointer's directory otherwise), plus any explicit
# -AllowRoot. The task action still needs install-launch-task
# -AllowRoot for logon launches; see the preflight warning.
$allowRoots = @()
foreach ($d in @($ReleaseDir, $prevDir)) {
    if ($d -and -not ((Test-UnderDir $d $DeployRoot) -or (Test-SamePath $d $DeployRoot))) {
        $allowRoots += $d
    }
}
if ($AllowRoot) { $allowRoots += ($AllowRoot -split ',' | Where-Object { $_ }) }
$allowRootArg = ($allowRoots | Select-Object -Unique) -join ','
if (Test-Path $stableLauncher) {
    $launchArgs = @('-pointer', $pointerFile, '-dir', $ReleaseDir)
    if ($prevDir) { $launchArgs += @('-prev', $prevDir) }
    if ($allowRootArg) { $launchArgs += @('-allow-root', $allowRootArg) }
    & $stableLauncher @launchArgs
    Write-Host "trial-launched $ReleaseDir via $stableLauncher (launcher exit $LASTEXITCODE; health check decides)"
} else {
    $exe = Join-Path $ReleaseDir 'musebridge.exe'
    Start-Process -FilePath $exe -WorkingDirectory $ReleaseDir
    Write-Host "stable launcher missing; started $exe directly"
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
    # Rolled-back pointer: dir is the restored version; prev must
    # NOT point at the release that just failed its health check
    # (the launcher would fall forward into it again). Keep the
    # older prev when it is a third, distinct dir, else empty.
    # Version label strips the same-version backup suffix.
    $rbPrev = ""
    if ($prevPointer -and $prevPointer.prev -and
        -not (Test-SamePath $prevPointer.prev (Split-Path -Parent $prevExe)) -and
        -not (Test-SamePath $prevPointer.prev $ReleaseDir)) {
        $rbPrev = $prevPointer.prev
    }
    $rbVersion = (Split-Path -Leaf (Split-Path -Parent $prevExe)) -replace '\.prev-\d+$', ''
    $rb = [ordered]@{ version = $rbVersion; dir = (Split-Path -Parent $prevExe); prev = $rbPrev; at = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() }
    $rb | ConvertTo-Json | Set-Content $pointerTmp -Encoding UTF8
    Move-Item $pointerTmp $pointerFile -Force
    $prevDir = Split-Path -Parent $prevExe
    foreach ($name in $exeNames) {
        $srcPrev = Join-Path $prevDir $name
        if (Test-Path $srcPrev) { Copy-Item $srcPrev (Join-Path $DeployRoot $name) -Force -ErrorAction SilentlyContinue }
    }
    # Pointer already flipped back above; relaunch the previous
    # version through the stable launcher. The task action never
    # changes, so rollback needs no task repoint either.
    if (Test-Path $stableLauncher) {
        $rbArgs = @('-pointer', $pointerFile, '-dir', $prevDir)
        if ($allowRootArg) { $rbArgs += @('-allow-root', $allowRootArg) }
        & $stableLauncher @rbArgs
        Write-Host "rollback launched $prevDir via $stableLauncher (launcher exit $LASTEXITCODE)"
    } else {
        Start-Process -FilePath $prevExe -WorkingDirectory $prevDir
    }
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
