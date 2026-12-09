//go:build !windows

package onboard

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
