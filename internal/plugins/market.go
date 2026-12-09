package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Group is a built-in tool source shown as an installed plugin card.
type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Category    string `json:"category"`
	TestTool    string `json:"-"`
}

var Groups = []Group{
	{ID: "dc", Name: "桌面控制", Description: "在你的桌面上启动程序、跑命令、看进程输出", Icon: "monitor", Category: "电脑控制"},
	{ID: "files", Name: "文件", Description: "读写工作区里的文件和文件夹", Icon: "folder", Category: "电脑控制", TestTool: "files_1mcp_list_allowed_directories"},
	{ID: "win", Name: "Windows 控制", Description: "看屏幕、点鼠标、按键盘，操作桌面应用", Icon: "app-window", Category: "电脑控制"},
	{ID: "git", Name: "Git", Description: "看仓库状态、提交记录和改动", Icon: "git-branch", Category: "开发"},
	{ID: "serena", Name: "Serena 代码理解", Description: "按符号理解和改代码，不用通读整个文件", Icon: "code", Category: "开发"},
	{ID: "ctx7", Name: "Context7 文档", Description: "查最新库文档和代码示例", Icon: "book", Category: "文档"},
}

// CatalogMeta adds marketplace category/icon/env needs per catalog id.
type EnvField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
}

type CatalogMetaEntry struct {
	Category string
	Icon     string
	Env      []EnvField
	Detail   string
	Source   string
	Tags     []string
}

var CatalogMeta = map[string]CatalogMetaEntry{
	"memory":              {"记忆", "brain", nil, "把实体和关系存成本地知识图谱，Muse 跨会话也能查。数据存在你电脑本地。", "官方 MCP 服务器", []string{"长期记忆", "知识图谱", "本地"}},
	"fetch":               {"网络", "globe", nil, "抓取网页并转成 Markdown 给 Muse 读，适合读文档和文章。", "官方 MCP 服务器", []string{"网页", "Markdown", "阅读"}},
	"sequential-thinking": {"推理", "list-ordered", nil, "让 Muse 分步拆解复杂问题，可回溯修正思路。", "官方 MCP 服务器", []string{"推理", "规划"}},
	"time":                {"工具", "clock", nil, "查当前时间和时区换算，避免 Muse 猜时间。", "官方 MCP 服务器", []string{"时间", "时区"}},
	"playwright":          {"浏览器", "globe", nil, "驱动真实浏览器打开页面、点击、填表、截图。会占用浏览器资源。", "Microsoft Playwright", []string{"浏览器", "自动化", "截图"}},
	"sqlite":              {"数据", "database", []EnvField{{Key: "DB_PATH", Label: "SQLite 数据库文件路径", Secret: false, Required: true}}, "连接你指定的 SQLite 数据库文件，查表结构和数据。安装时必须填数据库路径。", "官方 MCP 服务器", []string{"数据库", "SQL", "本地"}},
	"everything":          {"工具", "puzzle", nil, "官方测试服务器，提供回声等无副作用工具，验证插件链路。", "官方 MCP 服务器", []string{"测试", "诊断"}},
	"brave-search":        {"网络", "search", []EnvField{{Key: "BRAVE_API_KEY", Label: "Brave Search 密钥", Secret: true, Required: true}}, "用 Brave 搜索联网查网页和本地信息，需要你自己的 Brave 密钥。", "官方 MCP 服务器", []string{"搜索", "联网"}},
	"github":              {"开发", "github", []EnvField{{Key: "GITHUB_PERSONAL_ACCESS_TOKEN", Label: "GitHub 访问令牌", Secret: true, Required: true}}, "查 GitHub 仓库、议题和拉取请求，需要你自己的访问令牌。", "官方 MCP 服务器", []string{"GitHub", "仓库", "议题"}},
}

