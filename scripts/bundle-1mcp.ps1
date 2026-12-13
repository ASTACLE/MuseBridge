# bundle-1mcp.ps1 - build the 1MCP bundle that ships in the package:
# @1mcp/agent + the full default toolset (filesystem, desktop
# commander, context7, sequential-thinking) + a node runtime, so a
# fresh PC installs nothing by hand. Python tools (git, windows-mcp,
# serena) are fetched on first start by the bundled uv/uvx, which is
# also packed here. Refuses to finish if any expected entry point is
# missing, so a release can never ship as an empty shell.
# Also generates THIRD_PARTY_NOTICES.md from the bundled packages'
# own license files (community practice: notices travel with the
# software you redistribute).
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dir = "$root\bundle-staging\1mcp"
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$pkg = @{
  name = 'musebridge-1mcp'; version = '1.0.0'; private = $true
  dependencies = @{
    '@1mcp/agent' = '^0.40.3'
    '@modelcontextprotocol/server-filesystem' = '^2.4.1'
    '@modelcontextprotocol/server-sequential-thinking' = 'latest'
    '@wonderwhy-er/desktop-commander' = 'latest'
    '@upstash/context7-mcp' = 'latest'
  }
} | ConvertTo-Json
Set-Content "$dir\package.json" $pkg -Encoding utf8
Push-Location $dir
try {
  npm install --omit=dev --no-audit --no-fund
  if ($LASTEXITCODE -ne 0) { throw "npm install failed" }
} finally { Pop-Location }
Copy-Item (Get-Command node).Source "$dir\node.exe" -Force

# uv/uvx single binaries: first start uses them to auto-install the
# Python tools (mcp-server-git, windows-mcp, serena) and Python 3.13.
$uvZip = "$root\bundle-staging\uv.zip"
Invoke-WebRequest -Uri 'https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip' -OutFile $uvZip
Expand-Archive $uvZip -DestinationPath "$root\bundle-staging\uv-extract" -Force
foreach ($exe in 'uv.exe', 'uvx.exe') {
  $found = Get-ChildItem "$root\bundle-staging\uv-extract" -Recurse -Filter $exe | Select-Object -First 1
  if (-not $found) { throw "$exe not found in uv release zip" }
  Copy-Item $found.FullName "$dir\$exe" -Force
}

# Verify every entry point the preset config points at exists.
$entries = @(
  'node.exe', 'uv.exe', 'uvx.exe',
  'node_modules\@1mcp\agent\build\index.js',
  'node_modules\@modelcontextprotocol\server-filesystem\dist\index.js',
  'node_modules\@modelcontextprotocol\server-sequential-thinking\dist\index.js',
  'node_modules\@wonderwhy-er\desktop-commander\dist\index.js',
  'node_modules\@upstash\context7-mcp\dist\index.js'
)
foreach ($e in $entries) {
  if (-not (Test-Path "$dir\$e")) { throw "bundle incomplete: $e missing; refusing to ship an empty shell" }
}

# Third-party notices from bundled packages' own license files.
$notices = [System.Collections.Generic.List[string]]::new()
$notices.Add('# Third-party notices')
$notices.Add('')
$notices.Add('MuseBridge bundles the following open-source components in its')
$notices.Add('1mcp folder. Each keeps its own license, reproduced below.')
$notices.Add('Python tools (mcp-server-git, windows-mcp, serena) and Python')
$notices.Add('itself are downloaded by uv on first start from their own')
$notices.Add('sources and are not redistributed in this package.')
$notices.Add('')
$notices.Add('- Node.js runtime (node.exe): MIT, https://nodejs.org')
$notices.Add('- uv / uvx: MIT OR Apache-2.0, https://github.com/astral-sh/uv')
$notices.Add('')
Get-ChildItem "$dir\node_modules" -Directory | ForEach-Object {
  $dirs = if ($_.Name.StartsWith('@')) { Get-ChildItem $_.FullName -Directory } else { @($_) }
  foreach ($d in $dirs) {
    $pj = Join-Path $d.FullName 'package.json'
    if (-not (Test-Path $pj)) { continue }
    $meta = Get-Content $pj -Raw | ConvertFrom-Json
    $notices.Add("## $($meta.name) $($meta.version) ($($meta.license))")
    $notices.Add('')
    $lic = Get-ChildItem $d.FullName -File |
      Where-Object { $_.Name -match '^(LICENSE|LICENCE|COPYING|NOTICE)' } |
      Select-Object -First 1
    if ($lic) {
      $notices.Add('```')
      $notices.Add((Get-Content $lic.FullName -Raw).Trim())
      $notices.Add('```')
    } else {
      $notices.Add("(no license file in package; declared: $($meta.license))")
    }
    $notices.Add('')
  }
}
Set-Content "$dir\THIRD_PARTY_NOTICES.md" ($notices -join "`n") -Encoding utf8

$mb = [math]::Round(((Get-ChildItem $dir -Recurse -File |
  Measure-Object Length -Sum).Sum) / 1MB, 1)
Write-Host "1MCP bundle ready: $dir ($mb MB, full toolset + uv + notices)"
