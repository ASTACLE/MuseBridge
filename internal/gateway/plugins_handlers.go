package gateway

import (
	"net/http"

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
		req.Custom = true
	}
	// Catalog installs take command/args from the catalog, not
	// from the request, so the UI cannot smuggle a command in
	// under a catalog name.
	for _, c := range plugins.Catalog {
		if c.ID == req.ID {
			env := req.Env
			req = c
			req.Env = env
		}
	}
	if err := s.plugins.Install(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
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
