# pc-mirror-worker.ps1 - scheduled-task worker (interactive
# session, every 5 min + at logon). For every bare repo in the
# mirror root that has a "github" remote: mirror it when the
# post-receive hook left a pending marker OR when main/tags
# differ from the last successfully mirrored fingerprint
# (reconciliation for missed hooks). One repo failing never
# stops the others. Hidden window, no credential prompts.
$ErrorActionPreference = "Continue"
$mirrorRoot = Split-Path $PSScriptRoot -Parent
$queueDir = Join-Path $mirrorRoot ".mb-sync-queue"
New-Item -ItemType Directory -Force $queueDir | Out-Null
$log = Join-Path $queueDir "mirror.log"
function Log($msg) { "$(Get-Date -Format s) [worker] $msg" | Add-Content $log }
foreach ($bare in Get-ChildItem $mirrorRoot -Directory -Filter "*.git") {
  $remotes = git -C $bare.FullName remote 2>$null
  if ($remotes -notcontains "github") { continue }
  $name = [IO.Path]::GetFileNameWithoutExtension($bare.Name)
  $pending = Join-Path $queueDir "$name.pending"
  $stateFile = Join-Path $queueDir "$name.mirrored"
  $main = git -C $bare.FullName rev-parse refs/heads/main 2>$null
  if (-not $main) { continue }
  $tags = git -C $bare.FullName for-each-ref --format='%(refname)=%(objectname)' refs/tags 2>$null
  $fp = "$main|$(@($tags) -join ',')"
  $last = if (Test-Path $stateFile) { (Get-Content $stateFile -Raw).Trim() } else { "" }
  if ((Test-Path $pending) -or ($fp -ne $last)) {
    Log "mirroring $name (pending=$(Test-Path $pending) stateChanged=$($fp -ne $last))"
    & powershell -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot "pc-mirror.ps1") -BareRepo $bare.FullName -Public
    if ($LASTEXITCODE -ne 0) { Log "$name mirror failed, will retry next cycle" }
  }
}
