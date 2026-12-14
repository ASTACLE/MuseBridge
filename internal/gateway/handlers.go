package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/mcp"
	"github.com/ASTACLE/MuseBridge/internal/policy"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Handlers for the step 3 file gateway (design doc section 2.1).
// Token auth (step 4) wraps every handler in router.go: each handler
// receives the already-authenticated token, checks the operation
// switch in the wrapper, and checks the path against the token's
// allowed directory subtrees here. The backend still only listens on
// loopback/Link, so only this machine and Link peers can
// reach these routes at all.

// parseRootPath resolves the root alias and relative path from a
// request, through the path guard.
func (s *Server) parseRootPath(root, rel string) (string, error) {
	return s.guard.Resolve(root, rel)
}

func (s *Server) rootsHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	allowed, err := files.AllowedDirs(r.Context(), s.mcp)
	if err != nil {
		writeError(w, err)
		return
	}
	var names []string
	for _, a := range s.roots.Aliases() {
		if dir, ok := s.roots.Dir(a); ok && files.RootAllowed(dir, allowed) {
			names = append(names, a)
		}
	}
	if names == nil {
		names = []string{}
	}
	// The alias is offered per operation only where the token has
	// that switch on and actually has a subtree to use it on.
	group := func(op token.Op) []string {
		if tok.Scopes.Allows(op) && len(tok.Roots) > 0 {
			return names
		}
		return []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"search": group(token.OpSearch), "read": group(token.OpRead),
		"write": group(token.OpWrite),
		"exec":  tok.Scopes.Allows(token.OpExec), "version": "1",
	})
}

func (s *Server) listHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	abs, ok := s.authorizePath(w, r, tok, r.URL.Query().Get("root"), r.URL.Query().Get("path"))
	if !ok {
		return
	}
	withSizes := r.URL.Query().Get("with_sizes") == "1" || r.URL.Query().Get("with_sizes") == "true"
	start := time.Now()
	res, err := files.ListDir(r.Context(), s.mcp, abs, withSizes)
	if err != nil {
		s.recordCallTask(tok, taskIDFrom(r), "list", r.URL.Query().Get("path"), start, 0, 0, 0, "error", "")
		writeError(w, err)
		return
	}
	s.recordCallTask(tok, taskIDFrom(r), "list", r.URL.Query().Get("path"), start, 0, 0, 0, "ok", "")
	if res.Entries == nil {
		res.Entries = []files.Entry{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) readHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if r.URL.Query().Get("raw") == "1" {
		// No 1MCP tool returns raw bytes safely: files read_text_file
		// is text-only and crashes its backend on binaries (measured
		// 2026-12-08). Raw binary reads are a later step, not this one.
		writeAPIError(w, http.StatusNotImplemented, "raw binary read is not supported in this version")
		return
	}
	abs, ok := s.authorizePath(w, r, tok, r.URL.Query().Get("root"), r.URL.Query().Get("path"))
	if !ok {
		return
	}
	offset := parseIntQuery(r, "offset", 0)
	limit := parseIntQuery(r, "limit", 0)
	start := time.Now()
	res, err := files.ReadFile(r.Context(), s.mcp, abs, offset, limit)
	if err != nil {
		s.recordCallTask(tok, taskIDFrom(r), "read", r.URL.Query().Get("path"), start, 0, 0, 0, "error", "")
		writeError(w, err)
		return
	}
	s.recordCallTask(tok, taskIDFrom(r), "read", r.URL.Query().Get("path"), start, int64(len(res.Content)), 0, 0, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"content":      string(res.Content),
		"edit_version": res.Version,
		"size":         res.Size,
		"truncated":    res.Truncated,
	})
}

// writeRequest is the POST /api/v1/write body.
type writeRequest struct {
	Root       string `json:"root"`
	Path       string `json:"path"`
	Content    string `json:"content"`
	IfVersion  string `json:"if_version"`
	Append     bool   `json:"append"`
	ApprovalID string `json:"approval_id"`
}

