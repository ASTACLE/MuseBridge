package gateway

import (
	"net/http"
	"strconv"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/policy"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// exec_handlers.go: POST /api/v1/exec (submit a command), GET
// /api/v1/exec/{job_id} (check a job, long-polling), POST
// /api/v1/exec/{job_id}/cancel. Approval belongs to the Muse app
// (2026-12-08): once the token switch, authorized directory, tool
// tier and fresh-report checks pass, the job runs at once. The
// gateway starts the launcher directly with os/exec (see
// internal/exec); a job whose launcher is unavailable is refused,
// never run bare.

// execRequest is the POST /api/v1/exec body.
type execRequest struct {
	Root       string   `json:"root"`
	Cwd        string   `json:"cwd"`
	Mode       string   `json:"mode"`
	Program    string   `json:"program"`
	Args       []string `json:"args"`
	Command    string   `json:"command"`
	Reason     string   `json:"reason"`
	TimeoutSec int      `json:"timeout_sec"`
	WaitMs     int      `json:"wait_ms"`
	ApprovalID string   `json:"approval_id"`
	TaskID     string   `json:"-"`
}

func (s *Server) execSubmitHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req execRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.TaskID = taskIDFrom(r)
	if !s.checkPolicy(w, tok, policy.Request{
		Tool: "exec", Command: req.Command, Program: req.Program, Args: req.Args,
		Dir: req.Root + "/" + req.Cwd, TokenID: tok.ID, TaskID: req.TaskID,
	}, req.ApprovalID) {
		return
	}
	s.act.MarkCompute(req.TaskID)
	// Git snapshot BEFORE submitting: fast jobs finish inside
	// submitExec's wait, a later snapshot would already contain
	// their edits and the per-file lines would never appear.
	var beforeGit map[string]gitFileStat
	if cwdAbs, err := s.resolveTokenPath(tok, req.Root, req.Cwd); err == nil {
		beforeGit = gitSnapshot(cwdAbs)
	}
	start := time.Now()
	var release func()
	if isHeavyCommand(req) {
		release = s.acquireExecSlot(req.Root+"/"+req.Cwd, taskIDFrom(r))
	}
	job, status, msg := s.submitExec(tok, req)
	if release != nil {
		if status != 0 {
			release()
		} else {
			s.releaseWhenDone(job.ID, release)
		}
	}
	if status != 0 {
		s.recordCallTask(tok, taskIDFrom(r), "exec", execTarget(req), start, 0, 0, 0, "error", "")
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	evID := s.recordCallTask(tok, taskIDFrom(r), "exec", execTarget(req), start, 0, 0, 0, "running", "")
	s.act.UpdateEventOutput(evID, "", "running")
	s.watchExecWithDiff(evID, job.ID, tok.ID, taskIDFrom(r), job.Cwd, beforeGit)
	writeJSON(w, http.StatusOK, s.execView(job.ID))
}

// execTarget is the short command text shown in the activity feed.
func execTarget(req execRequest) string {
	if req.Command != "" {
		return req.Command
	}
	return req.Program
}

// execView merges one job with its execution result: running jobs
// show running with partial output, finished jobs show
// done/failed/cancelled/timeout with the exit code and full output.
func (s *Server) execView(jobID string) map[string]any {
	job := s.jobs.Snapshot(jobID)
	if job == nil {
		return map[string]any{"job_id": jobID, "status": "not_found"}
	}
	m := map[string]any{
		"job_id": job.ID,
		"status": "running",
		"output": "",
	}
	if res := s.runner.Get(job.ID); res != nil {
		m["status"] = res.Status
		if res.ExitCode != nil {
			m["exit_code"] = *res.ExitCode
		}
		m["output"] = res.Output
		m["launcher_error"] = res.LauncherError
		if res.Sandbox != nil {
			m["sandbox"] = res.Sandbox
		}
	}
	return m
}

func (s *Server) execGetHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("job_id")
	job := s.jobs.Snapshot(id)
	if job == nil || job.TokenID != tok.ID {
		writeAPIError(w, http.StatusNotFound, "job not found")
		return
	}
	waitMs := 20000
	if q := r.URL.Query().Get("wait_ms"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n >= 0 {
			waitMs = n
		}
	}
	if waitMs > 20000 {
		waitMs = 20000
	}
	writeJSON(w, http.StatusOK, s.pollExecView(id, waitMs))
}

func (s *Server) execCancelHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("job_id")
	job := s.jobs.Snapshot(id)
	if job == nil || job.TokenID != tok.ID {
		writeAPIError(w, http.StatusNotFound, "job not found")
		return
	}
	body, status, msg := s.cancelExecJob(job)
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, body)
}
