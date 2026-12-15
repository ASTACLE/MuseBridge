package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

func (s *Server) localElevatedHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		reqs := s.elev.List()
		type row struct {
			elevated.Request
			Title string `json:"title,omitempty"`
		}
		rows := make([]row, len(reqs))
		for i, q := range reqs {
			rows[i] = row{Request: q}
			if q.Action == "diagnose" {
				rows[i].Title = elevated.Title(q)
			}
		}
		writeJSON(w, 200, map[string]any{"requests": rows})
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

func elevatedDiagnoseCommand(helper string, req elevated.Request) string {
	args := elevated.DiagnoseArgs(req)
	quoted := make([]string, len(args))
	for i, a := range args {
		// Embedded double quotes: Start-Process joins
		// ArgumentList with spaces and does not quote values.
		quoted[i] = psQuote(`"` + a + `"`)
	}
	return "Start-Process -FilePath " + psQuote(helper) +
		" -ArgumentList @(" + strings.Join(quoted, ",") + ")" +
		" -Verb RunAs -Wait -WindowStyle Hidden"
}

// diagnoseMu serializes diagnose runs: one fixed result pipe.
var diagnoseMu sync.Mutex

// runDiagnose: create the one-shot result pipe before launching
// the helper, verify the pipe client is the helper executable,
// then collect the bounded result. No secret travels on any
// command line. UAC denied/timeout fails cleanly; no retry.
func (s *Server) runDiagnose(req elevated.Request) {
	diagnoseMu.Lock()
	defer diagnoseMu.Unlock()
	ln, err := elevated.ListenPipe(elevated.ResultPipeName)
	if err != nil {
		s.elev.Finish(req.ID, "创建结果管道失败："+err.Error(), false)
		s.audit.Log("local", "elevated_diagnose_result", req.ID+" pipe listen failed", "failed")
		return
	}
	defer func() { _ = ln.Close() }()
	exe, _ := os.Executable()
	helper := filepath.Join(filepath.Dir(exe), "musebridge-elevated.exe")
	type pipeResult struct {
		out string
		ok  bool
		err error
	}
	resCh := make(chan pipeResult, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			resCh <- pipeResult{err: err}
			return
		}
		defer func() { _ = conn.Close() }()
		if err := elevated.VerifyPipeClient(conn, helper); err != nil {
			resCh <- pipeResult{err: err}
			return
		}
		out, ok, err := elevated.ReadPipeResult(conn)
		resCh <- pipeResult{out: out, ok: ok, err: err}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ps := elevatedDiagnoseCommand(helper, req)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps)
	procwin.Hide(cmd)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		res := "UAC 未批准、超时或提权助手启动失败，诊断没有执行。" +
			strings.TrimSpace(string(out)) + runErr.Error()
		s.elev.Finish(req.ID, res, false)
		s.audit.Log("local", "elevated_diagnose_result", req.ID+" "+req.DiagKind+" uac-denied-or-launch-failed", "failed")
		return
	}
	select {
	case pr := <-resCh:
		if pr.err != nil {
			s.elev.Finish(req.ID, "结果回传校验失败："+pr.err.Error(), false)
			s.audit.Log("local", "elevated_diagnose_result", req.ID+" "+req.DiagKind+" pipe-verify-failed", "failed")
			return
		}
		s.elev.Finish(req.ID, pr.out, pr.ok)
		s.audit.Log("local", "elevated_diagnose_result",
			fmt.Sprintf("%s %s %d bytes", req.ID, req.DiagKind, len(pr.out)),
			map[bool]string{true: "ok", false: "failed"}[pr.ok])
	case <-time.After(30 * time.Second):
		s.elev.Finish(req.ID, "提权助手已退出但结果没有回传，诊断结果丢失，请重新申请。", false)
		s.audit.Log("local", "elevated_diagnose_result", req.ID+" "+req.DiagKind+" pipe-timeout", "failed")
	}
}

func (s *Server) runElevated(req elevated.Request) {
	if req.Action == "diagnose" {
		s.runDiagnose(req)
		return
	}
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

// Cloud diagnose request: a Muse account asks, the user approves
// on the MB card, then UAC. Creation alone grants nothing — the
// request sits pending until both human gates pass. Only
// action=diagnose is accepted here; write actions stay local.
func (s *Server) diagnoseCreateHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req elevated.Request
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeAPIError(w, 400, "bad json")
		return
	}
	if req.Action != "diagnose" {
		writeAPIError(w, 400, "only diagnose may be requested from a Muse account")
		return
	}
	req.ID, req.Status, req.Result = "", "", ""
	req.Requester = tok.ID
	created, err := s.elev.Create(req)
	if err != nil {
		writeAPIError(w, 400, err.Error())
		return
	}
	s.audit.Log(tok.ID, "elevated_diagnose_request",
		fmt.Sprintf("%s %s drive=%s log=%s count=%d level=%s state=%s key=%s %s",
			created.ID, created.DiagKind, created.Drive, created.Log,
			created.Count, created.Level, created.State, created.Key, created.Purpose), "pending")
	writeJSON(w, 200, created)
}

// Result polling: only the requesting account may read its own
// diagnostic result.
func (s *Server) diagnoseGetHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	req, ok := s.elev.Get(r.PathValue("id"))
	if !ok || req.Requester != tok.ID {
		writeAPIError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, 200, req)
}
