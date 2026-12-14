// local_console.go: the LOCAL console routes (loopback only, the
// machine's own UI). They take no Bearer token: the person is
// sitting at the machine. They never return token plaintext or
// hashes. Exec submissions run under a token the user picks by
// name in the UI; the gateway looks the token up by id and applies
// its scopes and directory limits exactly as a Muse call would.
// File browsing stays inside the configured roots through the
// path guard; the log endpoint only reads the audit file.

package gateway

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// errOutsideTokenScope is the scope failure resolveTokenPath
// returns when a path sits outside the token's allowed directory
// subtrees (authorizePath maps it to a 400; other resolve errors
// go through writeError).
var errOutsideTokenScope = errors.New("path is outside this token's allowed directories")

// resolveTokenPath resolves (root, rel) through the path guard and
// checks the result against the token's allowed directory subtrees.
// It returns the error instead of writing it, so both the token
// routes and the local console can use it.
func (s *Server) resolveTokenPath(tok *token.Token, root, rel string) (string, error) {
	abs, err := s.parseRootPath(root, rel)
	if err != nil {
		return "", err
	}
	if !tok.AllowsPath(abs) {
		return "", errOutsideTokenScope
	}
	return abs, nil
}

// submitExec runs one exec submission for an already-resolved
// token: validates the request, checks the launcher, records the
// job and starts it at once. It returns the job, or an HTTP status
// plus a message when it refuses. Both the token route
// (/api/v1/exec) and the local console route (/local/v1/exec) use
// it, so a Muse call and a console click run the same code.
func (s *Server) submitExec(tok *token.Token, req execRequest) (*exec.Job, int, string) {
	mode := req.Mode
	if mode == "" {
		mode = "powershell"
	}
	if mode != "powershell" && mode != "cmd" && mode != "direct" {
		return nil, http.StatusBadRequest, "mode must be powershell, cmd or direct"
	}
	if strings.TrimSpace(req.Program) == "" && strings.TrimSpace(req.Command) == "" {
		return nil, http.StatusBadRequest, "program or command is required"
	}
	if mode == "direct" && strings.TrimSpace(req.Command) != "" {
		return nil, http.StatusBadRequest, "direct mode takes program plus args, not a command string"
	}
	timeout := req.TimeoutSec
	if timeout == 0 {
		timeout = 60
	}
	if timeout < 1 || timeout > 300 {
		return nil, http.StatusBadRequest, "timeout_sec must be 1-300"
	}
	waitMs := req.WaitMs
	if waitMs == 0 {
		waitMs = 3000
	}
	if waitMs < 0 || waitMs > 10000 {
		return nil, http.StatusBadRequest, "wait_ms must be 0-10000"
	}
	// The working directory must sit inside this token's allowed
	// subtrees, like every other path.
	cwd, err := s.resolveTokenPath(tok, req.Root, req.Cwd)
	if err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	rootAbs, err := s.parseRootPath(req.Root, "")
	if err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	// A direct call's program and arguments are checked here, so
	// a string-command switch gets a clean 400 instead of a
	// failed job. (A shell command string goes through the
	// script-file route in the runner; there is nothing to check
	// here, and the launcher checks again on arrival.)
	if strings.TrimSpace(req.Command) == "" {
		if err := exec.ValidateInvocation(rootAbs, cwd, req.Program, req.Args); err != nil {
			return nil, http.StatusBadRequest, err.Error()
		}
	}
	// No launcher, no execution: refuse before the job is even
	// recorded, never silently run a bare command.
	if ok, why := s.runner.RunnerAvailable(); !ok {
		s.auditLog(tok.ID, audit.OpExecSubmit, "launcher unavailable: "+why, "refused")
		return nil, http.StatusServiceUnavailable, "launcher unavailable: " + why
	}
	job, err := s.jobs.Add(&exec.Job{
		TokenID: tok.ID, TaskID: req.TaskID, Mode: mode, Program: req.Program, Args: req.Args,
		Command: req.Command, Cwd: cwd, Root: rootAbs, TimeoutSec: timeout,
		Sandbox: s.act.SandboxOn(), NetAllow: s.act.NetAllowlist(),
	})
	if err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	if err := s.runner.Start(job); err != nil {
		return nil, http.StatusInternalServerError, "命令启动失败：" + err.Error()
	}
	if waitMs > 0 {
		s.runner.WaitTerminal(job.ID, time.Duration(waitMs)*time.Millisecond)
	}
	return job, 0, ""
}

