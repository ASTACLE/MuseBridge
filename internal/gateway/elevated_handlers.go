package gateway

import (
	"encoding/json"
	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (s *Server) localElevatedHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"requests": s.elev.List()})
		return
	}
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req elevated.Request
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeAPIError(w, 400, "bad json")
		return
	}
	created, err := s.elev.Create(req)
	if err != nil {
		writeAPIError(w, 400, err.Error())
		return
	}
	s.audit.Log("local", "elevated_request", created.ID+" "+created.Action+" "+created.Name+" "+created.Purpose, "pending")
	writeJSON(w, 200, created)
}
func (s *Server) localElevatedDecideHandler(w http.ResponseWriter, r *http.Request) {
	// POST only: approving a privileged action must never be a
	// GET a stray link/prefetch could trigger.
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	approve := strings.HasSuffix(r.URL.Path, "/approve")
	id := r.PathValue("id")
	req, err := s.elev.Decide(id, approve)
	if err != nil {
		writeAPIError(w, http.StatusConflict, err.Error())
		return
	}
	if !approve {
		s.audit.Log("local", "elevated_reject", id, "rejected")
		writeJSON(w, 200, req)
		return
	}
	s.audit.Log("local", "elevated_approve", id+" "+req.Action+" "+req.Name, "approved")
	go s.runElevated(req)
	writeJSON(w, 200, req)
}
func (s *Server) runElevated(req elevated.Request) {
	data, _ := json.Marshal(req)
	f := filepath.Join(os.TempDir(), "mb-elev-"+req.ID+".json")
	if err := os.WriteFile(f, data, 0600); err != nil {
		s.elev.Finish(req.ID, err.Error(), false)
		return
	}
	defer func() { _ = os.Remove(f) }()
	exe, _ := os.Executable()
	helper := filepath.Join(filepath.Dir(exe), "musebridge-elevated.exe")
	ps := "Start-Process -FilePath '" + helper + "' -ArgumentList '" + f + "' -Verb RunAs -Wait -WindowStyle Hidden"
	cmd := exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps)
	procwin.Hide(cmd) // only the UAC prompt may show, never a console flash
	out, err := cmd.CombinedOutput()
	ok := err == nil
	res := strings.TrimSpace(string(out))
	if err != nil {
		res += err.Error()
	}
	s.elev.Finish(req.ID, res, ok)
	s.audit.Log("local", "elevated_result", req.ID+" "+res, map[bool]string{true: "ok", false: "failed"}[ok])
}
