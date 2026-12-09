package exec

import "testing"

func TestLauncherFailedNeedsBoth(t *testing.T) {
	// Exit 125 alone is the child exiting 125.
	if LauncherFailed(125, "fatal: not a git repository\n") {
		t.Fatal("exit 125 without the marker must not count as a launcher failure")
	}
	// The marker alone (a child printing the same words) is not
	// a launcher failure either.
	if LauncherFailed(1, "musebridge-launcher: something\n") {
		t.Fatal("marker without exit 125 must not count as a launcher failure")
	}
	// Both together are a launcher failure.
	if !LauncherFailed(125, "musebridge-launcher: CreateProcess: file not found\n") {
		t.Fatal("exit 125 plus the marker line must count as a launcher failure")
	}
	// The marker must start a line: mid-line text does not count.
	if LauncherFailed(125, "note: musebridge-launcher: not at line start\n") {
		t.Fatal("a marker that does not start a line must not count")
	}
}

func TestValidateInvocation(t *testing.T) {
	root := `D:\Workspace\Muse`
	cwd := `D:\Workspace\Muse\proj`
	// Plain direct calls pass.
	if err := ValidateInvocation(root, cwd, "git", []string{"status"}); err != nil {
		t.Fatalf("plain call rejected: %v", err)
	}
	// The gateway's own script-file invocations pass.
	if err := ValidateInvocation(root, cwd, "powershell.exe",
		[]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", `D:\Workspace\Muse\proj\musebridge-job-1.ps1`}); err != nil {
		t.Fatalf("powershell -File rejected: %v", err)
	}
	if err := ValidateInvocation(root, cwd, "cmd.exe",
		[]string{"/d", "/c", `D:\Workspace\Muse\proj\musebridge-job-1.bat`}); err != nil {
		t.Fatalf("cmd /c file rejected: %v", err)
	}
	// String-command switches are refused, in any casing.
	for _, a := range [][]string{{"-Command", "git status"}, {"-c", "x"}, {"/c", "x"}, {"-EncodedCommand", "eG8="}} {
		if err := ValidateInvocation(root, cwd, "powershell.exe", a); err == nil {
			t.Fatalf("banned switch %q passed", a[0])
		}
	}
	// -File and /c with a path outside the working directory are refused.
	if err := ValidateInvocation(root, cwd, "powershell.exe",
		[]string{"-File", `D:\Workspace\Muse\other\x.ps1`}); err == nil {
		t.Fatal("-File outside cwd passed")
	}
	if err := ValidateInvocation(root, cwd, "cmd.exe",
		[]string{"/c", `C:\Windows\Temp\x.bat`}); err == nil {
		t.Fatal("/c with a file outside cwd passed")
	}
	// A working directory outside the root is refused.
	if err := ValidateInvocation(root, `C:\Windows`, "git", nil); err == nil {
		t.Fatal("cwd outside root passed")
	}
	// An empty program is refused.
	if err := ValidateInvocation(root, cwd, "", nil); err == nil {
		t.Fatal("empty program passed")
	}
}
