//go:build !windows

package procwin

import "os/exec"

func Hide(cmd *exec.Cmd) {}

// NoConsole is the GUI-child counterpart of Hide; see
// hide_windows.go. No console windows exist off Windows.
func NoConsole(cmd *exec.Cmd) {}
