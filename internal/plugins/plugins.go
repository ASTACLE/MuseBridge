// Package plugins is the Codex-style plugin marketplace: a catalog
// of MCP servers the user can install/enable/remove, plus custom
// additions. Installing writes the server into 1MCP's mcp.json
// (mcpServers), so its tools appear through the gateway after
// 1MCP restarts. Existing entries are preserved; a .bak is kept.
package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Plugin is one marketplace entry / installed server.
type Plugin struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Installed   bool              `json:"installed"`
	Enabled     bool              `json:"enabled"`
	Custom      bool              `json:"custom,omitempty"`
	Category    string            `json:"category,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	IconURL     string            `json:"icon_url,omitempty"`
	BrandColor  string            `json:"brand_color,omitempty"`
	EnvFields   []EnvField        `json:"env_fields,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Detail      string            `json:"detail,omitempty"`
	Source      string            `json:"source,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	URL         string            `json:"url,omitempty"`
	Auth        string            `json:"auth,omitempty"`
	ToolCount   int               `json:"tool_count,omitempty"`
}

// Catalog is the built-in marketplace (npx-based MCP servers).
var Catalog = []Plugin{
	{ID: "memory", Name: "Memory 记忆", Description: "知识图谱式长期记忆", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-memory"}},
	{ID: "fetch", Name: "Fetch 抓网页", Description: "抓取网页转成 Markdown", Command: "uvx", Args: []string{"mcp-server-fetch"}},
	{ID: "sequential-thinking", Name: "Sequential Thinking", Description: "分步推理工具", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-sequential-thinking"}},
	{ID: "time", Name: "Time 时间", Description: "时区换算和当前时间", Command: "uvx", Args: []string{"mcp-server-time"}},
	{ID: "playwright", Name: "Playwright 浏览器", Description: "驱动浏览器打开页面、点击、截图", Command: "npx", Args: []string{"-y", "@playwright/mcp"}},
	{ID: "sqlite", Name: "SQLite", Description: "查本地 SQLite 数据库", Command: "uvx", Args: []string{"mcp-server-sqlite"}},
	{ID: "everything", Name: "Everything 测试", Description: "官方测试服务器，验证 MCP 链路是否通", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-everything"}},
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

// List returns catalog merged with installed state, plus customs.
func (s *Store) List() []Plugin {
	s.mu.Lock()
	defer s.mu.Unlock()
	byID := map[string]Plugin{}
	for _, p := range s.list {
		byID[p.ID] = p
	}
	out := []Plugin{}
	for _, c := range append(append([]Plugin{}, Catalog...), CodexCatalog()...) {
		if meta, ok := CatalogMeta[c.ID]; ok {
			c.Category, c.Icon, c.EnvFields = meta.Category, meta.Icon, meta.Env
			c.Detail, c.Source, c.Tags = meta.Detail, meta.Source, meta.Tags
		}
		c.Env = nil
		if inst, ok := byID[c.ID]; ok {
			c.Installed, c.Enabled = true, inst.Enabled
			delete(byID, c.ID)
		}
		out = append(out, c)
	}
	for _, p := range byID {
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

// Install adds a catalog or custom plugin and enables it.
func (s *Store) Install(p Plugin) error {
	if p.ID == "" || p.Command == "" {
		return fmt.Errorf("插件需要 id 和启动命令")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, cur := range s.list {
		if cur.ID == p.ID {
			s.list[i].Enabled = true
			if len(p.Env) > 0 {
				s.list[i].Env = p.Env
			}
			if len(p.Args) > 0 {
				s.list[i].Args = p.Args
			}
			return s.syncLocked()
		}
	}
	p.Installed, p.Enabled = true, true
	s.list = append(s.list, p)
	return s.syncLocked()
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
	return fmt.Errorf("插件 %s 没安装", id)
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

// Slug makes a safe id from a name.
func Slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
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
