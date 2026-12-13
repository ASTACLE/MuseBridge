# build-installer.ps1: compile the single-file Windows installer
# MuseBridge-<version>-Setup.exe from the assembled package that
# scripts/build.ps1 produced (release/MuseBridge-<version>/).
# The Setup.exe is the primary download: double-click, per-user
# install, no admin prompt, shortcuts + registered uninstaller.
# The zip stays as the portable alternative.
#
# Needs NSIS (makensis): winget install NSIS.NSIS, or
# choco install nsis.
# GitHub's windows-latest runner ships NSIS on PATH.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
$version = (Get-Content "$root\version.txt" -Raw).Trim()
if (-not $version) { throw "version.txt is empty" }
$vernum = ($version -replace '^v', '') + ".0"

$payload = "$root\release\MuseBridge-$version"
if (-not (Test-Path "$payload\musebridge.exe")) {
    throw "package not assembled: $payload\musebridge.exe missing - run scripts/build.ps1 first"
}
if (-not (Test-Path "$payload\installer\node.exe")) {
    throw "installer bundle missing in package - run scripts/bundle-installer.ps1 then scripts/build.ps1"
}

$makensis = $null
$cmd = Get-Command makensis -ErrorAction SilentlyContinue
if ($cmd) { $makensis = $cmd.Source }
if (-not $makensis) {
    foreach ($p in @(
        "${env:ProgramFiles(x86)}\NSIS\makensis.exe",
        "$env:ProgramFiles\NSIS\makensis.exe",
        "$env:LOCALAPPDATA\Programs\NSIS\makensis.exe"
    )) {
        if (Test-Path $p) { $makensis = $p; break }
    }
}
if (-not $makensis) {
    throw "makensis not found; install NSIS once: winget install NSIS.NSIS (or choco install nsis)"
}

$out = "$root\release\MuseBridge-$version-Setup.exe"
$sizeKb = [math]::Round(((Get-ChildItem $payload -Recurse -File |
    Measure-Object Length -Sum).Sum) / 1KB)

# /INPUTCHARSET UTF8: the .nsi is UTF-8 (Chinese UI text);
# without it makensis may read it as the system codepage.
& $makensis /INPUTCHARSET UTF8 "/DVERSION=$version" "/DVERNUM=$vernum" `
    "/DPAYLOAD=$payload" "/DOUTFILE=$out" "/DSIZE_KB=$sizeKb" `
    "$root\packaging\musebridge.nsi"
if ($LASTEXITCODE -ne 0) { throw "makensis failed ($LASTEXITCODE)" }
if (-not (Test-Path $out)) { throw "installer not produced: $out" }
$mb = [math]::Round((Get-Item $out).Length / 1MB, 1)
Write-Host "installer ready: $out ($mb MB, per-user, no admin)"
