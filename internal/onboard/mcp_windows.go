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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

// mcpLocalPort is the embedded instance's internal loopback
// address. External 1MCP instances (3050, scheduled tasks) are
// never adopted.
var mcpLocalPort = "127.0.0.1:" + strconv.Itoa(config.ManagedMCPPort)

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

var installMu sync.Mutex

// EnsureMCPAt starts (or keeps) the embedded 1MCP: MuseBridge
// pulls the managed runtime on first initialization, starts it
// as its own child on the internal port, restarts it if it
// crashes, and stops it when MuseBridge quits. An external 1MCP
// already running elsewhere is ignored, never adopted.
func EnsureMCPAt(dataDir, workspace string) bool {
	sup.mu.Lock()
	sup.dataDir, sup.workspace = dataDir, workspace
	alive := sup.cmd != nil && sup.cmd.Process != nil
	if !sup.loop {
		sup.stop = false
		sup.loop = true
		sup.done = make(chan struct{})
		go supLoop(sup.done)
	}
	sup.mu.Unlock()
	if alive {
		go maybeAutoUpdate(dataDir, workspace)
	}
	return alive && mcpReachable()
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
	if err := InstallOrUpdate(dataDir, workspace, true); err == nil {
		restartManagedMCP(dataDir, workspace)
	}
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
	if err := verifyNode(node); err != nil {
		return setInstallerError(dataDir, err.Error())
	}
	if _, err := os.Stat(npmCli); err != nil {
		return setInstallerError(dataDir, "安装器里没有 npm，拉不了最新工具")
	}
	cmd = exec.CommandContext(ctx, node, append([]string{npmCli}, args...)...)
	cmd.Dir = staging
	cmd.Env = append(os.Environ(),
		"PATH="+installer+";"+os.Getenv("PATH"),
		"npm_config_cache="+filepath.Join(dataDir, "components", "npm-cache"),
		"NO_PROXY=127.0.0.1,localhost",
	)
	cmd.Env = append(cmd.Env, proxyEnv()...)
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
		st.Message = "新版已下载，正在重启内部 1MCP 生效"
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

// verifyNode guards against a bundle whose node.exe is not Node
// at all (2026-12-13: the shipped installer carried the pnpm
// binary copied from PATH, so every managed install failed with
// a pnpm spawn error and the external 1MCP stayed load-bearing).
func verifyNode(node string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--version")
	procwin.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("安装器里的 node.exe 跑不起来：%v", err)
	}
	v := strings.TrimSpace(string(out))
	if !strings.HasPrefix(v, "v") {
		return fmt.Errorf("安装器里的 node.exe 不是 Node.js（报的是 %s），请重新打包安装器", v)
	}
	return nil
}

func legacyMCPConfigPath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "1mcp", "mcp.json")
}

// writeMCPConfig merges any existing config (embedded first,
// else the old external setup) into the embedded config: tools
// and switches are preserved, commands are repointed at the
// managed runtime. The source is backed up once.
func writeMCPConfig(dataDir, workspace string) error {
	path := EmbeddedConfigPath(dataDir)
	existing := map[string]any{}
	source := path
	data, err := os.ReadFile(path)
	if err != nil {
		source = legacyMCPConfigPath()
		if source != "" {
			data, err = os.ReadFile(source)
		}
	}
	if err == nil && len(data) > 0 {
		trimmed := strings.TrimPrefix(string(data), "\ufeff")
		if err := json.Unmarshal([]byte(trimmed), &existing); err != nil {
			return fmt.Errorf("现有 1MCP 配置不是合法 JSON，没敢改：%w", err)
		}
		backup := source + ".bak-pre-embedded"
		if _, err := os.Stat(backup); err != nil {
			_ = os.WriteFile(backup, data, 0o600)
		}
	}
	cfg := MergeManagedConfig(existing, RuntimeDir(dataDir), InstallerDir(), workspace)
	out, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(path, out, 0o600)
}

// StartInstallerUpdate is the Tools page manual update/reinstall.
// After a successful pull the embedded instance restarts so the
// new version takes effect immediately.
func StartInstallerUpdate(dataDir, workspace string) InstallerState {
	go func() {
		if err := InstallOrUpdate(dataDir, workspace, true); err == nil {
			restartManagedMCP(dataDir, workspace)
		}
	}()
	st := LoadInstallerState(dataDir)
	st.Status = "updating"
	st.Message = "正在拉取最新版 1MCP 和工具"
	return st
}

// proxyEnv returns HTTPS_PROXY/HTTP_PROXY from the Windows
// Internet Settings when the process environment has none.
// MuseBridge is launched by a scheduled task with no proxy env,
// and direct registry access can hang for minutes on networks
// that need the local proxy (2026-12-13 first embedded install
// sat at "installing" with an empty staging folder).
func proxyEnv() []string {
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("https_proxy") != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	read := func(name string) string {
		cmd := exec.CommandContext(ctx, "reg", "query",
			`HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", name)
		procwin.Hide(cmd)
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		fields := strings.Fields(string(out))
		if len(fields) >= 3 {
			return fields[len(fields)-1]
		}
		return ""
	}
	if read("ProxyEnable") != "0x1" {
		return nil
	}
	server := read("ProxyServer")
	if server == "" {
		return nil
	}
	if i := strings.Index(server, "="); i >= 0 {
		// Per-protocol form: http=host:port;https=host:port
		for _, part := range strings.Split(server, ";") {
			if strings.HasPrefix(part, "https=") {
				server = strings.TrimPrefix(part, "https=")
				break
			}
		}
	}
	if !strings.Contains(server, "://") {
		server = "http://" + server
	}
	return []string{"HTTPS_PROXY=" + server, "HTTP_PROXY=" + server}
}
