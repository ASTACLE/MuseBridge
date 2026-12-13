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

// The release package bundles 1MCP with the full default toolset
// (agent + node tools + node runtime + uv for Python tools) in a
// 1mcp/ folder next to the exe, so a fresh user needs no manual
// install and does not get an empty shell. EnsureMCP starts it when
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
	cli := filepath.Join(bundle, "node_modules", "@1mcp", "agent", "build", "index.js")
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

// writeMCPConfig presets %APPDATA%\1mcp\mcp.json with the full
// default toolset, and only when no config exists yet. Node tools
// run from the bundle; Python tools (git, windows-mcp, serena) are
// auto-installed on first start by the bundled uvx (needs internet
// once), so a fresh PC ends up with the same tools, not an empty
// shell with only the filesystem server.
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
	node := filepath.Join(bundle, "node.exe")
	uvx := filepath.Join(bundle, "uvx.exe")
	nm := func(parts ...string) string {
		return filepath.Join(append([]string{bundle, "node_modules"}, parts...)...)
	}
	server := func(command string, args ...string) map[string]any {
		return map[string]any{"command": command, "args": args, "type": "stdio"}
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"files": server(node,
				nm("@modelcontextprotocol", "server-filesystem", "dist", "index.js"),
				workspace),
			"dc": server(node,
				nm("@wonderwhy-er", "desktop-commander", "dist", "index.js")),
			"ctx7": server(node,
				nm("@upstash", "context7-mcp", "dist", "index.js")),
			"sequential-thinking": server(node,
				nm("@modelcontextprotocol", "server-sequential-thinking", "dist", "index.js")),
			"git":    server(uvx, "--python", "3.13", "mcp-server-git"),
			"win":    server(uvx, "--python", "3.13", "windows-mcp==0.6.9"),
			"serena": server(uvx, "--python", "3.13", "--from",
				"git+https://github.com/oraios/serena", "serena",
				"start-mcp-server", "--context", "desktop-app"),
		},
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, data, 0o600)
}
