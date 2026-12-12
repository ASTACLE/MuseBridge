package gateway

import (
	"net/http"
)

// Installed-plugin management only (marketplace removed
// 2026-12-12): uninstall mirrors into 1MCP's mcp.json.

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
