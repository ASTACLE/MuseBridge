//go:build windows

package gateway

import (
	"os/exec"
	"syscall"
)

// hideWindow prevents a console window flash for child processes
// (git/cmdkey) spawned from the GUI process.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