func (s *Server) writeHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req writeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	abs, ok := s.authorizePath(w, r, tok, req.Root, req.Path)
	if !ok {
		return
	}
	if err := s.guard.CheckWrite(abs); err != nil {
		writeError(w, err)
		return
	}
	if !s.checkPolicy(w, tok, policy.Request{Tool: "write", Target: abs, Dir: abs, TokenID: tok.ID, TaskID: taskIDFrom(r)}, req.ApprovalID) {
		return
	}
	if owner, ok := s.act.ClaimFile(taskIDFrom(r), abs); !ok {
		s.act.Record(activity.Event{TokenID: tok.ID, TaskID: taskIDFrom(r), Tool: "write", Target: req.Path, Status: "blocked", Detail: "file claimed by task " + owner, ReasonCode: "file_claimed", NextStep: "等另一个任务写完，或换文件/分支"})
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "file is claimed by parallel task " + owner + "; wait for it to finish or work on a different file/branch",
		})
		return
	}
	start := time.Now()
	if req.Append {
		size, err := files.AppendFile(r.Context(), s.mcp, abs, []byte(req.Content))
		if err != nil {
			s.recordCallTask(tok, taskIDFrom(r), "write", req.Path, start, 0, 0, 0, "error", "")
			writeError(w, err)
			return
		}
		s.recordCallTask(tok, taskIDFrom(r), "write", req.Path, start, int64(len(req.Content)), 0, 0, "ok", "")
		s.auditLog(tok.ID, audit.OpFileWrite, req.Root+"/"+req.Path+" (append)", "ok")
		writeJSON(w, http.StatusOK, map[string]any{"size": size, "appended": len(req.Content)})
		return
	}
	oldText := ""
	if old, oerr := files.ReadFile(r.Context(), s.mcp, abs, 0, 0); oerr == nil {
		oldText = string(old.Content)
	}
	ver, err := files.WriteFile(r.Context(), s.mcp, abs, []byte(req.Content), req.IfVersion)
	if err != nil {
		s.recordCallTask(tok, taskIDFrom(r), "write", req.Path, start, 0, 0, 0, "error", "")
		writeError(w, err)
		return
	}
	added, removed := lineDiff(oldText, req.Content)
	s.recordCallTask(tok, taskIDFrom(r), "write", req.Path, start, int64(len(req.Content)), added, removed, "ok", "")
	s.auditLog(tok.ID, audit.OpFileWrite, req.Root+"/"+req.Path, "ok")
	writeJSON(w, http.StatusOK, map[string]any{
		"edit_version": ver, "size": len(req.Content),
	})
}

// mkdirRequest is the POST /api/v1/mkdir body.
type mkdirRequest struct {
	Root       string `json:"root"`
	Path       string `json:"path"`
	ApprovalID string `json:"approval_id"`
}

func (s *Server) mkdirHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req mkdirRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	abs, ok := s.authorizePath(w, r, tok, req.Root, req.Path)
	if !ok {
		return
	}
	if err := s.guard.CheckWrite(abs); err != nil {
		writeError(w, err)
		return
	}
	if !s.checkPolicy(w, tok, policy.Request{Tool: "mkdir", Target: abs, Dir: abs, TokenID: tok.ID, TaskID: taskIDFrom(r)}, req.ApprovalID) {
		return
	}
	start := time.Now()
	if err := files.Mkdir(r.Context(), s.mcp, abs); err != nil {
		s.recordCallTask(tok, taskIDFrom(r), "mkdir", req.Path, start, 0, 0, 0, "error", "")
		writeError(w, err)
		return
	}
	s.recordCallTask(tok, taskIDFrom(r), "mkdir", req.Path, start, 0, 0, 0, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": req.Path})
}

// searchRequest is the POST /api/v1/search body. path is the
// sub-directory under root to search (default: the whole root alias).
// Whole-root searches are too slow to use (the root holds browser
// profiles, node_modules and the like; one whole-root content search
// measured over 16 minutes without finishing on 2026-12-08), so
// callers scope the search to one project directory. path is resolved
// through the same guard as every other path: relative, inside the
// root, no escape.
type searchRequest struct {
	Root       string   `json:"root"`
	Path       string   `json:"path"`
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
	Limit      int      `json:"limit"`
	Cursor     string   `json:"cursor"`
	Mode       string   `json:"mode"`
}

// searchBudget bounds one gateway-side search. A whole-root content
// search measured over 16 minutes (2026-12-08); unbounded, it held
// the serialized MCP client the whole time and its response died on
// the 120s write timeout anyway. On budget expiry the partial hits
// come back with truncated=true instead of nothing.
const searchBudget = 100 * time.Second

