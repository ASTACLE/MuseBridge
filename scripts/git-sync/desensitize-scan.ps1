# desensitize-scan.ps1 — PC-side twin of desensitize-scan.sh.
# Scans the HEAD tree of the bare repo; exit 1 on any hit.
param([Parameter(Mandatory = $true)][string]$BareRepo)
$patterns = '(BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY|ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|mb1\.[A-Za-z0-9_-]{20,}|[a-z0-9-]+\.tail[0-9a-f]{6,}\.ts\.net)'
$hits = git -C $BareRepo grep -nIE $patterns HEAD 2>$null | Select-Object -First 50
if ($hits) {
  Write-Host "DESENSITIZE SCAN HIT - mirror blocked:"
  $hits | ForEach-Object { Write-Host $_ }
  exit 1
}
Write-Host "desensitize scan clean"
exit 0
