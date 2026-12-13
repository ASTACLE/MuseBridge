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

// psQuote single-quotes a string for PowerShell; embedded single
// quotes are doubled, which is PowerShell's only escape inside
// single-quoted strings.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// elevatedCommand builds the RunAs launch line. The approved
// request travels as command-line arguments, never through a
// temp file a same-user process could swap while the UAC
// prompt waits for the user's click.
func elevatedCommand(helper string, req elevated.Request) string {
	args := elevated.Args(req)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = psQuote(a)
	}
	return "Start-Process -FilePath " + psQuote(helper) +
		" -ArgumentList @(" + strings.Join(quoted, ",") + ")" +
		" -Verb RunAs -Wait -WindowStyle Hidden"
}

func (s *Server) runElevated(req elevated.Request) {
	exe, _ := os.Executable()
	helper := filepath.Join(filepath.Dir(exe), "musebridge-elevated.exe")
	ps := elevatedCommand(helper, req)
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
