// Command musebridge-launch is the stable-path launcher: the one
// executable the MuseBridge-Launch scheduled task (and any
// shortcut) points at forever. It lives at a fixed path
// (<deploy root>\release\musebridge-launch.exe) and reads the
// current.json pointer deploy.ps1 maintains, so deploying a new
// version never requires repointing the task at a versioned
// directory again (that repoint needed admin when the task was
// admin-owned and silently revived the old release when denied).
//
// Pointer schema (written by scripts/deploy.ps1 only after the
// new version passes its health check):
//
//	{"version":"v0.7.10","dir":"<release dir>","prev":"<prev dir>","at":...}
//
// Launch order: -dir override (deploy's trial launch of a
// not-yet-pointed-at release), pointer dir, -prev override /
// pointer prev, then a musebridge.exe sitting beside this
// launcher (flat zip/Setup install with no pointer). A candidate
// that is missing or exits non-zero within the grace period
// falls through to the next; a candidate still running after the
// grace period, or exiting 0 inside it (single-instance app
// handing off to the running copy), counts as launched and this
// launcher exits, leaving the app detached.
//
// Pointer-derived dirs must stay under the pointer file's own
// directory (or an -allow-root), so a tampered pointer cannot
// aim the task at an arbitrary program. Explicit -dir/-prev are
// trusted as-is: whoever can pass them can already run code.
//
// Built with -H windowsgui (scripts/build.ps1) and never via
// cmd/powershell, so no console window ever appears. Every
// decision is appended to launcher.log beside the pointer file
// (or -log); logging failure never blocks a launch.
//
// Not to confuse with cmd/launcher (musebridge-launcher.exe),
// the sandbox process runner the gateway starts per job.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

const appExeName = "musebridge.exe"

type pointer struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	Prev    string `json:"prev"`
	At      int64  `json:"at"`
}

type candidate struct {
	dir    string // directory holding appExeName
	source string // where it came from, for the log
}

type options struct {
	pointerPath string
	dirOverride string
	prevDir     string
	allowRoots  []string
	grace       time.Duration
	logPath     string
	exeDir      string // this launcher's own directory
}

// starter starts exe in dir and returns a channel that receives
// the child's exit error. Injected so tests never spawn the app.
type starter func(exe, dir string) (<-chan error, error)

func execStarter(exe, dir string) (<-chan error, error) {
	cmd := exec.Command(exe)
	// GUI child: CREATE_NO_WINDOW so no console can flash, but
	// not procwin.Hide — its SW_HIDE could start the app's main
	// window invisible.
	procwin.NoConsole(cmd)
	cmd.Dir = dir
	// No inherited console handles: the app is a windowsgui
	// binary and writes its own log file.
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return done, nil
}

func main() {
	var opts options
	var allowRoots string
	fs := flag.NewFlagSet("musebridge-launch", flag.ContinueOnError)
	fs.StringVar(&opts.pointerPath, "pointer", "",
		"current.json path (default: $MUSEBRIDGE_CURRENT_JSON, else beside this exe, else its parent dir)")
	fs.StringVar(&opts.dirOverride, "dir", "",
		"launch this release dir first (deploy trial launch; pointer untouched)")
	fs.StringVar(&opts.prevDir, "prev", "",
		"fallback release dir if the first candidate fails")
	fs.StringVar(&allowRoots, "allow-root", "",
		"extra root(s) pointer dirs may live under, comma-separated")
	fs.DurationVar(&opts.grace, "grace", 3*time.Second,
		"how long a candidate must survive (or exit 0) to count as launched")
	fs.StringVar(&opts.logPath, "log", "",
		"launcher log path (default: launcher.log beside the pointer file)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "musebridge-launch: %v\n", err)
		os.Exit(2)
	}
	if allowRoots != "" {
		opts.allowRoots = strings.Split(allowRoots, ",")
	}
	if exe, err := os.Executable(); err == nil {
		opts.exeDir = filepath.Dir(exe)
	}
	os.Exit(run(opts, execStarter))
}

