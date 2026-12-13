//go:build windows

package onboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

const mcpLocalPort = "127.0.0.1:3050"

func mcpReachable() bool {
	conn, err := net.DialTimeout("tcp", mcpLocalPort, 800*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// InstallerDir is the shipped installer folder (portable Node/npm
// + uv only, no tools). Legacy bundle folder is accepted so old
// packages keep working during upgrade.
func InstallerDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	for _, name := range []string{"installer", "1mcp"} {
		dir := filepath.Join(filepath.Dir(exe), name)
		if _, err := os.Stat(filepath.Join(dir, "node.exe")); err == nil {
			return dir
		}
	}
	return ""
}
func BundleDir() string { return InstallerDir() }

var (
	ensureMu   sync.Mutex
	lastEnsure time.Time
	installMu  sync.Mutex
)

// EnsureMCPAt: existing external 1MCP wins. Otherwise first
// initialization pulls latest into the managed runtime, starts
// it, and schedules the daily auto-update check.
func EnsureMCPAt(dataDir, workspace string) bool {
	if mcpReachable() {
		go maybeAutoUpdate(dataDir, workspace)
		return true
	}
	ensureMu.Lock()
	if time.Since(lastEnsure) < time.Minute {
		ensureMu.Unlock()
		return false
	}
	lastEnsure = time.Now()
	ensureMu.Unlock()
	go func() {
		if err := InstallOrUpdate(dataDir, workspace, false); err != nil {
			return
		}
		startManagedMCP(dataDir, workspace)
	}()
	return false
}
func EnsureMCP(workspace string) bool { return EnsureMCPAt(defaultDataDir(), workspace) }
func defaultDataDir() string {
	if d := os.Getenv("APPDATA"); d != "" {
		return filepath.Join(d, "MuseBridge")
	}
	return filepath.Join(os.TempDir(), "MuseBridge")
}

func maybeAutoUpdate(dataDir, workspace string) {
	st := LoadInstallerState(dataDir)
	if !st.Managed || !UpdateDue(st, time.Now()) {
		return
	}
	_ = InstallOrUpdate(dataDir, workspace, true)
}

// InstallOrUpdate installs into a staging folder, verifies every
// entry point, then swaps it in keeping the previous runtime for
// rollback. A running managed 1MCP keeps the old files until next
// start if Windows locks them; status says so plainly.
func InstallOrUpdate(dataDir, workspace string, update bool) error {
	installMu.Lock()
	defer installMu.Unlock()
	installer := InstallerDir()
	if installer == "" {
		return setInstallerError(dataDir, "没找到自带安装器文件夹")
	}
	runtime := RuntimeDir(dataDir)
	if !update {
		// A downloaded update left in runtime-next (old runtime was
		// busy) must take effect on next start, not sit forever.
		if next := runtime + "-next"; RuntimeReady(next) {
			prev := runtime + "-prev"
			_ = os.RemoveAll(prev)
			if _, err := os.Stat(runtime); err != nil || os.Rename(runtime, prev) == nil {
				_ = os.Rename(next, runtime)
			}
		}
		if RuntimeReady(runtime) {
			return nil
		}
	}
	st := LoadInstallerState(dataDir)
	st.Managed = true
	if update {
		st.Status = "updating"
		st.Message = "正在拉取最新版 1MCP 和工具"
	} else {
		st.Status = "installing"
		st.Message = "第一次初始化：正在拉取最新版 1MCP 和工具"
	}
	st.LastCheck = time.Now().Format(time.RFC3339)
	_ = SaveInstallerState(dataDir, st)
	staging := runtime + "-next"
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return setInstallerError(dataDir, err.Error())
	}
	pkg := map[string]any{"name": "musebridge-managed-1mcp", "version": "1.0.0", "private": true}
	data, _ := json.Marshal(pkg)
	_ = os.WriteFile(filepath.Join(staging, "package.json"), data, 0o600)
	args := append([]string{"install", "--omit=dev", "--no-audit", "--no-fund"}, NodePackages...)
	var cmd *exec.Cmd
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	// Shipped installer carries npm itself (npm/package/bin/npm-cli.js)
	// run by the portable node.exe; there is no npm.cmd shim. A clean
	// PC without system Node must still initialize (v0.4.43/44 bug).
	node := filepath.Join(installer, "node.exe")
	npmCli := filepath.Join(installer, "npm", "package", "bin", "npm-cli.js")
	if _, err := os.Stat(node); err == nil {
		if _, err := os.Stat(npmCli); err == nil {
			cmd = exec.CommandContext(ctx, node, append([]string{npmCli}, args...)...)
		}
	}
	if cmd == nil {
		if p, err := exec.LookPath("npm.cmd"); err == nil {
			cmd = exec.CommandContext(ctx, "cmd.exe", append([]string{"/c", p}, args...)...)
		} else {
			return setInstallerError(dataDir, "安装器里没有 npm，拉不了最新工具")
		}
	}
	cmd.Dir = staging
	procwin.Hide(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return setInstallerError(dataDir, "拉取失败："+tail(string(out)))
	}
	if !RuntimeReady(staging) {
		return setInstallerError(dataDir, "拉取不完整，工具入口缺失，已保留旧版")
	}
	prev := runtime + "-prev"
	_ = os.RemoveAll(prev)
	pending := false
	if _, err := os.Stat(runtime); err == nil {
		if err := os.Rename(runtime, prev); err != nil {
			pending = true
		}
	}
	if !pending {
		if err := os.Rename(staging, runtime); err != nil {
			_ = os.Rename(prev, runtime)
			return setInstallerError(dataDir, "切换新版失败，已保留旧版："+err.Error())
		}
	}
	st = LoadInstallerState(dataDir)
	st.Managed = true
	st.Status = "ready"
	st.LastUpdate = time.Now().Format(time.RFC3339)
	st.Versions = InstalledVersions(runtime)
	if pending {
		st.Message = "新版已下载，1MCP 正在运行，下次启动生效"
	} else {
		st.Message = "最新版已就绪"
	}
	_ = SaveInstallerState(dataDir, st)
	return writeMCPConfig(dataDir, workspace)
}
func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		return s[len(s)-500:]
	}
	return s
}
func setInstallerError(dataDir, msg string) error {
	st := LoadInstallerState(dataDir)
	st.Status = "error"
	st.Message = msg
	_ = SaveInstallerState(dataDir, st)
	return fmt.Errorf("%s", msg)
}

