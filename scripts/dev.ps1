# dev.ps1: local development start.
# Opens two windows: the Vite dev server (http://127.0.0.1:5173) and the
# Go backend + MyGo window. The window loads the last built frontend
# (run scripts/build.ps1 first); use the browser at :5173 for live
# frontend edits.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot

# Proxy is opt-in, never hardcoded (same rule as build.ps1):
# set MUSEBRIDGE_PROXY before running if your network needs one.
if ($env:MUSEBRIDGE_PROXY) {
    $env:HTTPS_PROXY = $env:MUSEBRIDGE_PROXY
    $env:HTTP_PROXY = $env:MUSEBRIDGE_PROXY
}

Start-Process powershell -ArgumentList "-NoExit", "-Command", "cd '$root\web'; pnpm dev"
Start-Process powershell -ArgumentList "-NoExit", "-Command", "cd '$root'; go run ./cmd/musebridge"
Write-Host "dev started: vite :5173, backend :18080"
