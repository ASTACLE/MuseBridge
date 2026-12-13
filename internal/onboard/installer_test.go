package onboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallerDefaultsAndDue(t *testing.T) {
	dir := t.TempDir()
	st := LoadInstallerState(dir)
	if !st.AutoUpdate || !UpdateDue(st, time.Now()) {
		t.Fatal("default auto update due")
	}
	st.LastCheck = time.Now().Format(time.RFC3339)
	if UpdateDue(st, time.Now()) {
		t.Fatal("not due within day")
	}
	st.AutoUpdate = false
	st.LastCheck = ""
	if UpdateDue(st, time.Now()) {
		t.Fatal("disabled")
	}
	if err := SaveInstallerState(dir, st); err != nil {
		t.Fatal(err)
	}
	if LoadInstallerState(dir).AutoUpdate {
		t.Fatal("persist")
	}
}
func TestLatestSpecsAndConfig(t *testing.T) {
	for _, p := range NodePackages {
		if !strings.HasSuffix(p, "@latest") {
			t.Fatal(p)
		}
	}
	cfg := MCPConfig(`C:\data\components\1mcp`, `C:\mb\installer`, `C:\ws`)
	s := cfg["mcpServers"].(map[string]any)
	git := s["git"].(map[string]any)
	args := git["args"].([]string)
	if args[len(args)-1] != "mcp-server-git@latest" {
		t.Fatal(args)
	}
	win := s["win"].(map[string]any)
	wa := win["args"].([]string)
	if wa[len(wa)-1] != "windows-mcp@latest" {
		t.Fatal(wa)
	}
}
func TestRuntimeReadyAndVersions(t *testing.T) {
	dir := t.TempDir()
	// @1mcp/agent ships build/index.js (bin field), others dist.
	pkgs := map[string]string{
		"@1mcp/agent": "build/index.js",
		"@modelcontextprotocol/server-filesystem":          "dist/index.js",
		"@wonderwhy-er/desktop-commander":                  "dist/index.js",
		"@upstash/context7-mcp":                            "dist/index.js",
		"@modelcontextprotocol/server-sequential-thinking": "dist/index.js",
		"@playwright/mcp":                                  "cli.js",
	}
	for pkg, entry := range pkgs {
		p := filepath.Join(dir, "node_modules", filepath.FromSlash(pkg), filepath.FromSlash(entry))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o600)
		pj := filepath.Join(dir, "node_modules", filepath.FromSlash(pkg), "package.json")
		os.WriteFile(pj, []byte(`{"version":"1.0.0","bin":"`+entry+`"}`), 0o600)
	}
	if !RuntimeReady(dir) {
		t.Fatal("ready")
	}
	os.WriteFile(filepath.Join(dir, "node_modules", "@1mcp", "agent", "package.json"), []byte(`{"version":"9.9.9","bin":"build/index.js"}`), 0o600)
	if InstalledVersions(dir)["@1mcp/agent"] != "9.9.9" {
		t.Fatal("version")
	}
}

func TestMergeManagedConfigPreservesTools(t *testing.T) {
	existing := map[string]any{"mcpServers": map[string]any{
		"dc":         map[string]any{"command": "node", "args": []any{`D:\old\dc.js`}, "disabledTools": []any{"kill_process"}},
		"win":        map[string]any{"command": `C:\tools\uvx.exe`, "args": []any{"--python", "3.13", "windows-mcp==0.6.9"}},
		"playwright": map[string]any{"command": "npx", "args": []any{"-y", "@playwright/mcp"}},
		"custom":     map[string]any{"command": "mytool.exe", "args": []any{"--x"}},
	}}
	cfg := MergeManagedConfig(existing, `C:\data\components\1mcp`, `C:\mb\installer`, `C:\ws`)
	servers := cfg["mcpServers"].(map[string]any)
	dc := servers["dc"].(map[string]any)
	if dc["disabledTools"] == nil {
		t.Fatal("disabledTools lost")
	}
	win := servers["win"].(map[string]any)
	if cmd, _ := win["command"].(string); !strings.Contains(cmd, "installer") || !strings.HasSuffix(cmd, "uvx.exe") {
		t.Fatalf("win command %v", win["command"])
	}
	if args := win["args"].([]any); args[len(args)-1] != "windows-mcp==0.6.9" {
		t.Fatalf("win pin lost %v", args)
	}
	if servers["custom"] == nil || servers["playwright"] == nil || servers["files"] == nil {
		t.Fatalf("servers lost: %v", servers)
	}
}
