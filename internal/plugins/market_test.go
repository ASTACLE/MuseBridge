package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarketSwitches(t *testing.T) {
	m := Market{Dir: t.TempDir()}
	if !m.ToolEnabled("files_1mcp_read_text_file") {
		t.Fatal("default should be enabled")
	}
	m.SetGroup("files", false)
	if m.ToolEnabled("files_1mcp_read_text_file") {
		t.Fatal("group off should block tool")
	}
	if !m.ToolEnabled("git_status") {
		t.Fatal("other group unaffected")
	}
	m.SetGroup("files", true)
	m.SetTool("files_1mcp_write_file", false)
	if m.ToolEnabled("files_1mcp_write_file") || !m.ToolEnabled("files_1mcp_read_text_file") {
		t.Fatal("single tool switch wrong")
	}
	if GroupOf("ctx7_query-docs") != "ctx7" || GroupName("dc") != "桌面控制" {
		t.Fatal("group mapping wrong")
	}
}

func TestSync1MCPDisablesGroupAndTool(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	dir := filepath.Join(appData, "1mcp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"mcpServers":{"git":{"command":"uvx","args":["mcp-server-git"],"disabled":false},"files":{"command":"npx","args":["x"]}}}`
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	m := Market{Dir: t.TempDir()}
	m.SetGroup("git", false)
	m.SetTool("files_1mcp_write_file", false)
	if err := m.Sync1MCP(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "mcp.json"))
	if strings.HasPrefix(string(data), "\ufeff") {
		t.Fatal("BOM written")
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	servers := out["mcpServers"].(map[string]any)
	git := servers["git"].(map[string]any)
	if git["disabled"] != true || git["command"] != "uvx" {
		t.Fatalf("git entry wrong: %v", git)
	}
	files := servers["files"].(map[string]any)
	dt, _ := files["disabledTools"].([]any)
	if len(dt) != 1 || dt[0] != "write_file" {
		t.Fatalf("disabledTools wrong: %v", files)
	}
	m.SetGroup("git", true)
	m.SetTool("files_1mcp_write_file", true)
	if err := m.Sync1MCP(); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "mcp.json"))
	_ = json.Unmarshal(data, &out)
	servers = out["mcpServers"].(map[string]any)
	if servers["git"].(map[string]any)["disabled"] != false {
		t.Fatal("git not re-enabled")
	}
	if _, has := servers["files"].(map[string]any)["disabledTools"]; has {
		t.Fatal("disabledTools not cleared")
	}
}
