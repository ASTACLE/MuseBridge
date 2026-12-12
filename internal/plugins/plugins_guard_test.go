package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedStore builds a store with one installed plugin and an
// APPDATA dir holding the given mcp.json contents.
func seedStore(t *testing.T, mcpJSON string) (*Store, string) {
	t.Helper()
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	mcpPath := filepath.Join(appData, "1mcp", "mcp.json")
	if mcpJSON != "" {
		if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mcpPath, []byte(mcpJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore(t.TempDir())
	s.list = []Plugin{{ID: "myplug", Name: "My Plug", Command: "myplug.exe", Installed: true, Enabled: true}}
	return s, mcpPath
}

// Guard: Remove only uninstalls plugins this store installed.
// Built-in groups and unknown ids are refused and their mcp.json
// entries survive (Remove("dc") used to delete the built-in dc
// server from 1MCP's config).
func TestRemoveRefusesBuiltinAndUnknown(t *testing.T) {
	s, mcpPath := seedStore(t, `{"mcpServers":{"dc":{"command":"dc.exe"},"myplug":{"command":"myplug.exe"}}}`)
	for _, id := range []string{"dc", "files", "git", "nope", ""} {
		if err := s.Remove(id); err == nil {
			t.Fatalf("Remove(%q) succeeded, want refusal", id)
		}
	}
	data, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"dc"`) || !strings.Contains(string(data), `"myplug"`) {
		t.Fatalf("refused Remove touched mcp.json: %s", data)
	}
	if len(s.List()) != 1 {
		t.Fatalf("refused Remove changed installed list: %+v", s.List())
	}

	// Control: removing the installed plugin works and only its
	// entry goes.
	if err := s.Remove("myplug"); err != nil {
		t.Fatalf("Remove(installed): %v", err)
	}
	data, _ = os.ReadFile(mcpPath)
	if strings.Contains(string(data), "myplug") || !strings.Contains(string(data), `"dc"`) {
		t.Fatalf("installed remove wrong result: %s", data)
	}
}

// Guard: a corrupt mcp.json is never overwritten. Toggle/Remove
// fail, the file stays byte-identical, and in-memory state rolls
// back.
func TestCorruptMCPJSONRefusesOverwrite(t *testing.T) {
	corrupt := `{"mcpServers":{"dc":{"command":"dc.exe"},` // truncated JSON
	s, mcpPath := seedStore(t, corrupt)

	if err := s.Toggle("myplug", false); err == nil {
		t.Fatal("Toggle over corrupt mcp.json succeeded")
	}
	if got := s.List(); len(got) != 1 || !got[0].Enabled {
		t.Fatalf("failed Toggle did not roll back: %+v", got)
	}
	if err := s.Remove("myplug"); err == nil {
		t.Fatal("Remove over corrupt mcp.json succeeded")
	}
	if len(s.List()) != 1 {
		t.Fatalf("failed Remove did not roll back: %+v", s.List())
	}
	data, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != corrupt {
		t.Fatalf("corrupt mcp.json was overwritten:\n%s", data)
	}

	// mcpServers of the wrong type is also refused, not replaced.
	s2, mcpPath2 := seedStore(t, `{"mcpServers":["dc"]}`)
	if err := s2.Toggle("myplug", false); err == nil {
		t.Fatal("Toggle over non-object mcpServers succeeded")
	}
	data, _ = os.ReadFile(mcpPath2)
	if string(data) != `{"mcpServers":["dc"]}` {
		t.Fatalf("non-object mcpServers overwritten: %s", data)
	}
}
