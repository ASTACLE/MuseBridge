//go:build windows

package onboard

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps helper console programs (tailscale.exe,
// reg.exe) from flashing a black window on every status poll.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
