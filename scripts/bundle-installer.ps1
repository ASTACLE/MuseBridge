# bundle-installer.ps1 - build the shipped installer folder:
# portable Node + npm + uv/uvx ONLY. 1MCP and tools are NOT
# bundled; MuseBridge's installer pulls their latest stable
# versions on first initialization and keeps them auto-updated.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dir = "$root\bundle-staging\installer"
if (Test-Path $dir) { Remove-Item $dir -Recurse -Force }
New-Item -ItemType Directory -Force -Path $dir | Out-Null
# Portable Node from the official distribution. NEVER copy
# whatever `node` resolves to on PATH: on the dev PC that was
# the pnpm standalone binary, so the shipped "node.exe" was
# pnpm and every managed 1MCP install failed (2026-12-13).
$index = Invoke-RestMethod -Uri 'https://nodejs.org/dist/index.json'
$lts = $index | Where-Object { $_.lts -and ($_.files -contains 'win-x64-zip') } | Select-Object -First 1
if (-not $lts) { throw "no Node LTS win-x64 zip in dist index" }
$nodeZip = "$root\bundle-staging\node.zip"
Invoke-WebRequest -Uri "https://nodejs.org/dist/$($lts.version)/node-$($lts.version)-win-x64.zip" -OutFile $nodeZip
Expand-Archive $nodeZip -DestinationPath "$root\bundle-staging\node-extract" -Force
$nodeExe = Get-ChildItem "$root\bundle-staging\node-extract" -Recurse -Filter 'node.exe' | Select-Object -First 1
if (-not $nodeExe) { throw "node.exe not found in Node zip" }
Copy-Item $nodeExe.FullName "$dir\node.exe" -Force
$nodeVersion = & "$dir\node.exe" --version
if ($nodeVersion -notmatch '^v\d+\.') { throw "bundled node.exe is not Node.js (reported: $nodeVersion)" }
Write-Host "bundled Node $nodeVersion"
# npm itself: download the latest official npm tarball and run it
# with the portable Node (no reliance on a system npm install).
$npmMeta = Invoke-RestMethod -Uri 'https://registry.npmjs.org/npm/latest'
$npmTgz = "$root\bundle-staging\npm.tgz"
Invoke-WebRequest -Uri $npmMeta.dist.tarball -OutFile $npmTgz
New-Item -ItemType Directory -Force -Path "$dir\npm" | Out-Null
tar -xzf $npmTgz -C "$dir\npm"
if ($LASTEXITCODE -ne 0) { throw "npm tarball extract failed" }
$uvZip = "$root\bundle-staging\uv.zip"
Invoke-WebRequest -Uri 'https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip' -OutFile $uvZip
Expand-Archive $uvZip -DestinationPath "$root\bundle-staging\uv-extract" -Force
foreach ($exe in 'uv.exe','uvx.exe') {
  $found = Get-ChildItem "$root\bundle-staging\uv-extract" -Recurse -Filter $exe | Select-Object -First 1
  if (-not $found) { throw "$exe not found in uv release zip" }
  Copy-Item $found.FullName "$dir\$exe" -Force
}
foreach ($e in 'node.exe','npm\package\bin\npm-cli.js','uv.exe','uvx.exe') {
  if (-not (Test-Path "$dir\$e")) { throw "installer incomplete: $e missing" }
}
$npmVersion = & "$dir\node.exe" "$dir\npm\package\bin\npm-cli.js" --version
if ($LASTEXITCODE -ne 0 -or $npmVersion -notmatch '^\d+\.') { throw "bundled npm does not run (reported: $npmVersion)" }
Write-Host "bundled npm $npmVersion"
$notices = @('# Third-party notices','','MuseBridge ships an installer (Node.js/npm: MIT, https://nodejs.org; uv/uvx: MIT OR Apache-2.0, https://github.com/astral-sh/uv).','1MCP and tools are downloaded on first initialization from their official sources and are not redistributed in this package.')
Set-Content "$dir\THIRD_PARTY_NOTICES.md" ($notices -join "`n") -Encoding utf8
Write-Host "installer ready: $dir (Node/npm/uv only; tools pull latest on first run)"
