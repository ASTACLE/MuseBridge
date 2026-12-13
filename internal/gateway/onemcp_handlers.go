package gateway

import (
	"github.com/ASTACLE/MuseBridge/internal/onboard"
	"net/http"
)

// 1MCP project settings live on the Tools page (no marketplace).
func (s *Server) localOneMCPSettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st := onboard.LoadInstallerState(s.cfg.DataDir)
		writeJSON(w, http.StatusOK, map[string]any{"settings": st, "installer": onboard.InstallerDir() != "", "runtime": onboard.RuntimeDir(s.cfg.DataDir)})
	case http.MethodPost:
		var req struct {
			AutoUpdate *bool `json:"auto_update"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		st := onboard.LoadInstallerState(s.cfg.DataDir)
		if req.AutoUpdate != nil {
			st.AutoUpdate = *req.AutoUpdate
		}
		if err := onboard.SaveInstallerState(s.cfg.DataDir, st); err != nil {
			writeAPIError(w, 500, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"settings": st})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
func (s *Server) localOneMCPUpdateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dir, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{"settings": onboard.StartInstallerUpdate(s.cfg.DataDir, dir)})
}
