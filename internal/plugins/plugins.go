// Package plugins manages already-installed MCP servers only:
// enable/disable/remove, mirrored into 1MCP's mcp.json. No
// marketplace/catalog (removed 2026-12-12 at the owner's order).
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ASTACLE/MuseBridge/internal/onboard"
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
			if err := s.syncLocked(); err != nil {
				s.list[i].Enabled = cur.Enabled // roll back: nothing was mirrored
				return err
			}
			return nil
		}
	}
	return nil // built-in group: switch state lives in market.json only
}

// Remove uninstalls a plugin this store installed. Built-in
// groups (dc/files/git/...) and unknown ids are refused: before
// this guard, Remove("dc") deleted the built-in dc entry from
// 1MCP's mcp.json even though it was never in the installed list.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range Groups {
		if g.ID == id {
			return fmt.Errorf("plugin %q is built in and cannot be removed", id)
		}
	}
	found := false
	for _, cur := range s.list {
		if cur.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugin %q is not installed", id)
	}
	old := s.list
	out := make([]Plugin, 0, len(old)-1)
	for _, cur := range old {
		if cur.ID != id {
			out = append(out, cur)
		}
	}
	s.list = out
	if err := s.syncLocked(); err != nil {
		s.list = old // roll back: nothing was mirrored
		return err
	}
	return removeFromMCPConfig(s.mcpConfigPath(), id)
}

// mcpConfigPath is the embedded 1MCP's config file, derived
// from this store's data dir (plugins.json lives beside it).
func (s *Store) mcpConfigPath() string {
	return onboard.EmbeddedConfigPath(filepath.Dir(s.path))
}

// readMCPConfig parses mcp.json. A missing file is an empty
// config; a file that exists but does not parse (or whose
// mcpServers is not an object) is an error, and callers must
// refuse to overwrite it — silently replacing a corrupt-but-
// recoverable config with only our entries would destroy every
// pre-existing server definition in it.
func readMCPConfig(path string) (cfg map[string]any, data []byte, err error) {
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read mcp.json: %w", err)
	}
	cfg = map[string]any{}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &cfg); err != nil {
		return nil, nil, fmt.Errorf("mcp.json does not parse, refusing to overwrite it: %w", err)
	}
	if raw, present := cfg["mcpServers"]; present {
		if _, ok := raw.(map[string]any); !ok {
			return nil, nil, fmt.Errorf("mcp.json mcpServers is not an object, refusing to overwrite it")
		}
	}
	return cfg, data, nil
}

// syncLocked saves state and mirrors enabled plugins into
// embedded mcp.json mcpServers, preserving other entries.
func (s *Store) syncLocked() error {
	path := s.mcpConfigPath()
	if path == "" {
		return s.saveLocked()
	}
	// Parse first: on a corrupt mcp.json nothing is written at
	// all (neither plugins.json nor mcp.json), so the caller can
	// roll back its in-memory change and the user can fix the
	// file by hand.
	cfg, data, err := readMCPConfig(path)
	if err != nil {
		return err
	}
	if err := s.saveLocked(); err != nil {
		return err
	}
	if data != nil {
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
	out, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, out, 0o600)
}

// removeFromMCPConfig deletes one server entry on uninstall.
// Only called for ids Remove verified as installed here. A
// corrupt mcp.json is reported, never overwritten.
func removeFromMCPConfig(path, id string) error {
	if path == "" {
		return nil
	}
	cfg, data, err := readMCPConfig(path)
	if err != nil {
		return err
	}
	if data == nil {
		return nil // no mcp.json: nothing to remove
	}
	if servers, ok := cfg["mcpServers"].(map[string]any); ok {
		delete(servers, id)
		cfg["mcpServers"] = servers
	}
	out, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, out, 0o600)
}
