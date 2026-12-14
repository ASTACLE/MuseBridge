# build.ps1: build MuseBridge and assemble the clean delivery package.
# Run from the repo root in PowerShell: scripts/build.ps1
# Steps: pnpm install -> pnpm build (frontend) -> copy web/dist into
# internal/gateway/dist (go:embed) -> go mod tidy -> embed the app
# icon (rsrc) -> go build the process runner (launcher), the windowed
# app, and the console app (dev only, same binary without the
# windowsgui flag) -> assemble release/MuseBridge-<version>/ with
# only the shippable files: musebridge.exe, musebridge-launcher.exe,
# musebridge-launch.exe (stable-path launcher the scheduled task
# points at; reads current.json), README.md, LICENSE, version.txt. The console build, sources, and
# step evidence never enter the package.
#
# pnpm writes its build echo to stderr, and PowerShell 5.1 with
# $ErrorActionPreference="Stop" treats that as a terminating
# NativeCommandError even when pnpm succeeds. So the two pnpm calls
# run with the preference temporarily at Continue, and the real
# failure signal — pnpm's exit code — is checked by hand right
# after each call instead of being trusted to stderr.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# version.txt is the single source of truth for the app version;
# it is injected into internal/config.Version at link time below
# (the binary has no hardcoded copy to go stale).
$version = (Get-Content "$root\version.txt" -Raw).Trim()
if (-not $version) { throw "version.txt is empty" }

# Proxy is opt-in via environment variable, never hardcoded, so
# the same script runs on CI (no proxy) and on the PC (local
# proxy): set MUSEBRIDGE_PROXY=http://127.0.0.1:7890 before
# running. Unset, the inherited HTTP(S)_PROXY is used as-is.
if ($env:MUSEBRIDGE_PROXY) {
    $env:HTTPS_PROXY = $env:MUSEBRIDGE_PROXY
    $env:HTTP_PROXY = $env:MUSEBRIDGE_PROXY
}

go version
node --version
pnpm --version

Set-Location "$root\web"
$ErrorActionPreference = "Continue"
pnpm install --frozen-lockfile
if ($LASTEXITCODE -ne 0) { throw "pnpm install failed with exit $LASTEXITCODE" }
pnpm build
if ($LASTEXITCODE -ne 0) { throw "pnpm build failed with exit $LASTEXITCODE" }
$ErrorActionPreference = "Stop"

# Embed the frontend into the Go binary.
$dist = "$root\internal\gateway\dist"
if (Test-Path $dist) { Remove-Item $dist -Recurse -Force }
Copy-Item "$root\web\dist" $dist -Recurse
# .gitkeep is the one tracked file in dist (go:embed needs the dir in a
# fresh clone); the wholesale replace above deletes it every build and
# leaves the worktree dirty. Restore it so builds are side-effect free.
[IO.File]::WriteAllText("$dist\.gitkeep", "Placeholder so a pure git checkout can go:embed dist and run gateway tests.`nThe real frontend build output is copied here by scripts/build.ps1 and stays gitignored.`n")

Set-Location $root
go mod tidy
if ($LASTEXITCODE -ne 0) { throw "go mod tidy failed ($LASTEXITCODE)" }

# Embed the app icon into musebridge.exe (window, taskbar, and file
# icon). rsrc turns cmd/musebridge/musebridge.ico into a .syso the Go
# linker picks up from the main package directory. The .syso is a
# build artifact (gitignored); the .ico is the checked-in source.
$rsrc = Join-Path $env:USERPROFILE "go\bin\rsrc.exe"
if (-not (Test-Path $rsrc)) {
    $cmd = Get-Command rsrc -ErrorAction SilentlyContinue
    if ($cmd) { $rsrc = $cmd.Source }
}
if (-not (Test-Path $rsrc)) {
    throw "rsrc not found; install it once with: go install github.com/akavel/rsrc@latest"
}
& $rsrc -ico "$root\cmd\musebridge\musebridge.ico" -o "$root\cmd\musebridge\rsrc.syso"
if ($LASTEXITCODE -ne 0) { throw "rsrc failed ($LASTEXITCODE)" }

