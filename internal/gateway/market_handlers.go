package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/plugins"
)

// Installed tools (local UI): groups as cards with real
// switches and one-click safe test. No marketplace.

func (s *Server) market() plugins.Market { return plugins.Market{Dir: s.cfg.DataDir} }

// installMarketGate blocks disabled group/tool calls at the 1MCP
// client, so every gateway path honours the market switches.
func (s *Server) installMarketGate() {
	s.mcp.SetGate(func(name string) error {
		if s.market().ToolEnabled(name) {
			return nil
		}
		return fmt.Errorf("「%s」已在工具页停用，先启用再调用", plugins.GroupName(plugins.GroupOf(name)))
	})
}

type marketTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Restricted  bool   `json:"restricted,omitempty"`
	Danger      string `json:"danger,omitempty"`
}

type marketGroup struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Icon        string       `json:"icon"`
	Category    string       `json:"category"`
	Enabled     bool         `json:"enabled"`
	Status      string       `json:"status"` // 运行中/已停用/出错
	OpenNote    string       `json:"open_note"`
	Removable   bool         `json:"removable,omitempty"`
	Tools       []marketTool `json:"tools"`
}

func (s *Server) localMarketHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tools, err := s.mcp.ToolsList(r.Context())
	mkt := s.market()
	if err == nil {
		inv := make([]plugins.InvTool, 0, len(tools))
		for _, t := range tools {
			inv = append(inv, plugins.InvTool{Name: t.Name, Description: t.Description})
		}
		mkt.RememberInventory(inv)
	}
	byGroup := map[string][]marketTool{}
	exposed := 0
	for _, t := range tools {
		g := plugins.GroupOf(t.Name)
		en := mkt.ToolEnabled(t.Name)
		if en && !plugins.RestrictedByConnector(t.Name) {
			exposed++
		}
		byGroup[g] = append(byGroup[g], marketTool{Name: t.Name, Description: t.Description, Enabled: en, Restricted: plugins.RestrictedByConnector(t.Name), Danger: plugins.DangerOf(t.Name)})
	}
	groups := []marketGroup{}
	seen := map[string]bool{}
	for _, g := range plugins.Groups {
		seen[g.ID] = true
		en := mkt.GroupEnabled(g.ID)
		status := "运行中"
		if !en {
			status = "已停用"
		} else if err != nil || len(byGroup[g.ID]) == 0 {
			status = "出错"
		}
		tl := byGroup[g.ID]
		if len(tl) == 0 {
			for _, it := range mkt.Inventory(g.ID) {
				tl = append(tl, marketTool{Name: it.Name, Description: it.Description, Enabled: mkt.ToolEnabled(it.Name), Restricted: plugins.RestrictedByConnector(it.Name), Danger: plugins.DangerOf(it.Name)})
			}
		}
		if tl == nil {
			tl = []marketTool{}
		}
		sort.Slice(tl, func(i, j int) bool { return tl[i].Name < tl[j].Name })
		groups = append(groups, marketGroup{ID: g.ID, Name: g.Name, Description: g.Description, Icon: g.Icon, Category: g.Category, Enabled: en, Status: status, OpenNote: openNote(g.ID, tl), Tools: tl})
	}
	installed := map[string]plugins.Plugin{}
	for _, p := range s.plugins.List() {
		installed[p.ID] = p
	}
	// Installed plugins appear as their own groups once 1MCP
	// exposes their tools; installed-but-unloaded ones too.
	for gid, tl := range byGroup {
		if seen[gid] {
			continue
		}
		en := mkt.GroupEnabled(gid)
		status := "运行中"
		if !en {
			status = "已停用"
		}
		sort.Slice(tl, func(i, j int) bool { return tl[i].Name < tl[j].Name })
		name, desc := gid, "已安装的插件"
		if p, ok := installed[gid]; ok && p.Name != "" {
			name, desc = p.Name, p.Description
		}
		groups = append(groups, marketGroup{ID: gid, Name: name, Description: desc, Icon: "puzzle", Category: "插件", Enabled: en, Status: status, OpenNote: openNote(gid, tl), Removable: true, Tools: tl})
	}
	for id, p := range installed {
		if seen[id] || len(byGroup[id]) > 0 {
			continue
		}
		en := mkt.GroupEnabled(id)
		status := "出错"
		if !en {
			status = "已停用"
		}
		name := p.Name
		if name == "" {
			name = id
		}
		groups = append(groups, marketGroup{ID: id, Name: name, Description: p.Description, Icon: "puzzle", Category: "插件", Enabled: en, Status: status, Removable: true, Tools: []marketTool{}})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"groups": groups,
		"total":  len(tools), "exposed": exposed, "connected": err == nil,
	})
}

