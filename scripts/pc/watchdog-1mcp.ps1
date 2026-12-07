$listening = Get-NetTCPConnection -LocalPort 3050 -State Listen -ErrorAction SilentlyContinue
if (-not $listening) {
  Add-Content 'D:\Workspace\Muse\1mcp-lab\watchdog.log' ("{0} 3050 not listening, starting 1MCP-Lab" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'))
  Start-ScheduledTask -TaskName '1MCP-Lab'
}