// ExtraCatalog entries beyond the original list.
var ExtraCatalog = []Plugin{
	{ID: "brave-search", Name: "Brave 搜索", Description: "联网搜索网页和本地信息", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-brave-search"}},
	{ID: "github", Name: "GitHub", Description: "查仓库、议题和拉取请求", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-github"}},
}

func init() { Catalog = append(Catalog, ExtraCatalog...) }

// GroupOf maps a 1MCP tool name to its source group id by prefix.
func GroupOf(tool string) string {
	for _, g := range Groups {
		if strings.HasPrefix(tool, g.ID+"_") {
			return g.ID
		}
	}
	if i := strings.Index(tool, "_"); i > 0 {
		return tool[:i]
	}
	return "other"
}

func GroupName(id string) string {
	for _, g := range Groups {
		if g.ID == id {
			return g.Name
		}
	}
	for _, c := range Catalog {
		if c.ID == id {
			return c.Name
		}
	}
	return id
}

// marketState persists group/tool switches (market.json).
type InvTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type marketState struct {
	DisabledGroups map[string]bool      `json:"disabled_groups"`
	DisabledTools  map[string]bool      `json:"disabled_tools"`
	Inventory      map[string][]InvTool `json:"inventory,omitempty"`
}

var (
	marketMu    sync.Mutex
	marketCache = map[string]*marketState{}
)

func loadMarket(dataDir string) *marketState {
	marketMu.Lock()
	defer marketMu.Unlock()
	if st, ok := marketCache[dataDir]; ok {
		return st
	}
	st := &marketState{DisabledGroups: map[string]bool{}, DisabledTools: map[string]bool{}, Inventory: map[string][]InvTool{}}
	if data, err := os.ReadFile(filepath.Join(dataDir, "market.json")); err == nil {
		_ = json.Unmarshal(data, st)
		if st.DisabledGroups == nil {
			st.DisabledGroups = map[string]bool{}
		}
		if st.DisabledTools == nil {
			st.DisabledTools = map[string]bool{}
		}
		if st.Inventory == nil {
			st.Inventory = map[string][]InvTool{}
		}
	}
	marketCache[dataDir] = st
	return st
}

func saveMarket(dataDir string, st *marketState) {
	data, _ := json.MarshalIndent(st, "", "  ")
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.WriteFile(filepath.Join(dataDir, "market.json"), data, 0o600)
}

// Market wraps switch state for one data dir.
type Market struct{ Dir string }

func (m Market) GroupEnabled(id string) bool {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	return !st.DisabledGroups[id]
}

func (m Market) ToolEnabled(tool string) bool {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	return !st.DisabledGroups[GroupOf(tool)] && !st.DisabledTools[tool]
}

func (m Market) SetGroup(id string, enabled bool) {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	if enabled {
		delete(st.DisabledGroups, id)
	} else {
		st.DisabledGroups[id] = true
	}
	saveMarket(m.Dir, st)
}

func (m Market) SetTool(tool string, enabled bool) {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	if enabled {
		delete(st.DisabledTools, tool)
	} else {
		st.DisabledTools[tool] = true
	}
	saveMarket(m.Dir, st)
}

func (m Market) DisabledTools() map[string]bool {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	out := map[string]bool{}
	for k, v := range st.DisabledTools {
		out[k] = v
	}
	return out
}

// LogicalName strips the {server}_1mcp_ prefix 1MCP adds.
func LogicalName(tool string) string {
	if i := strings.Index(tool, "_1mcp_"); i >= 0 {
		return tool[i+len("_1mcp_"):]
	}
	return tool
}

// RememberInventory persists last-seen tools per group so a
// disabled group (gone from 1MCP tools/list) still shows its tools.
func (m Market) RememberInventory(tools []InvTool) {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	changed := false
	byGroup := map[string][]InvTool{}
	for _, t := range tools {
		g := GroupOf(t.Name)
		byGroup[g] = append(byGroup[g], t)
	}
	for g, tl := range byGroup {
		if len(tl) > 0 && len(st.Inventory[g]) != len(tl) {
			st.Inventory[g] = tl
			changed = true
		}
	}
	if changed {
		saveMarket(m.Dir, st)
	}
}

func (m Market) Inventory(group string) []InvTool {
	st := loadMarket(m.Dir)
	marketMu.Lock()
	defer marketMu.Unlock()
	return st.Inventory[group]
}

// Sync1MCP mirrors switches into 1MCP's mcp.json: group off ->
// server disabled=true; single tool off -> disabledTools entry.
// This is what makes switches bind the direct 1MCP connector
// route, not just gateway-internal calls. Other config entries
// are preserved; a .bak backup is kept; no BOM is written.
func (m Market) Sync1MCP() error {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil
	}
	path := filepath.Join(appData, "1mcp", "mcp.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读不到 1MCP 配置：%w", err)
	}
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	cfg := map[string]any{}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("1MCP 配置不是合法 JSON，没敢改：%w", err)
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		return fmt.Errorf("1MCP 配置里没有 mcpServers，没敢改")
	}
	st := loadMarket(m.Dir)
	marketMu.Lock()
	disabledGroups := map[string]bool{}
	for k, v := range st.DisabledGroups {
		disabledGroups[k] = v
	}
	disabledTools := map[string]bool{}
	for k, v := range st.DisabledTools {
		disabledTools[k] = v
	}
	marketMu.Unlock()
	for name, raw := range servers {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		if disabledGroups[name] {
			entry["disabled"] = true
		} else if _, has := entry["disabled"]; has {
			entry["disabled"] = false
		}
		var dt []string
		for tool := range disabledTools {
			if GroupOf(tool) == name {
				dt = append(dt, LogicalName(tool))
			}
		}
		if len(dt) > 0 {
			entry["disabledTools"] = dt
		} else {
			delete(entry, "disabledTools")
		}
		servers[name] = entry
	}
	cfg["mcpServers"] = servers
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	_ = os.WriteFile(path+".bak", data, 0o600)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RestrictedByConnector reports tools the Muse connector
// allowlist blocks on the direct 1MCP route (VM tier-2 list),
// so the page can say honestly what Muse can actually call.
func RestrictedByConnector(tool string) bool {
	g := GroupOf(tool)
	logical := LogicalName(tool)
	if g == "win" {
		return logical != "Snapshot" && logical != "Wait"
	}
	switch logical {
	case "set_config_value", "write_pdf", "kill_process",
		"copy_file", "move_file", "append_file":
		return true
	}
	return false
}

// DangerOf labels risky tools for the detail dialog.
func DangerOf(tool string) string {
	l := strings.ToLower(LogicalName(tool))
	switch {
	case strings.Contains(l, "kill") || strings.Contains(l, "force_terminate") || strings.Contains(l, "reset"):
		return "危险：会停进程或丢改动"
	case strings.Contains(l, "write") || strings.Contains(l, "edit") || strings.Contains(l, "move") ||
		strings.Contains(l, "commit") || strings.Contains(l, "checkout") || strings.Contains(l, "merge") ||
		strings.Contains(l, "start_process") || strings.Contains(l, "powershell") || strings.Contains(l, "registry"):
		return "会改东西"
	case strings.Contains(l, "click") || strings.Contains(l, "type") || strings.Contains(l, "shortcut"):
		return "会操作你的桌面"
	}
	return ""
}