func (s *Server) localMarketSwitchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Group   string `json:"group"`
		Tool    string `json:"tool"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Tool != "" {
		s.market().SetTool(req.Tool, req.Enabled)
	} else if req.Group != "" {
		s.market().SetGroup(req.Group, req.Enabled)
		if err := s.plugins.Toggle(req.Group, req.Enabled); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "开关失败："+err.Error())
			return
		}
	} else {
		writeAPIError(w, http.StatusBadRequest, "缺 group 或 tool")
		return
	}
	if err := s.market().Sync1MCP(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "开关已记下但同步到 1MCP 失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type safeTestTool struct {
	Tool string
	What string
	Args map[string]any
}

// safeTestTools: read-only calls with no arguments per group.
var safeTestTools = map[string]safeTestTool{
	"files":               {"files_1mcp_list_allowed_directories", "真调用「看工作区」", map[string]any{}},
	"time":                {"get_current_time", "真调用「看当前时间」", map[string]any{"timezone": "Asia/Shanghai"}},
	"dc":                  {"dc_1mcp_list_processes", "真调用「看正在跑的进程」", map[string]any{}},
	"win":                 {"win_1mcp_Wait", "真调用「等待 0.1 秒」（不碰桌面）", map[string]any{"duration": 0.1}},
	"serena":              {"serena_1mcp_initial_instructions", "真调用「读使用说明」", map[string]any{}},
	"ctx7":                {"ctx7_1mcp_resolve-library-id", "真调用「查 React 文档编号」", map[string]any{"libraryName": "react", "query": "react"}},
	"memory":              {"read_graph", "真调用「读记忆图谱」", map[string]any{}},
	"fetch":               {"fetch", "真调用「抓示例网页」", map[string]any{"url": "https://example.com"}},
	"sequential-thinking": {"sequentialthinking", "真调用「分步推理一步」", map[string]any{"thought": "测试", "nextThoughtNeeded": false, "thoughtNumber": 1, "totalThoughts": 1}},
	"sqlite":              {"list_tables", "真调用「列数据库表」", map[string]any{}},
	"everything":          {"echo", "真调用「回声测试」", map[string]any{"message": "ping"}},
	"brave-search":        {"brave_web_search", "真调用「联网搜索」", map[string]any{"query": "MuseBridge"}},
	"github":              {"search_repositories", "真调用「搜 GitHub 仓库」", map[string]any{"query": "MuseBridge"}},
}

// safeTestFor resolves one group's safe test call. The git
// test needs a repo path: the configured workspace root, never
// a compiled-in path from one operator's disk. Unconfigured
// root = no safe git call, and the handler honestly falls back
// to connection-only verification.
func (s *Server) safeTestFor(group string) (safeTestTool, bool) {
	if group == "git" {
		root, ok := s.roots.Dir("muse")
		if !ok || root == "" {
			return safeTestTool{}, false
		}
		return safeTestTool{"git_status", "真调用「看仓库状态」", map[string]any{"repo_path": root}}, true
	}
	st, ok := safeTestTools[group]
	return st, ok
}

func (s *Server) localMarketTestHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Group string `json:"group"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	start := time.Now()
	if !s.market().GroupEnabled(req.Group) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "这个插件已停用，先启用再测试（停用状态不算测试成功）", "ms": time.Since(start).Milliseconds()})
		return
	}
	tools, err := s.mcp.ToolsList(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "连不上 1MCP：" + err.Error(), "ms": time.Since(start).Milliseconds()})
		return
	}
	var names []string
	for _, t := range tools {
		if plugins.GroupOf(t.Name) == req.Group {
			names = append(names, t.Name)
		}
	}
	if len(names) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "这个插件还没加载出工具，可能要重启 1MCP", "ms": time.Since(start).Milliseconds()})
		return
	}
	if st, ok := s.safeTestFor(req.Group); ok {
		found := false
		for _, n := range names {
			if strings.Contains(n, st.Tool) {
				st.Tool = n
				found = true
				break
			}
		}
		if !found {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "安全测试工具还没加载出来，插件可能没启动成功", "ms": time.Since(start).Milliseconds()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		out, err := s.mcp.CallTool(ctx, st.Tool, st.Args)
		ms := time.Since(start).Milliseconds()
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "测试调用失败：" + err.Error(), "ms": ms})
			return
		}
		preview := strings.TrimSpace(out)
		if len([]rune(preview)) > 200 {
			preview = string([]rune(preview)[:200]) + "…"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("%s成功，返回：%s", st.What, preview), "ms": ms, "tools": len(names)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("只验连接：%d 个工具已加载（这个插件没有无副作用的安全调用，没真调用工具）", len(names)), "ms": time.Since(start).Milliseconds(), "tools": len(names)})
}

func openNote(group string, tools []marketTool) string {
	restricted := 0
	for _, t := range tools {
		if t.Restricted {
			restricted++
		}
	}
	if restricted == 0 {
		return "1MCP 已加载，对 Muse 全部开放"
	}
	if group == "win" {
		return "1MCP 已加载；对 Muse 只开放看屏幕和等待，其余桌面操作被连接器白名单拦"
	}
	return "1MCP 已加载；其中 " + itoa(restricted) + " 个工具被连接器白名单拦，Muse 调不了"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	d := ""
	for n > 0 {
		d = string(rune('0'+n%10)) + d
		n /= 10
	}
	return d
}
