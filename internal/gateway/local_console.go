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
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/files"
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
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req localExecRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.TokenID) == "" {
		http.Error(w, "token_id is required", http.StatusBadRequest)
		return
	}
	tok, err := s.tokens.Get(req.TokenID)
	if err != nil {
		http.Error(w, "token not found", http.StatusNotFound)
		return
	}
	if tok.Status != token.StatusActive {
		http.Error(w, "token is disabled", http.StatusForbidden)
		return
	}
	if !tok.Scopes.Allows(token.OpExec) {
		http.Error(w, "token does not allow exec", http.StatusForbidden)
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
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := r.PathValue("job_id")
	if s.jobs.Snapshot(id) == nil {
		http.Error(w, "job not found", http.StatusNotFound)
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
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := r.PathValue("job_id")
	job := s.jobs.Snapshot(id)
	if job == nil {
		http.Error(w, "job not found", http.StatusNotFound)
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
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
		http.Error(w, err.Error(), http.StatusInternalServerError)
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
func (s *Server) defaultRoot() string {
	if _, ok := s.roots.Dir("muse"); ok {
		return "muse"
	}
	if aliases := s.roots.Aliases(); len(aliases) > 0 {
		return aliases[0]
	}
	return "muse"
}

// localFilesListHandler answers GET /local/v1/files/list?root&path:
// the directory listing for the file browser. The path goes
// through the guard (inside the root, no escape); there is no
// token scope to check, because the local UI is trusted.
func (s *Server) localFilesListHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	root := r.URL.Query().Get("root")
	if root == "" {
		root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(root, r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, err)
		return
	}
	withSizes := r.URL.Query().Get("with_sizes") == "1" || r.URL.Query().Get("with_sizes") == "true"
	res, err := files.ListDir(r.Context(), s.mcp, abs, withSizes)
	if err != nil {
		writeError(w, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []files.Entry{}
	}
	writeJSON(w, http.StatusOK, res)
}

// localFilesReadHandler answers GET /local/v1/files/read?root&path:
// one text file's content for the file browser (same 1.5 MB read
// limit as the Muse-facing read; raw binary reads stay unsupported).
func (s *Server) localFilesReadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Query().Get("raw") == "1" {
		http.Error(w, "raw binary read is not supported in this version", http.StatusNotImplemented)
		return
	}
	root := r.URL.Query().Get("root")
	if root == "" {
		root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(root, r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, err)
		return
	}
	offset := parseIntQuery(r, "offset", 0)
	limit := parseIntQuery(r, "limit", 0)
	res, err := files.ReadFile(r.Context(), s.mcp, abs, offset, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"content":      string(res.Content),
		"edit_version": res.Version,
		"size":         res.Size,
		"truncated":    res.Truncated,
	})
}

// localFilesSearchHandler answers POST /local/v1/files/search: name
// or content search inside one (sub-)directory, with the same
// paging as the Muse-facing search. Callers scope the search to
// one project directory; a whole-root content search is too slow
// to use.
func (s *Server) localFilesSearchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req searchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Root == "" {
		req.Root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(req.Root, req.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if req.Cursor != "" {
		n, err := strconv.Atoi(req.Cursor)
		if err != nil || n < 0 {
			http.Error(w, "bad cursor", http.StatusBadRequest)
			return
		}
		offset = n
	}
	mode := req.Mode
	if mode == "" {
		mode = "name"
	}
	var results []files.SearchResult
	switch mode {
	case "name":
		if req.Name == "" {
			http.Error(w, "name is required for name search", http.StatusBadRequest)
			return
		}
		results, err = files.SearchName(r.Context(), s.mcp, abs, req.Name, req.Extensions, offset+limit+1)
		if err != nil {
			writeError(w, err)
			return
		}
	case "content":
		if req.Name == "" {
			http.Error(w, "name (the content pattern) is required for content search", http.StatusBadRequest)
			return
		}
		results, err = files.SearchContent(r.Context(), s.mcp, abs, req.Name, offset+limit+1)
		if err != nil {
			writeError(w, err)
			return
		}
	default:
		http.Error(w, "mode must be name or content", http.StatusBadRequest)
		return
	}
	var page []files.SearchResult
	nextCursor := ""
	if len(results) > offset+limit {
		page = results[offset : offset+limit]
		nextCursor = strconv.Itoa(offset + limit)
	} else if offset < len(results) {
		page = results[offset:]
	} else {
		page = []files.SearchResult{}
	}
	if page == nil {
		page = []files.SearchResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": page, "cursor": nextCursor,
	})
}

// toolGroup sorts a 1MCP tool name into its backend group by prefix
// (the tools/list answer carries no group field).
func toolGroup(name string) string {
	switch {
	case strings.HasPrefix(name, "files_"):
		return "files"
	case strings.HasPrefix(name, "dc_"):
		return "dc"
	case strings.HasPrefix(name, "win_"):
		return "win"
	case strings.HasPrefix(name, "git_"):
		return "git"
	case strings.HasPrefix(name, "serena_"):
		return "serena"
	case strings.HasPrefix(name, "ctx7_"):
		return "ctx7"
	default:
		return "other"
	}
}

// localToolsHandler answers GET /local/v1/tools: the gateway tools
// Muse can call (with their tiers, for the catalog page) plus the
// live 1MCP tool list grouped by backend. A down 1MCP answers 502,
// the same as the file routes.
func (s *Server) localToolsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tools, err := s.mcp.ToolsList(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	groups := map[string]int{}
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		g := toolGroup(t.Name)
		groups[g]++
		out = append(out, map[string]any{"name": t.Name, "group": g})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["name"].(string) < out[j]["name"].(string)
	})
	gatewayTools := make([]map[string]any, 0, len(activity.Tools)+1)
	gatewayTools = append(gatewayTools, map[string]any{
		"name": "report", "tier": activity.TierAllow, "locked": true,
	})
	for _, name := range activity.Tools {
		gatewayTools = append(gatewayTools, map[string]any{
			"name": name, "tier": s.act.Tier(name),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway": gatewayTools,
		"total":   len(tools), "groups": groups, "tools": out,
	})
}

// maskedMCPAddr hides the tailnet hostname in the 1MCP endpoint
// (the connection page shows the scheme, port and path, which is
// what identifies the segment, without putting the machine's
// tailnet name into a UI answer).
func maskedMCPAddr(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() == "" {
		return addr
	}
	host := "<tailnet>"
	if p := u.Port(); p != "" {
		host += ":" + p
	}
	u.Host = host
	return u.String()
}

// localConnectionHandler answers GET /local/v1/connection: the
// connection page's facts — gateway address and version, the
// configured roots, and whether 1MCP answers (with its live tool
// count). A down 1MCP is reported in the body, not as an HTTP
// error: the page's job is to show which segment is broken.
func (s *Server) localConnectionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tools, err := s.mcp.ToolsList(ctx)
	mcpInfo := map[string]any{
		"endpoint":  maskedMCPAddr(s.mcp.Endpoint()),
		"reachable": err == nil,
	}
	if err == nil {
		mcpInfo["tools"] = len(tools)
	} else {
		msg := err.Error()
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		mcpInfo["error"] = msg
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway_addr": s.cfg.Addr,
		"version":      config.Version,
		"api_version":  config.APIVersion,
		"data_dir":     s.cfg.DataDir,
		"roots":        s.roots.Aliases(),
		"mcp":          mcpInfo,
	})
}
