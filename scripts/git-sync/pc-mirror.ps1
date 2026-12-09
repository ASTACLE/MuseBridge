# pc-mirror.ps1 — runs on Xiaowen's PC from the bare repo's
# post-receive hook: desensitize-scan, then mirror to GitHub with
# Xiaowen's own credentials. Failure queues into .mb-sync-queue
# and is retried on the next push (or by a scheduled task calling
# this script with -RetryQueue). Never blocks VM<->PC sync: the
# hook runs after the push already landed.
param(
  [Parameter(Mandatory = $true)][string]$BareRepo,
  [switch]$Public,
  [switch]$RetryQueue
)
$ErrorActionPreference = "Continue"
$queueDir = Join-Path (Split-Path $BareRepo -Parent) ".mb-sync-queue"
New-Item -ItemType Directory -Force $queueDir | Out-Null
$log = Join-Path $queueDir "mirror.log"
function Log($msg) { "$(Get-Date -Format s) $msg" | Add-Content $log }

# Serialize mirror runs (two pushes close together).
$lock = Join-Path $queueDir "mirror.lock"
if (Test-Path $lock) { Log "mirror already running, queued"; exit 0 }
New-Item -ItemType File $lock | Out-Null
try {
  if ($Public) {
    # Scan HEAD tree; a hit blocks the mirror, loudly.
    $scan = Join-Path $PSScriptRoot "desensitize-scan.ps1"
    & powershell -NoProfile -File $scan -BareRepo $BareRepo
    if ($LASTEXITCODE -ne 0) {
      Log "BLOCKED by desensitize scan; fix and push again"
      "blocked $(Get-Date -Format s)" | Set-Content (Join-Path $queueDir "BLOCKED.txt")
      exit 1
    }
  }
  # Silent failure: never pop a credential window from automation.
  # Only the user clicking install in MB may trigger web login.
  $env:GIT_TERMINAL_PROMPT = "0"
  $env:GCM_INTERACTIVE = "never"
  git -C $BareRepo push --force github main:main "refs/tags/*:refs/tags/*" 2>&1 | ForEach-Object { Log $_ }
  if ($LASTEXITCODE -ne 0) {
    Log "github push failed, queued for retry"
    Get-Date -Format s | Set-Content (Join-Path $queueDir "pending.txt")
    exit 1
  }
  Remove-Item (Join-Path $queueDir "pending.txt") -ErrorAction SilentlyContinue
  Remove-Item (Join-Path $queueDir "BLOCKED.txt") -ErrorAction SilentlyContinue
  Log "mirrored to github ok"
} finally {
  Remove-Item $lock -ErrorAction SilentlyContinue
}
