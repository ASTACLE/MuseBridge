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
	for _, e := range []string{"node_modules/@1mcp/agent/dist/index.js", "node_modules/@modelcontextprotocol/server-filesystem/dist/index.js", "node_modules/@wonderwhy-er/desktop-commander/dist/index.js", "node_modules/@upstash/context7-mcp/dist/index.js", "node_modules/@modelcontextprotocol/server-sequential-thinking/dist/index.js"} {
		p := filepath.Join(dir, filepath.FromSlash(e))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o600)
	}
	if !RuntimeReady(dir) {
		t.Fatal("ready")
	}
	os.WriteFile(filepath.Join(dir, "node_modules", "@1mcp", "agent", "package.json"), []byte(`{"version":"9.9.9"}`), 0o600)
	if InstalledVersions(dir)["@1mcp/agent"] != "9.9.9" {
		t.Fatal("version")
	}
}
