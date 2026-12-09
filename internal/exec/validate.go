// Invocation validation and the launcher failure protocol.
//
// ValidateInvocation checks one launcher invocation the way the
// launcher itself checks it on arrival: root and cwd are absolute
// with cwd inside root, the program is named, and no banned
// string-command switch appears in the arguments — except
// powershell -File <a .ps1 under cwd> and cmd /c <a .bat/.cmd
// under cwd>, which are the gateway's own script-file invocations
// (the command lives in that file, it is not re-parsed from the
// command line). Both the gateway (400 before submit) and the
// launcher (exit 125) enforce this.
//
// LauncherFailed reports whether an exit code plus captured stderr
// mean the launcher itself failed. This is the launcher protocol,
// not a sandbox: the sandbox was cut on 2026-12-08, the launcher
// stayed as the plain process runner.
package exec

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ExitLauncherFailed is the exit code the launcher uses when it
// cannot start the child at all. It collides with a child that
// exits 125 on its own, so the gateway must ALSO see the marker
// line in stderr before calling it a launcher failure
// (LauncherFailed checks both).
const ExitLauncherFailed = 125

// MarkerPrefix starts the one stderr line the launcher writes when
// it fails to start the child. The launcher writes nothing of its
// own to stderr once the child is running, so this line can only
// mean "the launcher failed".
const MarkerPrefix = "musebridge-launcher: "

// LauncherFailed reports whether an exit code plus captured stderr
// mean the launcher itself failed: exit 125 AND a stderr line
// starting with the marker. Exit 125 alone is the child exiting
// 125; the marker alone (a child that prints the same words) is
// not a launcher failure either.
func LauncherFailed(exitCode int, stderrText string) bool {
	if exitCode != ExitLauncherFailed {
		return false
	}
	for _, line := range strings.Split(stderrText, "\n") {
		if strings.HasPrefix(strings.TrimRight(line, "\r"), MarkerPrefix) {
			return true
		}
	}
	return false
}

// bannedSwitches are the argv tokens that turn a string into a
// command: cmd /c, powershell -Command / -c / -EncodedCommand.
// They are refused outright, except for the two gateway-built
// invocations below, where the "command" is a script FILE the
// gateway wrote inside the working directory — a file path, not a
// command string.
func bannedSwitch(tok string) bool {
	switch strings.ToLower(tok) {
	case "/c", "-c", "-command", "-encodedcommand", "-enc":
		return true
	}
	return false
}

// isScriptUnder reports whether path is an absolute path to a file
// with one of the given extensions inside dir.
func isScriptUnder(path, dir string, exts ...string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	clean := filepath.Clean(path)
	base := strings.ToLower(filepath.Clean(dir))
	here := strings.ToLower(clean)
	if here != base && !strings.HasPrefix(here, base+string(filepath.Separator)) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(clean))
	for _, e := range exts {
		if ext == e {
			return true
		}
	}
	return false
}

// insideDir reports whether abs sits inside dir (case-insensitive,
// Windows paths).
func insideDir(abs, dir string) bool {
	abs = strings.ToLower(filepath.Clean(abs))
	dir = strings.ToLower(filepath.Clean(dir))
	return abs == dir || strings.HasPrefix(abs, dir+string(filepath.Separator))
}

// ValidateInvocation checks one launcher invocation the way the
// launcher itself checks it on arrival: root and cwd are absolute
// with cwd inside root, the program is named, and no banned
// string-command switch appears in the arguments — except
// powershell -File <a .ps1 under cwd> and cmd /c <a .bat/.cmd
// under cwd>, which are the gateway's own script-file invocations
// (the command lives in that file, it is not re-parsed from the
// command line). Both the gateway (400 before submit) and the
// launcher (exit 125) enforce this.
func ValidateInvocation(root, cwd, program string, args []string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("root %q must be an absolute path", root)
	}
	if !filepath.IsAbs(cwd) {
		return fmt.Errorf("working directory %q must be an absolute path", cwd)
	}
	if !insideDir(cwd, root) {
		return fmt.Errorf("working directory %q is outside the job root %q", cwd, root)
	}
	if strings.TrimSpace(program) == "" {
		return fmt.Errorf("program is required")
	}
	if bannedSwitch(program) {
		return fmt.Errorf("program %q is a string-command switch, not a program", program)
	}
	for i, a := range args {
		switch strings.ToLower(a) {
		case "/c":
			// Only the gateway's own batch-file invocation:
			// cmd /c <a .bat/.cmd file under cwd>.
			if i+1 < len(args) && isScriptUnder(args[i+1], cwd, ".bat", ".cmd") {
				continue
			}
			return fmt.Errorf("argument %q would run a string as a command", a)
		case "-file":
			// Only the gateway's own script-file invocation:
			// powershell -File <a .ps1 file under cwd>.
			if i+1 < len(args) && isScriptUnder(args[i+1], cwd, ".ps1") {
				continue
			}
			return fmt.Errorf("-File needs a .ps1 file inside the working directory")
		default:
			if bannedSwitch(a) {
				return fmt.Errorf("argument %q would run a string as a command", a)
			}
		}
	}
	return nil
}
