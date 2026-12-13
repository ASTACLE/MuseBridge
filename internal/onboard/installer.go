package onboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Installer owns the embedded 1MCP runtime. MuseBridge ships only
// the installer (portable Node/npm + uv); on first initialization
// it pulls the latest stable 1MCP and default tools from their
// official sources into its own data directory, starts 1MCP as
// its own child process, and keeps them updated in the
// background. There is no external 1MCP service: nothing is
// adopted from port 3050 or a scheduled task, and quitting
// MuseBridge stops the embedded instance with it.

var NodePackages = []string{
	"@1mcp/agent@latest",
	"@modelcontextprotocol/server-filesystem@latest",
	"@modelcontextprotocol/server-sequential-thinking@latest",
	"@wonderwhy-er/desktop-commander@latest",
	"@upstash/context7-mcp@latest",
	"@playwright/mcp@latest",
}

// managedPackages maps config server names to the npm package
// whose entry point the embedded runtime provides.
var managedPackages = map[string]string{
	"files":               "@modelcontextprotocol/server-filesystem",
	"dc":                  "@wonderwhy-er/desktop-commander",
	"ctx7":                "@upstash/context7-mcp",
	"sequential-thinking": "@modelcontextprotocol/server-sequential-thinking",
	"playwright":          "@playwright/mcp",
}

type InstallerState struct {
	AutoUpdate bool              `json:"auto_update"`
	Status     string            `json:"status"` // idle|installing|updating|ready|error
	Message    string            `json:"message"`
	LastCheck  string            `json:"last_check,omitempty"`
	LastUpdate string            `json:"last_update,omitempty"`
	Versions   map[string]string `json:"versions,omitempty"`
	Managed    bool              `json:"managed"`
	// Embedded is true once MuseBridge owns the running 1MCP
	// (started it as a child); the Tools page shows this so an
	// external instance is never mistaken for the embedded one.
	Embedded bool `json:"embedded"`
	PID      int  `json:"pid,omitempty"`
}

func installerStatePath(dataDir string) string {
	return filepath.Join(dataDir, "onemcp-installer.json")
}
func RuntimeDir(dataDir string) string { return filepath.Join(dataDir, "components", "1mcp") }

// EmbeddedConfigDir is the embedded 1MCP's own config/runtime
// scope. It must not share the external instance's config dir:
// 1MCP claims a Runtime Scope per config dir, so sharing
// %APPDATA%\1mcp made the embedded instance refuse to start
// while the external one owned the scope (2026-12-13).
func EmbeddedConfigDir(dataDir string) string {
	return filepath.Join(dataDir, "components", "1mcp-config")
}
func EmbeddedConfigPath(dataDir string) string {
	return filepath.Join(EmbeddedConfigDir(dataDir), "mcp.json")
}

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

func packageNames() []string {
	names := []string{"@1mcp/agent"}
	for _, p := range managedPackages {
		names = append(names, p)
	}
	return names
}

func InstalledVersions(runtime string) map[string]string {
	out := map[string]string{}
	for _, p := range packageNames() {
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

// PackageEntry resolves a package's executable entry from its
// package.json "bin" field (string or map), falling back to the
// conventional dist/build index. Hardcoding dist/index.js for
// @1mcp/agent was wrong: it ships build/index.js, so the managed
// runtime could never report ready.
func PackageEntry(runtime, pkg string) string {
	dir := filepath.Join(runtime, "node_modules", filepath.FromSlash(pkg))
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var m struct {
			Bin  json.RawMessage `json:"bin"`
			Main string          `json:"main"`
		}
		if json.Unmarshal(data, &m) == nil {
			var single string
			if json.Unmarshal(m.Bin, &single) == nil && single != "" {
				return filepath.Join(dir, filepath.FromSlash(single))
			}
			var multi map[string]string
			if json.Unmarshal(m.Bin, &multi) == nil {
				// Prefer the bin named like the package's last segment.
				short := pkg[strings.LastIndex(pkg, "/")+1:]
				if v, ok := multi[short]; ok {
					return filepath.Join(dir, filepath.FromSlash(v))
				}
				for _, v := range multi {
					return filepath.Join(dir, filepath.FromSlash(v))
				}
			}
			if m.Main != "" {
				return filepath.Join(dir, filepath.FromSlash(m.Main))
			}
		}
	}
	for _, e := range []string{"dist/index.js", "build/index.js", "index.js", "cli.js"} {
		p := filepath.Join(dir, filepath.FromSlash(e))
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func RuntimeReady(runtime string) bool {
	for _, p := range packageNames() {
		entry := PackageEntry(runtime, p)
		if entry == "" {
			return false
		}
		if _, err := os.Stat(entry); err != nil {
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
	server := func(command string, args ...string) map[string]any {
		return map[string]any{"command": command, "args": args, "type": "stdio"}
	}
	servers := map[string]any{}
	for name, pkg := range managedPackages {
		args := []string{PackageEntry(runtime, pkg)}
		if name == "files" {
			args = append(args, workspace)
		}
		servers[name] = server(node, args...)
	}
	servers["git"] = server(uvx, "--python", "3.13", "mcp-server-git@latest")
	servers["win"] = server(uvx, "--python", "3.13", "windows-mcp@latest")
	servers["serena"] = server(uvx, "--python", "3.13", "--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server", "--context", "desktop-app")
	return map[string]any{"mcpServers": servers}
}

// MergeManagedConfig folds an existing mcp.json (from the old
// external 1MCP setup) into the embedded config without losing
// tools: managed Node servers are repointed at the embedded
// runtime, Python servers keep their exact args (pins included)
// but run through the shipped uvx, npx entries run through the
// shipped Node/npm, unknown entries are preserved verbatim, and
// disabled/disabledTools/env switches survive the move.
func MergeManagedConfig(existing map[string]any, runtime, installer, workspace string) map[string]any {
	out := MCPConfig(runtime, installer, workspace)
	servers := out["mcpServers"].(map[string]any)
	old, _ := existing["mcpServers"].(map[string]any)
	node := filepath.Join(installer, "node.exe")
	uvx := filepath.Join(installer, "uvx.exe")
	npxCli := filepath.Join(installer, "npm", "package", "bin", "npx-cli.js")
	for name, raw := range old {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		if _, managed := managedPackages[name]; managed {
			// Repointed already; only carry the user's switches.
			dst := servers[name].(map[string]any)
			for _, k := range []string{"disabled", "disabledTools", "env"} {
				if v, ok := entry[k]; ok {
					dst[k] = v
				}
			}
			continue
		}
		merged := map[string]any{}
		for k, v := range entry {
			merged[k] = v
		}
		cmd, _ := entry["command"].(string)
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(cmd, "\\", "/")))
		switch {
		case strings.HasPrefix(base, "uvx"):
			merged["command"] = uvx
		case strings.HasPrefix(base, "npx"):
			args := []any{npxCli}
			if oldArgs, ok := entry["args"].([]any); ok {
				args = append(args, oldArgs...)
			}
			merged["command"] = node
			merged["args"] = args
		case base == "node" || base == "node.exe":
			merged["command"] = node
		}
		if _, ok := merged["type"]; !ok {
			merged["type"] = "stdio"
		}
		servers[name] = merged
	}
	// Preserve top-level keys other than mcpServers.
	for k, v := range existing {
		if k != "mcpServers" {
			out[k] = v
		}
	}
	return out
}