// runSearch executes one name/content search under the budget.
// truncated reports a partial scan (budget or caller cancellation);
// err is a real failure with no usable results.
func (s *Server) runSearch(ctx context.Context, mode, abs string, req searchRequest, want int) (results []files.SearchResult, truncated bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, searchBudget)
	defer cancel()
	switch mode {
	case "name":
		results, err = files.SearchName(ctx, s.mcp, abs, req.Name, req.Extensions, want)
	case "content":
		results, err = files.SearchContent(ctx, s.mcp, abs, req.Name, want)
	}
	if errors.Is(err, files.ErrSearchIncomplete) {
		return results, true, nil
	}
	return results, false, err
}

func (s *Server) searchHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req searchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	abs, ok := s.authorizePath(w, r, tok, req.Root, req.Path)
	if !ok {
		return
	}
	// The search scope is the (sub-)directory the caller asked for,
	// resolved through the guard. An empty path means the whole root
	// alias, which is slow; callers should scope to one project.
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
			writeAPIError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		offset = n
	}
	mode := req.Mode
	if mode == "" {
		mode = "name"
	}
	if mode != "name" && mode != "content" {
		writeAPIError(w, http.StatusBadRequest, "mode must be name or content")
		return
	}
	if req.Name == "" {
		writeAPIError(w, http.StatusBadRequest, "name is required for search")
		return
	}
	start := time.Now()
	// Ask for one page past the cursor so the next cursor is known.
	results, truncated, err := s.runSearch(r.Context(), mode, abs, req, offset+limit+1)
	if err != nil {
		writeError(w, err)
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
	s.recordCallTask(tok, taskIDFrom(r), "search", req.Path+" "+req.Name, start, 0, 0, 0, "ok", "")
	resp := map[string]any{"results": page, "cursor": nextCursor}
	if truncated {
		resp["cursor"] = ""
		resp["truncated"] = true
		resp["note"] = "search budget reached; results are partial, scope path to one project directory"
	}
	writeJSON(w, http.StatusOK, resp)
}

// writeError maps a failure to the design doc section 2 status codes:
// 400 bad path, 403 write-protected, 404 missing, 409 (unused here),
// 412 version conflict, 413 file over the 1.5 MB read limit,
// 502 1MCP down.
func writeError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	msg := err.Error()
	switch {
	case errors.Is(err, files.ErrVersionConflict):
		status = http.StatusPreconditionFailed
	case errors.Is(err, files.ErrTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, mcp.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, mcp.ErrOutsideAllowed):
		status = http.StatusBadRequest
	case errors.Is(err, mcp.ErrServiceDown):
		status = http.StatusBadGateway
	case strings.Contains(msg, "unknown root"),
		strings.Contains(msg, "escapes root"),
		strings.Contains(msg, "absolute paths are not allowed"),
		strings.Contains(msg, "path contains NUL"),
		strings.Contains(msg, "resolves outside root"),
		strings.Contains(msg, "outside this token"),
		strings.Contains(msg, "outside the 1MCP allowed directories"),
		strings.Contains(msg, "is required"),
		strings.Contains(msg, "must be switched on"),
		strings.Contains(msg, "must be an absolute path"),
		strings.Contains(msg, "is listed twice"),
		strings.Contains(msg, "at least one allowed directory"),
		strings.Contains(msg, "too long"),
		strings.Contains(msg, "授权目录"),
		strings.Contains(msg, "至少勾一个权限"),
		strings.Contains(msg, "先给这个账号起个名字"),
		strings.Contains(msg, "名字太长了"):
		status = http.StatusBadRequest
	case strings.Contains(msg, "write-protected"):
		status = http.StatusForbidden
	case strings.Contains(msg, "over the"),
		strings.Contains(msg, "must be >="),
		strings.Contains(msg, "not supported"):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"error": msg})
}

// decodeJSON reads a JSON request body (capped at the 10 MiB write cap
// plus headroom) into v. It writes the 400 on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, (10<<20)+(1<<20))
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("bad JSON body: %v", err))
		return false
	}
	return true
}

func parseIntQuery(r *http.Request, key string, def int64) int64 {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}
