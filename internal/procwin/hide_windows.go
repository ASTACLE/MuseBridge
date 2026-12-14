//go:build windows

package procwin

import (
	"os/exec"
	"syscall"
)

// createNoWindow is CREATE_NO_WINDOW: the child gets no console
// window. For a console child that is what stops the black-window
// flash; for a GUI child it is a no-op for its own windows.
const createNoWindow = 0x08000000

// Hide prevents a console window flash for console child
// processes spawned from the GUI process. HideWindow additionally
// asks for SW_HIDE startup state, which is right for a console
// child but wrong for a GUI child whose main window must show —
// use NoConsole for those.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// NoConsole starts a GUI child (the stable launcher starting
// musebridge.exe) with CREATE_NO_WINDOW only: no console is ever
// allocated for it, but its window show state is untouched, so
// the app's main window appears exactly as if double-clicked.
// Hide would pass SW_HIDE and could start the app invisible.
func NoConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
