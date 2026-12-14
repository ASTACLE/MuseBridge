// Command musebridge-launcher is the process runner. With
// --sandbox it runs the child under a restricted token + job UI
// limits and writes an honest status file (see internal/exec).
// The gateway starts it directly; it starts one child process
// inside a Job Object and forwards the child's output byte for
// byte. It does nothing else: no network, no files, no 1MCP, no
// token material, no input besides argv.
//
// Usage:
// musebridge-launcher.exe --root <job root> --cwd <working dir>
// -- <program> <args...>
//
// It exits with the child's exit code. When it cannot start the
// child at all, it writes one line starting with
// "musebridge-launcher: " to stderr and exits 125.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/exec"
)

func main() {
	fs := flag.NewFlagSet("musebridge-launcher", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	root := fs.String("root", "", "this job's authorized root (absolute path)")
	cwd := fs.String("cwd", "", "working directory (absolute path, inside root)")
	sandbox := fs.Bool("sandbox", false, "restricted token + job UI limits")
	netAllow := fs.String("net-allow", "", "comma-separated egress allowlist (recorded; see sandbox status)")
	statusFile := fs.String("sandbox-status", "", "write sandbox status JSON here")
	if err := fs.Parse(os.Args[1:]); err != nil {
		fail(fmt.Sprintf("bad flags: %v", err))
	}
	// flag stops at the "--" separator and drops it, so what
	// remains is the program plus its arguments, untouched.
	rest := fs.Args()
	if len(rest) == 0 {
		fail("usage: musebridge-launcher.exe --root <root> --cwd <dir> -- <program> <args...>")
	}
	program, args := rest[0], rest[1:]
	if err := exec.ValidateInvocation(*root, *cwd, program, args); err != nil {
		fail(err.Error())
	}
	var allow []string
	if *netAllow != "" {
		allow = strings.Split(*netAllow, ",")
	}
	code, err := exec.RunSandboxed(*root, *cwd, program, args, os.Stdout, os.Stderr,
		exec.SandboxOptions{Enabled: *sandbox, NetAllow: allow, StatusFile: *statusFile})
	if err != nil {
		fail(err.Error())
	}
	os.Exit(code)
}

// fail prints the marker line and exits 125. The marker must be the
// first thing on its line, and nothing else is written to stderr
// by this program.
func fail(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "launcher failed"
	}
	fmt.Fprintf(os.Stderr, "%s%s\n", exec.MarkerPrefix, msg)
	os.Exit(exec.ExitLauncherFailed)
}
