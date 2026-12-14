# pc-mirror.ps1 - mirror one bare repo to GitHub (main + tags).
# Runs ONLY in the interactive user session (scheduled-task worker
# or manual MB exec): Git Credential Manager's wincredman store
# does not work in SSH/network logon sessions, so the post-receive
# hook never pushes directly - it only drops a queue marker and
# this script does the push where credentials are readable.
# Failure keeps the pending marker; the worker schedules a
# retry 5 minutes later (only after a failure - no periodic
# polling), so a network outage self-heals. Never pops a
# credential window.
# Exit codes: 0 mirrored, 1 transient push failure (retry),
# 2 blocked by desensitize scan (no retry, human fix + new
# push), 3 another mirror is running (retry later).
param(
  [Parameter(Mandatory = $true)][string]$BareRepo,
  [switch]$Public,
  [switch]$RetryQueue
)
$ErrorActionPreference = "Continue"
$name = [IO.Path]::GetFileNameWithoutExtension($BareRepo.TrimEnd('\'))
$queueDir = Join-Path (Split-Path $BareRepo -Parent) ".mb-sync-queue"
New-Item -ItemType Directory -Force $queueDir | Out-Null
$log = Join-Path $queueDir "mirror.log"
function Log($msg) {
  if ((Test-Path $log) -and (Get-Item $log).Length -gt 1MB) {
    Get-Content $log -Tail 500 | Set-Content "$log.tmp"; Move-Item "$log.tmp" $log -Force
  }
  "$(Get-Date -Format s) [$name] $msg" | Add-Content $log
}
function Fingerprint {
  $main = git -C $BareRepo rev-parse refs/heads/main 2>$null
  $tags = git -C $BareRepo for-each-ref --format='%(refname)=%(objectname)' refs/tags 2>$null
  return "$main|$(@($tags) -join ',')"
}
$pending = Join-Path $queueDir "$name.pending"
$blocked = Join-Path $queueDir "$name.blocked"
$stateFile = Join-Path $queueDir "$name.mirrored"
$lock = Join-Path $queueDir "$name.lock"
if (Test-Path $lock) {
  $age = (Get-Date) - (Get-Item $lock).LastWriteTime
  if ($age.TotalMinutes -lt 15) { Log "mirror already running, queued"; exit 3 }
  Log "breaking stale lock ($([int]$age.TotalMinutes) min old)"
  Remove-Item $lock -Force -ErrorAction SilentlyContinue
}
New-Item -ItemType File $lock | Out-Null
try {
  if ($Public) {
    $scan = Join-Path $PSScriptRoot "desensitize-scan.ps1"
    & powershell -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File $scan -BareRepo $BareRepo | ForEach-Object { Log $_ }
    if ($LASTEXITCODE -ne 0) {
      Log "BLOCKED by desensitize scan; fix and push again"
      "blocked $(Get-Date -Format s)" | Set-Content $blocked
      exit 2
    }
  }
  $env:GIT_TERMINAL_PROMPT = "0"
  $env:GCM_INTERACTIVE = "never"
  # Prefer the local FlClash proxy when it is listening (direct
  # github.com:443 is unreliable on this network); fall back to a
  # direct attempt if the proxied push fails.
  $proxyUp = $null -ne (Get-NetTCPConnection -LocalPort 7890 -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1)
  $attempts = @()
  if ($proxyUp) { $attempts += "proxy" }
  $attempts += "direct"
  # Read-back verification: push exit 0 alone does not prove
  # GitHub holds this main + these tags (the 2026-12-14 lag sat
  # behind "successful" syncs). Compare ls-remote against the
  # bare repo fingerprint; only a match clears the queue.
  function Test-Mirrored {
    param([string]$Mode)
    if ($Mode -eq "proxy") {
      $lines = git -C $BareRepo ls-remote github refs/heads/main "refs/tags/*" 2>$null
    } else {
      $lines = git -c http.proxy= -c https.proxy= -C $BareRepo ls-remote github refs/heads/main "refs/tags/*" 2>$null
    }
    if ($LASTEXITCODE -ne 0) { Log "read-back ls-remote failed via $Mode"; return $false }
    $remoteMain = $null; $remoteTags = @()
    foreach ($line in @($lines)) {
      $parts = $line -split "\s+"
      if ($parts.Count -lt 2) { continue }
      if ($parts[1] -eq "refs/heads/main") { $remoteMain = $parts[0] }
      elseif ($parts[1] -like "refs/tags/*" -and $parts[1] -notlike "*^{}") {
        $remoteTags += "$($parts[1])=$($parts[0])"
      }
    }
    $localMain = git -C $BareRepo rev-parse refs/heads/main 2>$null
    $localTags = @(git -C $BareRepo for-each-ref --format='%(refname)=%(objectname)' refs/tags 2>$null)
    if ($remoteMain -ne $localMain) {
      Log "read-back mismatch: github main=$remoteMain bare main=$localMain"
      return $false
    }
    if ((@($remoteTags | Sort-Object) -join ",") -ne (@($localTags | Sort-Object) -join ",")) {
      Log "read-back mismatch: github tags=[$($remoteTags -join ',')] bare tags=[$($localTags -join ',')]"
      return $false
    }
    return $true
  }
  $ok = $false
  foreach ($mode in $attempts) {
    if ($mode -eq "proxy") {
      $env:HTTPS_PROXY = "http://127.0.0.1:7890"; $env:HTTP_PROXY = "http://127.0.0.1:7890"
      git -C $BareRepo push --force github main:main "refs/tags/*:refs/tags/*" 2>&1 | ForEach-Object { Log $_ }
    } else {
      Remove-Item Env:HTTPS_PROXY, Env:HTTP_PROXY -ErrorAction SilentlyContinue
      git -c http.proxy= -c https.proxy= -C $BareRepo push --force github main:main "refs/tags/*:refs/tags/*" 2>&1 | ForEach-Object { Log $_ }
    }
    if ($LASTEXITCODE -ne 0) { Log "github push failed via $mode"; continue }
    if (Test-Mirrored $mode) { $ok = $true; Log "mirrored to github ok via $mode (read-back verified main+tags)"; break }
    Log "push via $mode reported success but read-back does not match; treating as failure"
  }
  if (-not $ok) {
    Log "queued for retry"
    Get-Date -Format s | Set-Content $pending
    exit 1
  }
  try {
    Fingerprint | Set-Content $stateFile -ErrorAction Stop
  } catch {
    Log "mirrored and verified, but state file write failed: $_; queued for re-verify"
    Get-Date -Format s | Set-Content $pending
    exit 1
  }
  Remove-Item $pending, $blocked -ErrorAction SilentlyContinue
} finally {
  Remove-Item $lock -ErrorAction SilentlyContinue
}
