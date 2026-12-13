package gateway

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/config"
)

func toolGroup(name string) string {
	switch {
	case strings.HasPrefix(name, "files_"):
		return "files"
	case strings.HasPrefix(name, "dc_"):
		return "dc"
	case strings.HasPrefix(name, "win_"):
		return "win"
	case strings.HasPrefix(name, "git_"):
		return "git"
	case strings.HasPrefix(name, "serena_"):
		return "serena"
	case strings.HasPrefix(name, "ctx7_"):
		return "ctx7"
	default:
		return "other"
	}
}

// localToolsHandler answers GET /local/v1/tools: the gateway tools
// Muse can call (with their tiers, for the catalog page) plus the
// live 1MCP tool list grouped by backend. A down 1MCP answers 502,
// the same as the file routes.
func (s *Server) localToolsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tools, err := s.mcp.ToolsList(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	groups := map[string]int{}
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		g := toolGroup(t.Name)
		groups[g]++
		out = append(out, map[string]any{"name": t.Name, "group": g})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["name"].(string) < out[j]["name"].(string)
	})
	gatewayTools := make([]map[string]any, 0, len(activity.Tools)+1)
	gatewayTools = append(gatewayTools, map[string]any{
		"name": "report", "tier": activity.TierAllow, "locked": true,
	})
	for _, name := range activity.Tools {
		gatewayTools = append(gatewayTools, map[string]any{
			"name": name, "tier": s.act.Tier(name),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway": gatewayTools,
		"total":   len(tools), "groups": groups, "tools": out,
	})
}

// maskedMCPAddr hides a non-loopback hostname in the 1MCP endpoint
// (the embedded endpoint is loopback and shown as-is; a dev
// override host never lands in a UI answer).
func maskedMCPAddr(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() == "" {
		return addr
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback()) {
		return addr
	}
	host := "<host>"
	if p := u.Port(); p != "" {
		host += ":" + p
	}
	u.Host = host
	return u.String()
}

// localConnectionHandler answers GET /local/v1/connection: the
// connection page's facts — gateway address and version, the
// configured roots, and whether 1MCP answers (with its live tool
// count). A down 1MCP is reported in the body, not as an HTTP
// error: the page's job is to show which segment is broken.
func (s *Server) localConnectionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tools, err := s.mcp.ToolsList(ctx)
	mcpInfo := map[string]any{
		"endpoint":  maskedMCPAddr(s.mcp.Endpoint()),
		"reachable": err == nil,
	}
	if err == nil {
		mcpInfo["tools"] = len(tools)
	} else {
		msg := err.Error()
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		mcpInfo["error"] = msg
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway_addr": s.cfg.Addr,
		"version":      config.Version,
		"api_version":  config.APIVersion,
		"data_dir":     s.cfg.DataDir,
		"roots":        s.roots.Aliases(),
		"mcp":          mcpInfo,
		"easytier":     s.extraStatus(),
	})
}
