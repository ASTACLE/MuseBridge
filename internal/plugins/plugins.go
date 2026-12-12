// Package plugins manages already-installed MCP servers only:
// enable/disable/remove, mirrored into 1MCP's mcp.json. No
// marketplace/catalog (removed 2026-12-12 at the owner's order).
package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Plugin is one installed server.
type Plugin struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Installed   bool              `json:"installed"`
	Enabled     bool              `json:"enabled"`
	Custom      bool              `json:"custom,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

// Store persists installed/custom plugins in DataDir/plugins.json
// and mirrors enabled ones into 1MCP's mcp.json.
type Store struct {
	mu   sync.Mutex
	path string
	list []Plugin
}

func NewStore(dataDir string) *Store {
	s := &Store{path: filepath.Join(dataDir, "plugins.json")}
	if data, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(data, &s.list)
	}
	return s
}

// List returns installed plugins only.
func (s *Store) List() []Plugin {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Plugin, 0, len(s.list))
	for _, p := range s.list {
		p.Env = nil
		p.Installed = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) saveLocked() error {
	data, _ := json.MarshalIndent(s.list, "", "  ")
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o600)
}

// Toggle enables/disables an installed plugin.
func (s *Store) Toggle(id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, cur := range s.list {
		if cur.ID == id {
			s.list[i].Enabled = enabled
			return s.syncLocked()
		}
	}
	return nil // built-in group: switch state lives in market.json only
}

// Remove uninstalls a plugin.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.list[:0]
	for _, cur := range s.list {
		if cur.ID != id {
			out = append(out, cur)
		}
	}
	s.list = out
	if err := s.syncLocked(); err != nil {
		return err
	}
	return removeFromMCPConfig(id)
}

// syncLocked saves state and mirrors enabled plugins into
// %APPDATA%\1mcp\mcp.json mcpServers, preserving other entries.
func (s *Store) syncLocked() error {
	if err := s.saveLocked(); err != nil {
		return err
	}
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil
	}
	path := filepath.Join(appData, "1mcp", "mcp.json")
	cfg := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &cfg)
		_ = os.WriteFile(path+".bak", data, 0o600)
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	// Only touch entries this store installed: pre-existing
	// servers (files/dc/git/...) must never be deleted here.
	for _, p := range s.list {
		entry := map[string]any{"command": p.Command, "args": p.Args, "disabled": !p.Enabled}
		if len(p.Env) > 0 {
			entry["env"] = p.Env
		}
		if old, ok := servers[p.ID].(map[string]any); ok {
			if dt, has := old["disabledTools"]; has {
				entry["disabledTools"] = dt
			}
		}
		servers[p.ID] = entry
	}
	cfg["mcpServers"] = servers
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, data, 0o600)
}

// removeFromMCPConfig deletes one server entry on uninstall.
func removeFromMCPConfig(id string) error {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil
	}
	path := filepath.Join(appData, "1mcp", "mcp.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	cfg := map[string]any{}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	if servers, ok := cfg["mcpServers"].(map[string]any); ok {
		delete(servers, id)
		cfg["mcpServers"] = servers
	}
	out, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, out, 0o600)
}
