# pc-mirror-worker.ps1 - mirror worker (interactive session).
# Event-driven, NOT periodic: the post-receive hook starts the
# scheduled task when a new version is pushed to a bare repo,
# and the task also runs once at logon to catch up. There is
# no 5-minute polling trigger anymore (it flashed a terminal
# window on the desktop every cycle). For every bare repo in
# the mirror root that has a "github" remote: mirror it when
# the hook left a pending marker OR when main/tags differ from
# the last successfully mirrored fingerprint (reconciliation
# for missed hooks). One repo failing never stops the others.
#
# Retry: only after a transient failure (network/proxy/creds).
# The task action is `conhost --headless powershell ...`, which
# never shows a window but also returns immediately and drops
# the exit code, so Task Scheduler restart-on-failure cannot
# drive retries. Instead this worker schedules its own retry:
# on transient failure it spawns a headless copy of itself
# with -RetryDelaySec 300, which sleeps and runs again, until
# the mirror succeeds. A desensitize-scan block (exit 2 from
# pc-mirror.ps1) is NOT retried: it needs a human fix and a
# new push, which triggers the worker again anyway.
param([int]$RetryDelaySec = 0)
$ErrorActionPreference = "Continue"
$mirrorRoot = Split-Path $PSScriptRoot -Parent
$queueDir = Join-Path $mirrorRoot ".mb-sync-queue"
New-Item -ItemType Directory -Force $queueDir | Out-Null
$log = Join-Path $queueDir "mirror.log"
function Log($msg) {
  if ((Test-Path $log) -and (Get-Item $log).Length -gt 1MB) {
    Get-Content $log -Tail 500 | Set-Content "$log.tmp"; Move-Item "$log.tmp" $log -Force
  }
  "$(Get-Date -Format s) [worker] $msg" | Add-Content $log
}

# Retry sleeper: claim the single retry slot, sleep, release.
# If a retry is already scheduled, this copy exits; the
# scheduled one will reconcile everything when it wakes.
$retrySlot = Join-Path $queueDir "worker-retry.slot"
if ($RetryDelaySec -gt 0) {
  $token = [guid]::NewGuid().ToString("N")
  if (Test-Path $retrySlot) {
    $age = (Get-Date) - (Get-Item $retrySlot).LastWriteTime
    if ($age.TotalMinutes -lt 10) { Log "retry already scheduled, skip duplicate"; exit 0 }
  }
  "$token $(Get-Date -Format s)" | Set-Content $retrySlot
  Start-Sleep -Seconds $RetryDelaySec
  if ((Test-Path $retrySlot) -and ((Get-Content $retrySlot -Raw) -like "$token*")) {
    Remove-Item $retrySlot -Force -ErrorAction SilentlyContinue
  }
}

# Single instance: conhost --headless detaches, so the task
# itself finishes instantly and MultipleInstances cannot stop
# overlapping workers. The mutex can.
$mutex = New-Object System.Threading.Mutex($false, "Local\MuseBridgeGitMirrorWorker")
if (-not $mutex.WaitOne(0)) { Log "worker already running, skip"; exit 0 }
try {
  $blockedRepos = @{}
  $failedRepos = @{}
  $attemptedFp = @{}
  # Up to 3 passes: a push that lands while we mirror repo A
  # leaves a pending marker for repo B (or A again); the next
  # pass picks it up instead of waiting for another trigger.
  for ($pass = 1; $pass -le 3; $pass++) {
    $attempted = $false
    foreach ($bare in Get-ChildItem $mirrorRoot -Directory -Filter "*.git") {
      $remotes = git -C $bare.FullName remote 2>$null
      if ($remotes -notcontains "github") { continue }
      $name = [IO.Path]::GetFileNameWithoutExtension($bare.Name)
      if ($blockedRepos.ContainsKey($name)) { continue }
      $pending = Join-Path $queueDir "$name.pending"
      $stateFile = Join-Path $queueDir "$name.mirrored"
      $main = git -C $bare.FullName rev-parse refs/heads/main 2>$null
      if (-not $main) { continue }
      $tags = git -C $bare.FullName for-each-ref --format='%(refname)=%(objectname)' refs/tags 2>$null
      $fp = "$main|$(@($tags) -join ',')"
      $last = if (Test-Path $stateFile) { (Get-Content $stateFile -Raw).Trim() } else { "" }
      if (((Test-Path $pending) -or ($fp -ne $last)) -and ($attemptedFp[$name] -ne $fp)) {
        $attempted = $true
        $attemptedFp[$name] = $fp
        Log "mirroring $name (pending=$(Test-Path $pending) stateChanged=$($fp -ne $last))"
        & powershell -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot "pc-mirror.ps1") -BareRepo $bare.FullName -Public
        if ($LASTEXITCODE -eq 2) {
          $blockedRepos[$name] = $true
          $failedRepos.Remove($name)
          Log "$name blocked by desensitize scan, no retry until next push"
        } elseif ($LASTEXITCODE -ne 0) {
          $failedRepos[$name] = $true
          Log "$name mirror failed (exit $LASTEXITCODE), will retry in 5 min"
        } else {
          $failedRepos.Remove($name)
        }
      }
    }
    if (-not $attempted) { break }
  }

  if ($failedRepos.Count -gt 0) {
    $slotFresh = (Test-Path $retrySlot) -and (((Get-Date) - (Get-Item $retrySlot).LastWriteTime).TotalMinutes -lt 10)
    if ($slotFresh) {
      Log "retry already scheduled by another copy"
    } else {
      Log "scheduling retry in 300s"
      Start-Process -FilePath "conhost.exe" -WindowStyle Hidden -ArgumentList @(
        "--headless", "powershell.exe", "-NoProfile", "-WindowStyle", "Hidden",
        "-ExecutionPolicy", "Bypass", "-File", "`"$PSCommandPath`"", "-RetryDelaySec", "300")
    }
  }
} finally {
  $mutex.ReleaseMutex()
  $mutex.Dispose()
}
