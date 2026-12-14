package elevated

import (
	"bytes"
	"strings"
	"testing"
)

func TestDiagnoseValidateWhitelist(t *testing.T) {
	ok := []Request{
		{Action: "diagnose", DiagKind: "usn-journal", Drive: "D", Purpose: "查删除"},
		{Action: "diagnose", DiagKind: "defender-detections", Purpose: "查隔离"},
		{Action: "diagnose", DiagKind: "defender-quarantine", Purpose: "查隔离"},
		{Action: "diagnose", DiagKind: "defender-status", Purpose: "查状态"},
		{Action: "diagnose", DiagKind: "event-log", Log: "system", Count: 50, Level: "error-warning", Purpose: "查日志"},
		{Action: "diagnose", DiagKind: "services", State: "running", Purpose: "列服务"},
		{Action: "diagnose", DiagKind: "scheduled-tasks", Purpose: "列任务"},
		{Action: "diagnose", DiagKind: "registry-read", Key: "run", Purpose: "读启动项"},
	}
	for _, r := range ok {
		if err := Validate(r); err != nil {
			t.Fatalf("valid %+v rejected: %v", r, err)
		}
	}
	bad := []Request{
		{Action: "diagnose", DiagKind: "shell", Purpose: "x"},
		{Action: "diagnose", DiagKind: "usn-journal", Drive: "D;calc", Purpose: "x"},
		{Action: "diagnose", DiagKind: "usn-journal", Drive: "DD", Purpose: "x"},
		{Action: "diagnose", DiagKind: "event-log", Log: "security", Count: 50, Purpose: "x"},
		{Action: "diagnose", DiagKind: "event-log", Log: "system", Count: 9999, Purpose: "x"},
		{Action: "diagnose", DiagKind: "event-log", Log: "system", Count: 50, Level: "all;evil", Purpose: "x"},
		{Action: "diagnose", DiagKind: "registry-read", Key: `HKLM\SYSTEM\Secrets`, Purpose: "x"},
		{Action: "diagnose", DiagKind: "services", State: "all", Drive: "C", Purpose: "x"}, // smuggled param
		{Action: "diagnose", DiagKind: "defender-status"},
	}
	for _, r := range bad {
		if err := Validate(r); err == nil {
			t.Fatalf("invalid %+v accepted", r)
		}
	}
}

func TestDiagnoseArgsRoundTripAndInjection(t *testing.T) {
	r := Request{Action: "diagnose", DiagKind: "event-log", Log: "defender", Count: 100, Level: "all", Purpose: "p"}
	args := DiagnoseArgs(r)
	for _, a := range args {
		if a == "" {
			t.Fatal("empty arg (PowerShell drops it)")
		}
	}
	got, err := ParseDiagnoseArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	if got.DiagKind != r.DiagKind || got.Log != r.Log || got.Count != 100 {
		t.Fatalf("round trip %+v", got)
	}
	for _, a := range [][]string{
		{"diagnose", "usn-journal", "D;calc", "-", "0", "-", "-", "-"},
		{"diagnose", "event-log", "-", "defender;evil", "50", "all", "-", "-"},
		{"diagnose", "registry-read", "-", "-", "0", "-", "-", `HKLM\X`},
		{"diagnose", "usn-journal", "D", "-", "0", "-", "-", "-", "extra"},
	} {
		if _, err := ParseDiagnoseArgs(a); err == nil {
			t.Fatalf("injection accepted %q", a)
		}
	}
}

func TestDiagnoseTemplatesReadOnly(t *testing.T) {
	writeVerbs := []string{"Set-", "Remove-", "New-", "Start-", "Stop-", "Restart-", "Clear-", "Add-", "Delete", "Restore -", "reg add", "sc.exe start", "netsh"}
	kinds := []Request{
		{DiagKind: "usn-journal", Drive: "D"},
		{DiagKind: "defender-detections"},
		{DiagKind: "defender-quarantine"},
		{DiagKind: "defender-status"},
		{DiagKind: "event-log", Log: "system", Count: 20, Level: "error-warning"},
		{DiagKind: "services", State: "all"},
		{DiagKind: "scheduled-tasks"},
		{DiagKind: "registry-read", Key: "defender-exclusions"},
		{DiagKind: "registry-read", Key: "runonce"},
		{DiagKind: "registry-read", Key: "uninstall-summary"},
	}
	for _, r := range kinds {
		r.Action = "diagnose"
		name, args := Template(r)
		joined := name + " " + strings.Join(args, " ")
		for _, v := range writeVerbs {
			if strings.Contains(joined, v) {
				// MpCmdRun -Restore -ListAll is list-only; the
				// bare "-Restore" verb check above must not
				// false-positive on it.
				if v == "Restore -" && strings.Contains(joined, "-Restore -ListAll") {
					continue
				}
				t.Fatalf("%s template contains write verb %q: %s", r.DiagKind, v, joined)
			}
		}
		if Title(r) == "" {
			t.Fatalf("%s missing human title", r.DiagKind)
		}
	}
}

func TestTruncateAndPipeStatus(t *testing.T) {
	big := bytes.Repeat([]byte("x"), MaxOutputBytes+5000)
	out, truncated, total := TruncateOutput(big)
	if !truncated || total != len(big) || len(out) > MaxOutputBytes+200 {
		t.Fatalf("truncate failed %v %d %d", truncated, total, len(out))
	}
	if !strings.Contains(out, "已截断") {
		t.Fatal("truncation must be disclosed")
	}
	got, ok, err := ReadPipeResult(strings.NewReader("OK\nhello"))
	if err != nil || !ok || got != "hello" {
		t.Fatalf("pipe read %q %v %v", got, ok, err)
	}
	if _, ok, err := ReadPipeResult(strings.NewReader("FAIL\nboom")); err != nil || ok {
		t.Fatal("FAIL status must surface as not-ok")
	}
	if _, _, err := ReadPipeResult(strings.NewReader("FORGED\nhello")); err == nil {
		t.Fatal("bad status accepted")
	}
}
