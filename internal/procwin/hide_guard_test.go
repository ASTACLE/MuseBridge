package procwin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The gateway is a GUI process with no console. Every console
// child it spawns without CREATE_NO_WINDOW flashes a black
// window on the user's desktop (exec_diff.go git snapshots did
// this 6x per exec job, 2026-12-13). Guard: every exec.Command
// in non-test source must hide the window nearby — procwin.Hide
// (console child: CREATE_NO_WINDOW + SW_HIDE), procwin.NoConsole
// (GUI child such as the stable launcher starting musebridge.exe:
// CREATE_NO_WINDOW only, so the app's main window still shows),
// or an explicit HideWindow SysProcAttr. NoConsole is not an
// exemption: it sets the same CREATE_NO_WINDOW flag, it only
// drops the SW_HIDE that would start a GUI app invisible.
func TestEveryExecCommandHidesWindow(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			name := info.Name()
			if name == "node_modules" || name == ".git" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "exec.Command") {
				continue
			}
			end := i + 16
			if end > len(lines) {
				end = len(lines)
			}
			window := strings.Join(lines[i:end], "\n")
			if !strings.Contains(window, "procwin.Hide(") &&
				!strings.Contains(window, "procwin.NoConsole(") &&
				!strings.Contains(window, "HideWindow: true") {
				t.Errorf("%s:%d: exec.Command without window hiding nearby: %s",
					path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Script layer guard (2026-12-14 black window recurrence): the Go
// guard above cannot see PowerShell. deploy.ps1 registered a
// scheduled task whose action was cmd.exe /c powershell.exe — in
// the interactive session Windows allocates a visible console
// before -WindowStyle Hidden applies, so every detached deploy
// popped a black cmd window. Rules for scripts/**/*.ps1:
//   - scheduled-task action must never be cmd/powershell
//     directly; console payloads go through conhost --headless
//     (or a GUI exe / wscript), which creates no window at all;
//   - no cmd.exe /c redirection shells anywhere;
//   - Start-Process of a console program needs -WindowStyle
//     Hidden on the line, conhost needs --headless nearby.
// dev.ps1 is the one intentional visible-console script (local
// dev servers the user watches); it is allowlisted by name.
func TestScriptsNeverFlashConsole(t *testing.T) {
	root := filepath.Join("..", "..", "scripts")
	taskConsole := regexp.MustCompile(`(?i)New-ScheduledTaskAction\s+-Execute\s+"?(cmd|powershell|pwsh)(\.exe)?"?(\s|$)`)
	cmdShell := regexp.MustCompile(`(?i)\bcmd(\.exe)?\s+/c\b`)
	startConsole := regexp.MustCompile(`(?i)Start-Process\s+(-FilePath\s+)?"?(powershell|pwsh|cmd)(\.exe)?"?(\s|$)`)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".ps1") {
			return nil
		}
		if filepath.Base(path) == "dev.ps1" {
			return nil // intentional visible dev consoles
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			code := line
			if idx := strings.Index(code, "#"); idx >= 0 {
				// crude comment strip; strings with # in scripts
				// here are paths/args, rules below key on verbs
				if !strings.Contains(code[:idx], `"`) {
					code = code[:idx]
				}
			}
			if taskConsole.MatchString(code) {
				t.Errorf("%s:%d: scheduled-task action is a console program (black window); use conhost --headless: %s",
					path, i+1, strings.TrimSpace(line))
			}
			if cmdShell.MatchString(code) {
				t.Errorf("%s:%d: cmd /c shell in script (black window); log inside PowerShell instead: %s",
					path, i+1, strings.TrimSpace(line))
			}
			if startConsole.MatchString(code) &&
				!strings.Contains(code, "-WindowStyle Hidden") {
				t.Errorf("%s:%d: Start-Process console program without -WindowStyle Hidden: %s",
					path, i+1, strings.TrimSpace(line))
			}
			if strings.Contains(code, "conhost") {
				start := i - 2
				if start < 0 {
					start = 0
				}
				end := i + 4
				if end > len(lines) {
					end = len(lines)
				}
				if !strings.Contains(strings.Join(lines[start:end], "\n"), "--headless") {
					t.Errorf("%s:%d: conhost without --headless nearby: %s",
						path, i+1, strings.TrimSpace(line))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
