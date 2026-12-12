//go:build windows

package exec

import "testing"

// ValidateInvocation cases use real Windows paths.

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
