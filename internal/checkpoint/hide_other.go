//go:build !windows

package checkpoint

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
