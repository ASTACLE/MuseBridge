//go:build windows

package onboard

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// The release package bundles a slim 1MCP (agent + filesystem
// server + node runtime) in a 1mcp/ folder next to the exe, so a
// fresh user needs no manual install. EnsureMCP starts it when
// nothing answers on the local 1MCP port; an existing 1MCP setup
// (like a developer's) is left untouched.

const mcpLocalPort = "127.0.0.1:3050"

func mcpReachable() bool {
	conn, err := net.DialTimeout("tcp", mcpLocalPort, 800*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// BundleDir is the bundled 1MCP folder, "" when not packaged.
func BundleDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(exe), "1mcp")
	if _, err := os.Stat(filepath.Join(dir, "node.exe")); err != nil {
		return ""
	}
	return dir
}

// EnsureMCP starts the bundled 1MCP if the local port is silent.
// workspace is the directory the filesystem server may access.
// Returns true when 1MCP answers (already running or just started).
var (
	ensureMu   sync.Mutex
	lastEnsure time.Time
)

// EnsureMCP never blocks the caller: when 1MCP is silent it kicks
// off the bundled start in the background (at most once a minute)
// and returns current reachability, so status polls stay fast.
func EnsureMCP(workspace string) bool {
	if mcpReachable() {
		return true
	}
	ensureMu.Lock()
	if time.Since(lastEnsure) < time.Minute {
		ensureMu.Unlock()
		return false
	}
	lastEnsure = time.Now()
	ensureMu.Unlock()
	go startBundledMCP(workspace)
	return false
}

func startBundledMCP(workspace string) bool {
	bundle := BundleDir()
	if bundle == "" {
		return false
	}
	if err := writeMCPConfig(bundle, workspace); err != nil {
		return false
	}
	node := filepath.Join(bundle, "node.exe")
	cli := filepath.Join(bundle, "node_modules", "@1mcp", "agent", "dist", "index.js")
	if _, err := os.Stat(cli); err != nil {
		// Fall back to the .bin shim layout.
		cli = filepath.Join(bundle, "node_modules", ".bin", "1mcp.cmd")
	}
	cmd := exec.Command(node, cli, "serve", "--host", "127.0.0.1", "--port", "3050")
	cmd.Dir = bundle
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000200 | 0x08000000} // new process group + CREATE_NO_WINDOW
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

// writeMCPConfig presets %APPDATA%\1mcp\mcp.json with only the
// filesystem server, and only when no config exists yet.
func writeMCPConfig(bundle, workspace string) error {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return fmt.Errorf("APPDATA not set")
	}
	dir := filepath.Join(appData, "1mcp")
	path := filepath.Join(dir, "mcp.json")
	if _, err := os.Stat(path); err == nil {
		return nil // existing setup wins
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"files": map[string]any{
				"command": filepath.Join(bundle, "node.exe"),
				"args": []string{
					filepath.Join(bundle, "node_modules", "@modelcontextprotocol",
						"server-filesystem", "dist", "index.js"),
					workspace,
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, data, 0o600)
}
