//go:build !windows

package exec

import (
	"errors"
	"io"
)

// Run is unavailable off Windows: there is no Job Object anywhere
// else, and the gateway must refuse execution rather than silently
// run a bare command.
func Run(root, cwd string, program string, args []string, stdout, stderr io.Writer) (int, error) {
	return RunSandboxed(root, cwd, program, args, stdout, stderr, SandboxOptions{})
}

func RunSandboxed(root, cwd string, program string, args []string, stdout, stderr io.Writer, opts SandboxOptions) (int, error) {
	writeSandboxStatus(opts.StatusFile, SandboxStatus{
		Enabled: opts.Enabled, Level: "unavailable",
		Degraded: "此平台没有 Windows 受限令牌/作业对象，沙箱不可用",
	})
	return 0, errors.New("process runner is not available on this platform")
}