func startManagedMCP(dataDir, workspace string) bool {
	installer := InstallerDir()
	runtime := RuntimeDir(dataDir)
	if installer == "" || !RuntimeReady(runtime) {
		return false
	}
	if err := writeMCPConfig(dataDir, workspace); err != nil {
		return false
	}
	node := filepath.Join(installer, "node.exe")
	cli := filepath.Join(runtime, "node_modules", "@1mcp", "agent", "dist", "index.js")
	cmd := exec.Command(node, cli, "serve", "--host", "127.0.0.1", "--port", "3050")
	cmd.Dir = runtime
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000200 | 0x08000000}
	if err := cmd.Start(); err != nil {
		return false
	}
	for i := 0; i < 30; i++ {
		if mcpReachable() {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

func writeMCPConfig(dataDir, workspace string) error {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return fmt.Errorf("APPDATA not set")
	}
	dir := filepath.Join(appData, "1mcp")
	path := filepath.Join(dir, "mcp.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cfg := MCPConfig(RuntimeDir(dataDir), InstallerDir(), workspace)
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, data, 0o600)
}

// StartInstallerUpdate is the Tools page manual update/reinstall.
func StartInstallerUpdate(dataDir, workspace string) InstallerState {
	go func() { _ = InstallOrUpdate(dataDir, workspace, true) }()
	st := LoadInstallerState(dataDir)
	st.Status = "updating"
	st.Message = "正在拉取最新版 1MCP 和工具"
	return st
}
