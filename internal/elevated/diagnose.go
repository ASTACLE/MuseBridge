package elevated

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Read-only diagnostics (2026-12-14, user-confirmed design in
// docs/elevated-readonly-diagnostics-design.md). The whitelist is
// the whole security boundary: templates are fixed in this file,
// callers only fill enum parameters, and the helper re-validates
// every field. No arbitrary command, path, or registry key can
// reach the elevated process. A new diagnostic item means adding
// an enum here and shipping a new build — never a free parameter.

const (
	// MaxOutputBytes caps one diagnostic result; overflow is
	// truncated and disclosed, never silently dropped.
	MaxOutputBytes = 256 * 1024
	// DiagnoseTimeoutSec bounds helper execution (UAC wait is
	// separate and human-paced).
	DiagnoseTimeoutSec = 60
)

var diagKinds = map[string]bool{
	"usn-journal": true, "defender-detections": true,
	"defender-quarantine": true, "defender-status": true,
	"event-log": true, "services": true,
	"scheduled-tasks": true, "registry-read": true,
}

// Log travels as a short enum code, never the display name: the
// Defender log name contains a space, which Start-Process
// ArgumentList would split into two helper arguments.
var diagLogs = map[string]string{
	"system":      "System",
	"application": "Application",
	"defender":    "Microsoft-Windows-Windows Defender/Operational",
}

var diagCounts = map[int]bool{20: true, 50: true, 100: true, 200: true}

// registryKeys maps the caller-facing enum to the fixed key the
// template reads. No credential-bearing keys are listed.
var registryKeys = map[string]string{
	"defender-exclusions": `HKLM\SOFTWARE\Microsoft\Windows Defender\Exclusions`,
	"run":                 `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`,
	"runonce":             `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce`,
	"uninstall-summary":   `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`,
}

func validateDiagnose(r Request) error {
	if !diagKinds[r.DiagKind] {
		return fmt.Errorf("diag_kind not whitelisted")
	}
	// Irrelevant parameters must be empty: a field the approval
	// card does not show must not ride along to the helper.
	used := map[string]bool{}
	switch r.DiagKind {
	case "usn-journal":
		used["drive"] = true
		if len(r.Drive) != 1 || r.Drive[0] < 'A' || r.Drive[0] > 'Z' {
			return fmt.Errorf("invalid drive")
		}
	case "event-log":
		used["log"], used["count"], used["level"] = true, true, true
		if _, ok := diagLogs[r.Log]; !ok {
			return fmt.Errorf("log not whitelisted")
		}
		if !diagCounts[r.Count] {
			return fmt.Errorf("count not whitelisted")
		}
		if r.Level != "" && r.Level != "all" && r.Level != "error-warning" {
			return fmt.Errorf("level not whitelisted")
		}
	case "services":
		used["state"] = true
		if r.State != "" && r.State != "all" && r.State != "running" && r.State != "stopped" {
			return fmt.Errorf("state not whitelisted")
		}
	case "registry-read":
		used["key"] = true
		if _, ok := registryKeys[r.Key]; !ok {
			return fmt.Errorf("registry key not whitelisted")
		}
	}
	if !used["drive"] && r.Drive != "" || !used["log"] && r.Log != "" ||
		!used["count"] && r.Count != 0 || !used["level"] && r.Level != "" ||
		!used["state"] && r.State != "" || !used["key"] && r.Key != "" {
		return fmt.Errorf("parameter not allowed for this diag_kind")
	}
	if r.Port != 0 || r.Protocol != "" {
		return fmt.Errorf("parameter not allowed for diagnose")
	}
	return nil
}

// Title is the human approval-card headline: what will be read.
func Title(r Request) string {
	switch r.DiagKind {
	case "usn-journal":
		return "允许 Muse 读取 " + r.Drive + " 盘 USN 变更日志吗"
	case "defender-detections":
		return "允许 Muse 读取 Defender 检测记录吗"
	case "defender-quarantine":
		return "允许 Muse 列出 Defender 隔离区吗"
	case "defender-status":
		return "允许 Muse 读取 Defender 状态吗"
	case "event-log":
		return "允许 Muse 读取事件日志（" + diagLogs[r.Log] + "，最近 " + strconv.Itoa(r.Count) + " 条）吗"
	case "services":
		return "允许 Muse 列出系统服务吗"
	case "scheduled-tasks":
		return "允许 Muse 列出计划任务吗"
	case "registry-read":
		return "允许 Muse 读取注册表（" + r.Key + "）吗"
	}
	return "允许 Muse 只读诊断吗"
}

// Template returns the fixed read-only command for a validated
// request. Enum values are substituted only from the whitelist
// maps above; no caller string is interpolated into a script.
func Template(r Request) (string, []string) {
	if validateDiagnose(r) != nil {
		return "", nil
	}
	ps := func(script string) (string, []string) {
		return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, []string{"-NoProfile", "-Command", script}
	}
	switch r.DiagKind {
	case "usn-journal":
		return `C:\Windows\System32\fsutil.exe`, []string{"usn", "readjournal", r.Drive + ":", "csv"}
	case "defender-detections":
		return ps("Get-MpThreatDetection | Select-Object InitialDetectionTime,ThreatID,ActionSuccess,Resources | Format-List; Get-MpThreat | Select-Object ThreatID,ThreatName,SeverityID | Format-List")
	case "defender-quarantine":
		// -ListAll lists quarantined items only; it restores nothing.
		return `C:\Program Files\Windows Defender\MpCmdRun.exe`, []string{"-Restore", "-ListAll"}
	case "defender-status":
		return ps("Get-MpComputerStatus | Select-Object AMServiceEnabled,AntivirusEnabled,RealTimeProtectionEnabled,AntivirusSignatureLastUpdated,QuickScanEndTime,FullScanEndTime | Format-List")
	case "event-log":
		script := "Get-WinEvent -LogName '" + diagLogs[r.Log] + "' -MaxEvents " + strconv.Itoa(r.Count)
		if r.Level == "error-warning" {
			script += " | Where-Object { $_.Level -le 3 }"
		}
		return ps(script + " | Select-Object TimeCreated,LevelDisplayName,ProviderName,Id,Message | Format-List")
	case "services":
		script := "Get-CimInstance Win32_Service | Select-Object Name,State,StartMode"
		if r.State == "running" {
			script = "Get-CimInstance Win32_Service -Filter \"State='Running'\" | Select-Object Name,State,StartMode"
		} else if r.State == "stopped" {
			script = "Get-CimInstance Win32_Service -Filter \"State='Stopped'\" | Select-Object Name,State,StartMode"
		}
		return ps(script + " | Format-List")
	case "scheduled-tasks":
		return ps("Get-ScheduledTask | ForEach-Object { $i = Get-ScheduledTaskInfo -TaskName $_.TaskName -TaskPath $_.TaskPath -ErrorAction SilentlyContinue; [pscustomobject]@{TaskPath=$_.TaskPath;TaskName=$_.TaskName;State=$_.State;LastRunTime=$i.LastRunTime;LastTaskResult=$i.LastTaskResult} } | Format-List")
	case "registry-read":
		if r.Key == "uninstall-summary" {
			return ps("Get-ChildItem 'HKLM:\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall' | ForEach-Object { Get-ItemProperty $_.PSPath } | Select-Object DisplayName,DisplayVersion,Publisher,InstallDate | Format-List")
		}
		return `C:\Windows\System32\reg.exe`, []string{"query", registryKeys[r.Key], "/s"}
	}
	return "", nil
}

// ResultPipeName is fixed: the pipe name and any secret must
// never travel on a command line, because the non-elevated
// PowerShell launcher's command line is readable by any
// same-user process for the whole UAC wait — that would let it
// forge a diagnostic result. Instead the gateway verifies the
// pipe client's process image is the elevated helper itself
// (pipe_windows.go VerifyPipeClient); a same-user process
// cannot fake that without writing to the install directory,
// and the real helper only ever writes genuine template output.
// Diagnose runs are serialized in the gateway, so one fixed
// pipe instance is enough.
const ResultPipeName = "mb-diag-result"

var pipeNameRe = regexp.MustCompile(`^mb-diag-[a-z0-9-]{1,64}$`)

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
func undash(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// DiagnoseArgs encodes a diagnose request for the helper command
// line. Empty fields travel as "-" (PowerShell drops empty args).
// No pipe name, no nonce: nothing secret on any command line.
func DiagnoseArgs(r Request) []string {
	return []string{"diagnose", r.DiagKind, dash(r.Drive), dash(r.Log),
		strconv.Itoa(r.Count), dash(r.Level), dash(r.State), dash(r.Key)}
}

// ParseDiagnoseArgs is the helper side: full re-validation, so a
// hand-crafted command line gets no more than the whitelist.
func ParseDiagnoseArgs(args []string) (Request, error) {
	if len(args) != 8 || args[0] != "diagnose" {
		return Request{}, fmt.Errorf("usage: elevated-helper diagnose <kind> <drive> <log> <count> <level> <state> <key>")
	}
	count, err := strconv.Atoi(args[4])
	if err != nil {
		return Request{}, fmt.Errorf("invalid count")
	}
	r := Request{Action: "diagnose", DiagKind: args[1], Drive: undash(args[2]),
		Log: undash(args[3]), Count: count, Level: undash(args[5]),
		State: undash(args[6]), Key: undash(args[7])}
	if err := validateDiagnose(r); err != nil {
		return Request{}, err
	}
	return r, nil
}

// TruncateOutput caps a result at MaxOutputBytes, keeping the
// head and disclosing the original size.
func TruncateOutput(b []byte) (string, bool, int) {
	if len(b) <= MaxOutputBytes {
		return string(b), false, len(b)
	}
	return string(b[:MaxOutputBytes]) + fmt.Sprintf("\n[已截断：原始约 %d KB，只回前 %d KB；缩小范围再查明细]", len(b)/1024, MaxOutputBytes/1024), true, len(b)
}

// ReadPipeResult reads "<OK|FAIL>\n<output>" from the helper
// pipe, capping the read so a runaway writer cannot exhaust
// memory. Caller must have verified the client identity first.
func ReadPipeResult(rd io.Reader) (string, bool, error) {
	br := bufio.NewReader(io.LimitReader(rd, MaxOutputBytes+4096))
	line, err := br.ReadString('\n')
	if err != nil {
		return "", false, fmt.Errorf("pipe result missing status")
	}
	status := strings.TrimRight(line, "\r\n")
	if status != "OK" && status != "FAIL" {
		return "", false, fmt.Errorf("pipe result bad status")
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		return "", false, err
	}
	out, _, _ := TruncateOutput(rest)
	return out, status == "OK", nil
}
