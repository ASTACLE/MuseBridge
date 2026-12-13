//go:build windows

package onboard

import (
	"context"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"os/exec"
	"sync"
	"time"
)

// 1MCP upgrade state, polled by the config page.
var (
	upgradeMu    sync.Mutex
	upgradeState = "idle" // idle | running | ok | error: ...
)

func UpgradeState() string {
	upgradeMu.Lock()
	defer upgradeMu.Unlock()
	return upgradeState
}

// StartUpgradeMCP updates the bundled 1MCP packages in the
// background (npm update in the bundle folder). Needs a system
// npm; without one it reports plainly instead of pretending.
func StartUpgradeMCP() string {
	upgradeMu.Lock()
	if upgradeState == "running" {
		upgradeMu.Unlock()
		return "running"
	}
	upgradeState = "running"
	upgradeMu.Unlock()
	go func() {
		set := func(s string) {
			upgradeMu.Lock()
			upgradeState = s
			upgradeMu.Unlock()
		}
		bundle := InstallerDir()
		if bundle == "" {
			set("error: 没找到打包的 1MCP 文件夹")
			return
		}
		npm, err := exec.LookPath("npm.cmd")
		if err != nil {
			npm, err = exec.LookPath("npm")
			if err != nil {
				set("error: 这台电脑没装 npm，升级不了")
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, npm, "update", "--omit=dev", "--no-audit", "--no-fund")
		cmd.Dir = bundle
		procwin.Hide(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			set("error: " + err.Error() + " " + string(out))
			return
		}
		set("ok")
	}()
	return "running"
}