// pollExecView long-polls one job until it reaches a terminal
// status or the wait runs out, then returns its view.
func (s *Server) pollExecView(id string, waitMs int) map[string]any {
	deadline := time.Now().Add(time.Duration(waitMs) * time.Millisecond)
	for {
		view := s.execView(id)
		if exec.IsTerminal(view["status"].(string)) {
			return view
		}
		if time.Now().After(deadline) {
			return view
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// cancelExecJob cancels one running job through the runner:
// killing the launcher closes the Job Object handle, which kills
// the whole tree. It returns the answer body, or an HTTP status
// plus a message when the job already finished.
func (s *Server) cancelExecJob(job *exec.Job) (map[string]any, int, string) {
	if res := s.runner.Get(job.ID); res != nil && exec.IsTerminal(res.Status) {
		return nil, http.StatusConflict, "job " + job.ID + " is " + res.Status + " and cannot be cancelled"
	}
	if s.runner.Cancel(job.ID) {
		return map[string]any{"ok": true, "status": exec.StatusCancelled}, 0, ""
	}
	return nil, http.StatusConflict, "job " + job.ID + " is not running"
}

// jobView merges one job with its execution result: the job's own
// fields plus the runner's status, output and exit code. The run
// page uses it; the exec endpoints keep the smaller execView shape.
func (s *Server) jobView(job *exec.Job) map[string]any {
	m := map[string]any{
		"job_id":      job.ID,
		"token_id":    job.TokenID,
		"mode":        job.Mode,
		"program":     job.Program,
		"args":        job.Args,
		"command":     job.Command,
		"cwd":         job.Cwd,
		"root":        job.Root,
		"timeout_sec": job.TimeoutSec,
		"status":      "running",
		"created_at":  job.CreatedAt,
		"output":      "",
	}
	if res := s.runner.Get(job.ID); res != nil {
		m["status"] = res.Status
		if res.ExitCode != nil {
			m["exit_code"] = *res.ExitCode
		}
		m["output"] = res.Output
		m["launcher_error"] = res.LauncherError
	}
	return m
}

// localExecRequest is the POST /local/v1/exec body: the same fields
// as the Muse-facing exec request, plus the token to run under
// (picked by name in the UI; the gateway looks it up by id).
type localExecRequest struct {
	TokenID    string   `json:"token_id"`
	Root       string   `json:"root"`
	Cwd        string   `json:"cwd"`
	Mode       string   `json:"mode"`
	Program    string   `json:"program"`
	Args       []string `json:"args"`
	Command    string   `json:"command"`
	Reason     string   `json:"reason"`
	TimeoutSec int      `json:"timeout_sec"`
	WaitMs     int      `json:"wait_ms"`
}

func (s *Server) localExecSubmitHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req localExecRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.TokenID) == "" {
		writeAPIError(w, http.StatusBadRequest, "token_id is required")
		return
	}
	tok, err := s.tokens.Get(req.TokenID)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "token not found")
		return
	}
	if tok.Status != token.StatusActive {
		writeAPIError(w, http.StatusForbidden, "token is disabled")
		return
	}
	if !tok.Scopes.Allows(token.OpExec) {
		writeAPIError(w, http.StatusForbidden, "token does not allow exec")
		return
	}
	job, status, msg := s.submitExec(tok, execRequest{
		Root: req.Root, Cwd: req.Cwd, Mode: req.Mode, Program: req.Program,
		Args: req.Args, Command: req.Command, Reason: req.Reason,
		TimeoutSec: req.TimeoutSec, WaitMs: req.WaitMs,
	})
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, s.execView(job.ID))
}

func (s *Server) localExecGetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("job_id")
	if s.jobs.Snapshot(id) == nil {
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

func (s *Server) localExecCancelHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("job_id")
	job := s.jobs.Snapshot(id)
	if job == nil {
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

// localJobsHandler answers GET /local/v1/jobs: the most recent
// jobs (newest first) with their command and execution result.
func (s *Server) localJobsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	jobs := s.jobs.Recent(50)
	views := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		views = append(views, s.jobView(j))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs": views, "version": s.jobs.Version(),
	})
}

// localLogsHandler answers GET /local/v1/logs?limit=N: the last N
// audit lines, oldest first. Read-only: it never writes to the
// log file.
func (s *Server) localLogsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	limit := 200
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 500 {
		limit = 500
	}
	entries, err := s.audit.Tail(limit)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []audit.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries, "count": len(entries),
	})
}

// defaultRoot is the root alias the file browser opens on: "muse"
// when configured, else the first configured alias.
