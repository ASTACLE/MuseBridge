//go:build windows

package onboard

import (
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Autostart uses the per-user Run key via reg.exe: no admin
// rights, no new dependency, and the user can see/remove it in
// Task Manager's Startup tab.
const runKeyPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
const runValueName = "MuseBridge"

func reg(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "reg", args...)
	procwin.Hide(cmd)
	return cmd.Run()
}

func AutostartEnabled() bool {
	return reg("query", runKeyPath, "/v", runValueName) == nil
}

func SetAutostart(enabled bool) error {
	if !enabled {
		_ = reg("delete", runKeyPath, "/v", runValueName, "/f")
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return reg("add", runKeyPath, "/v", runValueName, "/t", "REG_SZ",
		"/d", fmt.Sprintf("%q", exe), "/f")
}
