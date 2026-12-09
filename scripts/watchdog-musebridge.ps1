# MuseBridge gateway watchdog: every 2 min check 18080 health, restart if down. No UI.
$ErrorActionPreference = 'SilentlyContinue'
$log = 'D:\Workspace\Muse\MuseBridge-v03\watchdog.log'
function Write-Log($msg) {
  Add-Content -Path $log -Value ("{0} {1}" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $msg) -Encoding UTF8
}
function Test-Health {
  try {
    $r = Invoke-WebRequest -Uri 'http://127.0.0.1:18080/api/v1/health' -TimeoutSec 5 -UseBasicParsing
    return ($r.StatusCode -eq 200)
  } catch { return $false }
}
if (Test-Health) { exit 0 }
# Re-check once to avoid restarting on a transient blip / mid-deploy restart
Start-Sleep -Seconds 10
if (Test-Health) { Write-Log 'health blip recovered, no restart'; exit 0 }
Write-Log '18080 health failed, restarting MuseBridge'
$proc = Get-Process musebridge -ErrorAction SilentlyContinue
if ($proc) {
  Write-Log ("stopping hung musebridge pid " + ($proc.Id -join ','))
  $proc | Stop-Process -Force
  Start-Sleep -Seconds 2
}
Start-ScheduledTask -TaskName 'MuseBridge-Launch'
Start-Sleep -Seconds 8
if (Test-Health) { Write-Log 'restart ok, health 200' } else { Write-Log 'restart attempted, health still failing' }