func run(opts options, start starter) int {
	log := newLogger(opts)
	candidates, notes := resolveCandidates(opts)
	for _, n := range notes {
		log(n)
	}
	if len(candidates) == 0 {
		log("no launch candidate found; nothing started")
		return 1
	}
	for _, c := range candidates {
		exe := filepath.Join(c.dir, appExeName)
		if _, err := os.Stat(exe); err != nil {
			log(fmt.Sprintf("skip %s (%s): %v", exe, c.source, err))
			continue
		}
		done, err := start(exe, c.dir)
		if err != nil {
			log(fmt.Sprintf("start %s (%s) failed: %v; trying next candidate", exe, c.source, err))
			continue
		}
		select {
		case err := <-done:
			if err == nil {
				log(fmt.Sprintf("launched %s (%s); exited 0 within grace (already running?)", exe, c.source))
				return 0
			}
			log(fmt.Sprintf("%s (%s) exited within grace: %v; falling back", exe, c.source, err))
		case <-time.After(opts.grace):
			log(fmt.Sprintf("launched %s (%s); still running after %s", exe, c.source, opts.grace))
			return 0
		}
	}
	log("all candidates failed; nothing started")
	return 1
}

// resolveCandidates builds the launch order. Notes explain every
// rejection so the log alone answers "why did it start that?".
func resolveCandidates(opts options) ([]candidate, []string) {
	var out []candidate
	var notes []string
	seen := map[string]bool{}
	add := func(dir, source string) {
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			notes = append(notes, fmt.Sprintf("ignore %s dir %q: %v", source, dir, err))
			return
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, candidate{dir: abs, source: source})
	}

	add(opts.dirOverride, "-dir override")

	pointerPath := findPointer(opts)
	var ptr *pointer
	if pointerPath != "" {
		p, err := readPointer(pointerPath)
		if err != nil {
			notes = append(notes, fmt.Sprintf("pointer %s unreadable: %v", pointerPath, err))
		} else {
			ptr = p
			notes = append(notes, fmt.Sprintf("pointer %s: version=%s dir=%s prev=%s",
				pointerPath, p.Version, p.Dir, p.Prev))
		}
	} else {
		notes = append(notes, "no current.json pointer found")
	}

	if ptr != nil {
		roots := append([]string{filepath.Dir(pointerPath)}, opts.allowRoots...)
		addPointerDir := func(dir, source string) {
			if dir == "" {
				return
			}
			if !underAnyRoot(dir, roots) {
				notes = append(notes, fmt.Sprintf(
					"reject %s %q: outside pointer dir and -allow-root", source, dir))
				return
			}
			add(dir, source)
		}
		// Order: pointer current, explicit -prev, pointer prev.
		addPointerDir(ptr.Dir, "pointer dir")
		add(opts.prevDir, "-prev override")
		addPointerDir(ptr.Prev, "pointer prev")
	} else {
		add(opts.prevDir, "-prev override")
	}
	// Flat install (zip/Setup): app beside this launcher.
	add(opts.exeDir, "beside launcher")
	return out, notes
}

func findPointer(opts options) string {
	if opts.pointerPath != "" {
		return opts.pointerPath
	}
	if env := os.Getenv("MUSEBRIDGE_CURRENT_JSON"); env != "" {
		return env
	}
	// Release-root placement: pointer is one level up, in the
	// deploy root. Flat placement: beside the launcher.
	for _, dir := range []string{opts.exeDir, filepath.Dir(opts.exeDir)} {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "current.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func readPointer(path string) (*pointer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p pointer
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Dir == "" && p.Prev == "" {
		return nil, fmt.Errorf("pointer has neither dir nor prev")
	}
	return &p, nil
}

func underAnyRoot(dir string, roots []string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	for _, root := range roots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		r = filepath.Clean(r)
		if strings.EqualFold(abs, r) ||
			strings.HasPrefix(strings.ToLower(abs), strings.ToLower(r)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func newLogger(opts options) func(string) {
	path := opts.logPath
	if path == "" {
		if p := findPointer(opts); p != "" {
			path = filepath.Join(filepath.Dir(p), "launcher.log")
		} else if opts.exeDir != "" {
			path = filepath.Join(opts.exeDir, "launcher.log")
		}
	}
	return func(msg string) {
		line := time.Now().Format("2006-01-02 15:04:05") + " musebridge-launch: " + msg + "\n"
		fmt.Fprint(os.Stderr, line)
		if path == "" {
			return
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
}
