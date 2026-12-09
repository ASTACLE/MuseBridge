package exec

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testJob(mode, program string, args []string, command, cwd, root string) *Job {
	return &Job{
		ID: "job_test1", TokenID: "tok_x",
		Mode: mode, Program: program, Args: args, Command: command,
		Cwd: cwd, Root: root, TimeoutSec: 60,
	}
}

func TestTranslatePowershellCommand(t *testing.T) {
	dir := t.TempDir()
	j := testJob("powershell", "powershell", nil, "echo hello", dir, dir)
	program, args, script, err := translateJob(j)
	if err != nil {
		t.Fatal(err)
	}
	if program != "powershell.exe" {
		t.Fatalf("program = %q, want powershell.exe", program)
	}
	if len(args) == 0 || args[len(args)-2] != "-File" || args[len(args)-1] != script {
		t.Fatalf("args = %v, want -File <script> at the end", args)
	}
	if script == "" || !strings.HasSuffix(script, ".ps1") {
		t.Fatalf("script = %q, want a .ps1 path", script)
	}
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "echo hello") || !strings.Contains(string(data), "exit $LASTEXITCODE") {
		t.Fatalf("script content = %q", string(data))
	}
	_ = os.Remove(script)
}

func TestTranslateCmdCommand(t *testing.T) {
	dir := t.TempDir()
	j := testJob("cmd", "cmd", nil, "echo hello", dir, dir)
	program, args, script, err := translateJob(j)
	if err != nil {
		t.Fatal(err)
	}
	if program != "cmd.exe" || len(args) != 3 || args[1] != "/c" || args[2] != script {
		t.Fatalf("program = %q args = %v script = %q", program, args, script)
	}
	if !strings.HasSuffix(script, ".bat") {
		t.Fatalf("script = %q, want a .bat path", script)
	}
	_ = os.Remove(script)
}

func TestTranslateDirectRejectsCommandString(t *testing.T) {
	dir := t.TempDir()
	j := testJob("direct", "git", []string{"status"}, "git status", dir, dir)
	if _, _, _, err := translateJob(j); err == nil {
		t.Fatal("direct mode with a command string passed")
	}
}

func TestTranslateRejectsBannedSwitch(t *testing.T) {
	dir := t.TempDir()
	j := testJob("direct", "powershell", []string{"-Command", "git status"}, "", dir, dir)
	if _, _, _, err := translateJob(j); err == nil {
		t.Fatal("a -Command argument passed")
	}
}

func TestTranslateDirectPassthrough(t *testing.T) {
	dir := t.TempDir()
	j := testJob("direct", "git", []string{"status"}, "", dir, dir)
	program, args, script, err := translateJob(j)
	if err != nil {
		t.Fatal(err)
	}
	if program != "git" || len(args) != 1 || args[0] != "status" || script != "" {
		t.Fatalf("program = %q args = %v script = %q", program, args, script)
	}
}

func TestRunnerRefusesWithoutLauncher(t *testing.T) {
	r := NewRunner(filepath.Join(t.TempDir(), "no-such-launcher.exe"), nil, nil)
	if ok, _ := r.RunnerAvailable(); ok {
		t.Fatal("a missing launcher counted as available")
	}
	dir := t.TempDir()
	j := testJob("direct", "git", []string{"status"}, "", dir, dir)
	if err := r.Start(j); err == nil {
		t.Fatal("Start without a launcher passed")
	}
	res := r.Get(j.ID)
	if res == nil || res.Status != StatusFailed {
		t.Fatalf("result = %+v, want a failed result", res)
	}
	if !strings.Contains(res.Output, "launcher unavailable") {
		t.Fatalf("output = %q, want the launcher refusal", res.Output)
	}
}

// TestLiveOutputWhileRunning needs the real Windows launcher, so
// it only runs on Windows with a built binary next to the repo
// root; everywhere else it skips. It guards the gw-test6
// cancel/timeout cases: a running job's output must already be
// visible, not only after the job finishes.
func TestLiveOutputWhileRunning(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs the Windows launcher")
	}
	launcher, err := filepath.Abs(filepath.Join("..", "..", "musebridge-launcher.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(launcher); err != nil {
		t.Skip("launcher not built")
	}
	r := NewRunner(launcher, nil, nil)
	dir := t.TempDir()
	j := testJob("powershell", "", nil, "$PID; Start-Sleep 5", dir, dir)
	if err := r.Start(j); err != nil {
		t.Fatal(err)
	}
	sawOutput := false
	for i := 0; i < 20; i++ {
		res := r.Get(j.ID)
		if res == nil {
			t.Fatal("job vanished")
		}
		if res.Status == StatusRunning && strings.TrimSpace(res.Output) != "" {
			sawOutput = true
			break
		}
		if IsTerminal(res.Status) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !sawOutput {
		t.Fatal("running job showed no output")
	}
	res := r.WaitTerminal(j.ID, 10*time.Second)
	if res == nil || res.Status != StatusDone {
		t.Fatalf("result = %+v, want done", res)
	}
}
