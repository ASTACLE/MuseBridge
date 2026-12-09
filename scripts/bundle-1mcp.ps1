# bundle-1mcp.ps1 - build the slim 1MCP that ships in the package:
# @1mcp/agent + filesystem server only (the gateway uses nothing
# else), plus a node runtime so the user installs nothing.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dir = "$root\bundle-staging\1mcp"
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$pkg = @{
  name = 'musebridge-1mcp'; version = '1.0.0'; private = $true
  dependencies = @{
    '@1mcp/agent' = '^0.40.3'
    '@modelcontextprotocol/server-filesystem' = '^2.4.1'
  }
} | ConvertTo-Json
Set-Content "$dir\package.json" $pkg -Encoding utf8
Push-Location $dir
try {
  npm install --omit=dev --no-audit --no-fund
  if ($LASTEXITCODE -ne 0) { throw "npm install failed" }
} finally { Pop-Location }
Copy-Item (Get-Command node).Source "$dir\node.exe" -Force
$mb = [math]::Round(((Get-ChildItem $dir -Recurse -File |
  Measure-Object Length -Sum).Sum) / 1MB, 1)
Write-Host "slim 1MCP bundle ready: $dir ($mb MB)"