# Reproducible builds: -trimpath drops local filesystem paths,
# -buildvcs=false drops VCS stamps, so the same source produces
# the same binary on any machine.
go build -trimpath -buildvcs=false -o musebridge-launcher.exe ./cmd/launcher
if ($LASTEXITCODE -ne 0) { throw "go build launcher failed ($LASTEXITCODE)" }
# The elevated helper must ship beside musebridge.exe: runElevated
# launches it from the exe's own directory, and it was missing from
# the package, so approval could never actually run anything.
go build -trimpath -buildvcs=false -o musebridge-elevated.exe ./cmd/elevated-helper
if ($LASTEXITCODE -ne 0) { throw "go build elevated helper failed ($LASTEXITCODE)" }
# Stable-path launcher: windowsgui so the scheduled task that
# runs it never flashes a console window.
go build -trimpath -buildvcs=false -ldflags "-H windowsgui" -o musebridge-launch.exe ./cmd/stable-launcher
if ($LASTEXITCODE -ne 0) { throw "go build stable launcher failed ($LASTEXITCODE)" }
go build -trimpath -buildvcs=false -ldflags "-H windowsgui -X github.com/ASTACLE/MuseBridge/internal/config.Version=$version" -o musebridge.exe ./cmd/musebridge
if ($LASTEXITCODE -ne 0) { throw "go build gui failed ($LASTEXITCODE)" }
go build -trimpath -buildvcs=false -ldflags "-X github.com/ASTACLE/MuseBridge/internal/config.Version=$version" -o musebridge-console.exe ./cmd/musebridge
if ($LASTEXITCODE -ne 0) { throw "go build console failed ($LASTEXITCODE)" }
Write-Host "built musebridge-launcher.exe, musebridge-elevated.exe, musebridge-launch.exe, musebridge.exe, musebridge-console.exe (dev)"

# Finished-exe gate: no banned credential-tool name may appear
# whole in any built binary (Huorong false positive 2026-12-14).
& "$root\scripts\scan-exe-banned-words.ps1"
if ($LASTEXITCODE -ne 0) { throw "exe banned-word scan failed ($LASTEXITCODE)" }

# Assemble the clean delivery package. Only shippable files go in;
# the console build and everything else stay in the dev tree.
$pkg = "$root\release\MuseBridge-$version"
if (Test-Path $pkg) { Remove-Item $pkg -Recurse -Force }
New-Item -ItemType Directory -Path $pkg -Force | Out-Null
Copy-Item "$root\musebridge.exe" $pkg
Copy-Item "$root\musebridge-launcher.exe" $pkg
Copy-Item "$root\musebridge-launch.exe" $pkg
Copy-Item "$root\musebridge-elevated.exe" $pkg
Copy-Item "$root\README.md" $pkg
Copy-Item "$root\LICENSE" $pkg
Copy-Item "$root\version.txt" $pkg
# Ship the installer only (Node/npm/uv). 1MCP and tools pull
# their latest versions on first initialization and auto-update.
$bundle = "$root\bundle-staging\installer"
if (Test-Path "$bundle\node.exe") {
  Copy-Item $bundle "$pkg\installer" -Recurse
  Copy-Item "$bundle\THIRD_PARTY_NOTICES.md" $pkg
  Write-Host "bundled installer from $bundle"
} else {
  throw "installer missing at $bundle - run scripts/bundle-installer.ps1 first"
}
Write-Host "package assembled: $pkg"
Get-ChildItem $pkg | Select-Object Name, @{N='KB';E={[math]::Round($_.Length/1KB)}} | Format-Table -HideTableHeaders | Out-String | Write-Host
