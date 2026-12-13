package onboard

import (
	"encoding/json"
	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
	"os"
	"path/filepath"
	"time"
)

// Installer owns the managed 1MCP runtime. MuseBridge ships only
// the installer (portable Node/npm + uv); on first initialization
// it pulls the latest stable 1MCP and default tools from their
// official sources, then keeps them updated in the background.
// Nothing is bundled at build time, so a fresh PC never starts
// with stale tools and an existing external 1MCP is untouched.

var NodePackages = []string{
	"@1mcp/agent@latest",
	"@modelcontextprotocol/server-filesystem@latest",
	"@modelcontextprotocol/server-sequential-thinking@latest",
	"@wonderwhy-er/desktop-commander@latest",
	"@upstash/context7-mcp@latest",
}

type InstallerState struct {
	AutoUpdate bool              `json:"auto_update"`
	Status     string            `json:"status"` // idle|installing|updating|ready|error
	Message    string            `json:"message"`
	LastCheck  string            `json:"last_check,omitempty"`
	LastUpdate string            `json:"last_update,omitempty"`
	Versions   map[string]string `json:"versions,omitempty"`
	Managed    bool              `json:"managed"`
}

func installerStatePath(dataDir string) string {
	return filepath.Join(dataDir, "onemcp-installer.json")
}
func RuntimeDir(dataDir string) string { return filepath.Join(dataDir, "components", "1mcp") }

func LoadInstallerState(dataDir string) InstallerState {
	st := InstallerState{AutoUpdate: true, Status: "idle", Message: "尚未初始化"}
	data, err := os.ReadFile(installerStatePath(dataDir))
	if err != nil {
		return st
	}
	_ = json.Unmarshal(data, &st)
	return st
}
func SaveInstallerState(dataDir string, st InstallerState) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(st, "", "  ")
	return atomicfile.Write(installerStatePath(dataDir), data, 0o600)
}
func UpdateDue(st InstallerState, now time.Time) bool {
	if !st.AutoUpdate {
		return false
	}
	if st.LastCheck == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, st.LastCheck)
	if err != nil {
		return true
	}
	return now.Sub(t) >= 24*time.Hour
}
func InstalledVersions(runtime string) map[string]string {
	out := map[string]string{}
	for _, p := range []string{"@1mcp/agent", "@modelcontextprotocol/server-filesystem", "@modelcontextprotocol/server-sequential-thinking", "@wonderwhy-er/desktop-commander", "@upstash/context7-mcp"} {
		data, err := os.ReadFile(filepath.Join(runtime, "node_modules", filepath.FromSlash(p), "package.json"))
		if err != nil {
			continue
		}
		var m struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &m) == nil && m.Version != "" {
			out[p] = m.Version
		}
	}
	return out
}
func RuntimeReady(runtime string) bool {
	for _, e := range []string{"node_modules/@1mcp/agent/dist/index.js", "node_modules/@modelcontextprotocol/server-filesystem/dist/index.js", "node_modules/@wonderwhy-er/desktop-commander/dist/index.js", "node_modules/@upstash/context7-mcp/dist/index.js", "node_modules/@modelcontextprotocol/server-sequential-thinking/dist/index.js"} {
		if _, err := os.Stat(filepath.Join(runtime, filepath.FromSlash(e))); err != nil {
			return false
		}
	}
	return true
}

// MCPConfig builds the preset config pointing at the managed
// runtime. Python tools use uvx @latest so they refresh on start.
func MCPConfig(runtime, installer, workspace string) map[string]any {
	node := filepath.Join(installer, "node.exe")
	uvx := filepath.Join(installer, "uvx.exe")
	nm := func(parts ...string) string {
		return filepath.Join(append([]string{runtime, "node_modules"}, parts...)...)
	}
	server := func(command string, args ...string) map[string]any {
		return map[string]any{"command": command, "args": args, "type": "stdio"}
	}
	return map[string]any{"mcpServers": map[string]any{
		"files":               server(node, nm("@modelcontextprotocol", "server-filesystem", "dist", "index.js"), workspace),
		"dc":                  server(node, nm("@wonderwhy-er", "desktop-commander", "dist", "index.js")),
		"ctx7":                server(node, nm("@upstash", "context7-mcp", "dist", "index.js")),
		"sequential-thinking": server(node, nm("@modelcontextprotocol", "server-sequential-thinking", "dist", "index.js")),
		"git":                 server(uvx, "--python", "3.13", "mcp-server-git@latest"),
		"win":                 server(uvx, "--python", "3.13", "windows-mcp@latest"),
		"serena":              server(uvx, "--python", "3.13", "--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server", "--context", "desktop-app"),
	}}
}
