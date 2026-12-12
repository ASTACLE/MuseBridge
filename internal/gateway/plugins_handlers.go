package gateway

import (
	"net/http"
)

// Installed-plugin management only (marketplace removed
// 2026-12-12): uninstall mirrors into 1MCP's mcp.json.

func (s *Server) localPluginRemoveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.plugins.Remove(req.ID); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restart_1mcp": true})
}
