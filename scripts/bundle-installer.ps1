# bundle-installer.ps1 - build the shipped installer folder:
# portable Node + npm + uv/uvx ONLY. 1MCP and tools are NOT
# bundled; MuseBridge's installer pulls their latest stable
# versions on first initialization and keeps them auto-updated.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dir = "$root\bundle-staging\installer"
if (Test-Path $dir) { Remove-Item $dir -Recurse -Force }
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$node = (Get-Command node).Source
Copy-Item $node "$dir\node.exe" -Force
$nodeDir = Split-Path -Parent $node
foreach ($f in 'npm.cmd','npx.cmd') {
  if (Test-Path "$nodeDir\$f") { Copy-Item "$nodeDir\$f" "$dir\$f" -Force }
}
if (Test-Path "$nodeDir\node_modules\npm") {
  New-Item -ItemType Directory -Force -Path "$dir\node_modules" | Out-Null
  Copy-Item "$nodeDir\node_modules\npm" "$dir\node_modules\npm" -Recurse -Force
}
$uvZip = "$root\bundle-staging\uv.zip"
Invoke-WebRequest -Uri 'https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip' -OutFile $uvZip
Expand-Archive $uvZip -DestinationPath "$root\bundle-staging\uv-extract" -Force
foreach ($exe in 'uv.exe','uvx.exe') {
  $found = Get-ChildItem "$root\bundle-staging\uv-extract" -Recurse -Filter $exe | Select-Object -First 1
  if (-not $found) { throw "$exe not found in uv release zip" }
  Copy-Item $found.FullName "$dir\$exe" -Force
}
foreach ($e in 'node.exe','npm.cmd','uv.exe','uvx.exe') {
  if (-not (Test-Path "$dir\$e")) { throw "installer incomplete: $e missing" }
}
$notices = @('# Third-party notices','','MuseBridge ships an installer (Node.js/npm: MIT, https://nodejs.org; uv/uvx: MIT OR Apache-2.0, https://github.com/astral-sh/uv).','1MCP and tools are downloaded on first initialization from their official sources and are not redistributed in this package.')
Set-Content "$dir\THIRD_PARTY_NOTICES.md" ($notices -join "`n") -Encoding utf8
Write-Host "installer ready: $dir (Node/npm/uv only; tools pull latest on first run)"
