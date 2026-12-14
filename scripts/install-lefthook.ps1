# install-lefthook.ps1 — one command to install the pinned
# lefthook and wire this clone's pre-commit hooks (Windows).
#   powershell -ExecutionPolicy Bypass -File scripts\install-lefthook.ps1
# Version is pinned (not @latest) so every machine runs the same
# gate; override with $env:LEFTHOOK_VERSION="vX.Y.Z". Requires Go.
# Without lefthook the clone simply has no local pre-commit
# checks — CI still gates; nothing else degrades.
$ErrorActionPreference = "Stop"
$version = if ($env:LEFTHOOK_VERSION) { $env:LEFTHOOK_VERSION } else { "v2.3.2" }
Set-Location (git rev-parse --show-toplevel)
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
  Write-Error "go not found in PATH; install Go first, then re-run."
  exit 1
}
Write-Host "installing lefthook $version (pinned)..."
go install "github.com/evilmartians/lefthook/v2@$version"
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$gobin = go env GOBIN
if (-not $gobin) { $gobin = Join-Path (go env GOPATH) "bin" }
$lefthook = Join-Path $gobin "lefthook.exe"
# A core.hooksPath override makes git ignore .git/hooks, so
# lefthook would wire a directory git never reads. Surface it;
# opt in to a repo-local override with LEFTHOOK_FORCE_HOOKSPATH=1.
$hooksPath = git config --get core.hooksPath
if ($hooksPath -and $hooksPath -ne ".git/hooks") {
  if ($env:LEFTHOOK_FORCE_HOOKSPATH -eq "1") {
    git config core.hooksPath .git/hooks
    Write-Host "core.hooksPath was '$hooksPath'; set repo-local .git/hooks."
  } else {
    Write-Error "core.hooksPath is '$hooksPath', so git ignores .git/hooks. Re-run with `$env:LEFTHOOK_FORCE_HOOKSPATH=1 or fix the config that sets it."
    exit 1
  }
}
& $lefthook install
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
& $lefthook version
$hook = git rev-parse --git-path hooks/pre-commit
if (-not (Test-Path $hook)) {
  Write-Error "lefthook install reported success but $hook is missing; hooks NOT wired."
  exit 1
}
Write-Host "lefthook $version installed and pre-commit hook wired ($hook)."
Write-Host "Emergency bypass for one commit: `$env:LEFTHOOK=0; git commit (CI still gates)."
