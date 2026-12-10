package gateway

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/plugins"
)

// Plugin marketplace (local UI): catalog + installed state.
// Install/toggle/remove mirror into 1MCP's mcp.json; 1MCP must
// restart to load new servers, which the UI says plainly.

func (s *Server) localPluginsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": s.plugins.List()})
}

func (s *Server) localPluginInstallHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req plugins.Plugin
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ID == "" {
		req.ID = plugins.Slug(req.Name)
		if req.ID == "" {
			req.ID = fmt.Sprintf("custom-%d", len(req.Name)+len(req.Command))
		}
		req.Custom = true
	}
	// Catalog installs take command/args from the catalog, not
	// from the request, so the UI cannot smuggle a command in
	// under a catalog name.
	if len(req.ID) > 6 && req.ID[:6] == "codex-" {
		resolved, err := plugins.ResolveCodex(req.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		req = resolved
	}
	for _, c := range plugins.Catalog {
		if c.ID == req.ID {
			env := req.Env
			req = c
			req.Env = env
			if meta, ok := plugins.CatalogMeta[c.ID]; ok {
				for _, f := range meta.Env {
					if f.Required && strings.TrimSpace(env[f.Key]) == "" {
						http.Error(w, "请先填"+f.Label, http.StatusBadRequest)
						return
					}
				}
			}
			if c.ID == "sqlite" {
				req.Args = append(append([]string{}, c.Args...), "--db-path", env["DB_PATH"])
				delete(req.Env, "DB_PATH")
			}
		}
	}
	if err := s.plugins.Install(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	go s.isolatePlugin(req.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restart_1mcp": true})
}

func (s *Server) localPluginToggleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.plugins.Toggle(req.ID, req.Enabled); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restart_1mcp": true})
}

func (s *Server) localPluginRemoveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.plugins.Remove(req.ID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restart_1mcp": true})
}

// isolatePlugin: a newly installed plugin that keeps 1MCP from
// serving any tools (503 No MCP servers available while it loads)
// is auto-disabled after 45s so other plugins keep working.
func (s *Server) isolatePlugin(id string) {
	for i := 0; i < 9; i++ {
		time.Sleep(5 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		tools, err := s.mcp.ToolsList(ctx)
		cancel()
		if err == nil && len(tools) > 0 {
			return
		}
	}
	log.Printf("musebridge: plugin %s kept 1MCP down, auto-disabling for isolation", id)
	_ = s.plugins.Toggle(id, false)
	s.mcp.Reset()
}
