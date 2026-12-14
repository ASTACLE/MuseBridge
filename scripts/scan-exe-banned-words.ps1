# scan-exe-banned-words.ps1: finished-exe gate for the Huorong
# false positive (2026-12-14). The credential-theft deny-list
# must never put a banned tool name, whole, into a shipped or
# test binary: Huorong quarantined gateway.test.exe as a hack
# tool because the names were embedded as literals. Source is
# gated by TestNoBannedLiteralsInGoSource; this script gates
# the built artifact itself (constant-folding / string packing
# could in principle reassemble a name the source scan missed).
#
# Usage: scripts\scan-exe-banned-words.ps1 [-Path <exe>...]
# Default: the four exes build.ps1 produces in the repo root.
# Exit 1 (and name the file + word) on any ASCII or UTF-16LE
# case-insensitive hit. The needles are assembled from
# fragments here too, so this script contains no whole name.
param([string[]]$Path = @())

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if ($Path.Count -eq 0) {
    $Path = @("musebridge.exe", "musebridge-launcher.exe",
              "musebridge-elevated.exe", "musebridge-console.exe") |
        ForEach-Object { Join-Path $root $_ }
}
# -File invocation joins array arguments into one comma string;
# split it back so both calling forms work.
$Path = @($Path | ForEach-Object { $_ -split ',' } | Where-Object { $_ })
$needles = @("mimi|katz", "sekur|lsa", "l|sass", "ntds|util", "vss|admin") |
    ForEach-Object { $_ -replace '\|', '' }

$latin1 = [Text.Encoding]::GetEncoding(28591)
$utf16 = [Text.Encoding]::Unicode
$hits = 0
foreach ($file in $Path) {
    if (-not (Test-Path $file)) { throw "scan target missing: $file" }
    $bytes = [IO.File]::ReadAllBytes((Resolve-Path $file))
    $ascii = $latin1.GetString($bytes)
    $wide = $utf16.GetString($bytes)
    foreach ($needle in $needles) {
        if ($ascii.IndexOf($needle, [StringComparison]::OrdinalIgnoreCase) -ge 0 -or
            $wide.IndexOf($needle, [StringComparison]::OrdinalIgnoreCase) -ge 0) {
            Write-Host "BANNED WORD IN EXE: $file contains '$needle'"
            $hits++
        }
    }
}
if ($hits -gt 0) {
    throw "exe banned-word scan failed: $hits hit(s); assemble names from fragments (see internal/policy credDumpHit)"
}
Write-Host "exe banned-word scan clean ($($Path.Count) file(s))"
