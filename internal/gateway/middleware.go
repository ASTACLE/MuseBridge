package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// middleware.go: token authentication for the /api/v1/ routes (design
// doc section 1.5 and section 2.1). Every Muse-facing route except
// /api/v1/health requires a Bearer token; the token is checked against
// the SHA-256 hashes in the token store, with constant-time comparison
// (see internal/token). Health stays unauthenticated: it returns only
// ok and the API version and exposes nothing. The embedded frontend
// and the /local/v1/ token-management routes are the local UI on
// loopback; they take no Bearer token (token management never goes
// through a Muse-facing route).

// unauthLimiter caps unauthenticated /api/v1/ attempts and, just
// as importantly, their audit lines. Root cause of the audit
// disk-fill P0: every failed auth wrote one audit line BEFORE the
// limiter was consulted, and requireScope had no limiter at all,
// so a request flood grew audit.log without bound (the 429 only
// capped the response code, never the writes). Now one decision
// drives both: past unauthAuditPerMinute failures in a window,
// individual lines are suppressed and counted, and the count is
// emitted as one aggregate line per unauthAggregateEvery
// suppressed failures (plus the remainder when the window rolls).
// Audit volume from unauthenticated traffic is therefore bounded
// no matter the request rate, while the first failures and the
// total volume stay visible. Responses keep the old contract:
// 1000 failures per 60 seconds, then 429. Only failed auth
// counts, so a valid token never trips it.
const (
	unauthLimitPerMinute = 1000
	unauthAuditPerMinute = 10
	unauthAggregateEvery = 1000
)

type unauthLimiter struct {
	mu          sync.Mutex
	windowStart time.Time
	count       int
	audited     int
	suppressed  int
}

// unauthDecision is recordFailure's verdict for one failed auth.
type unauthDecision struct {
	exceeded   bool // answer 429 instead of 401/403
	audit      bool // write this failure's own audit line
	suppressed int  // >0: write one aggregate line for this many suppressed failures
}

func (l *unauthLimiter) recordFailure(now time.Time) unauthDecision {
	l.mu.Lock()
	defer l.mu.Unlock()
	var d unauthDecision
	if l.windowStart.IsZero() || now.Sub(l.windowStart) >= time.Minute {
		d.suppressed = l.suppressed // flush last window's remainder
		l.windowStart = now
		l.count = 0
		l.audited = 0
		l.suppressed = 0
	}
	l.count++
	d.exceeded = l.count > unauthLimitPerMinute
	if l.audited < unauthAuditPerMinute {
		l.audited++
		d.audit = true
	} else {
		l.suppressed++
		if l.suppressed >= unauthAggregateEvery {
			d.suppressed += l.suppressed
			l.suppressed = 0
		}
	}
	return d
}

// rejectUnauth answers a failed authentication through the
// limiter: audit (individual or aggregate) is decided before any
// line is written, and every auth-guarded wrapper — requireAuth,
// requireOp and requireScope — goes through here so no route can
// bypass the bound.
func (s *Server) rejectUnauth(w http.ResponseWriter, r *http.Request, status int) {
	d := s.unauth.recordFailure(time.Now())
	if d.suppressed > 0 {
		s.auditLog("", audit.OpTokenAuthFail,
			fmt.Sprintf("aggregated %d suppressed unauthenticated failures", d.suppressed), "unauthorized")
	}
	if d.audit {
		s.auditLog("", audit.OpTokenAuthFail, r.Method+" "+r.URL.Path, "unauthorized")
	}
	if d.exceeded {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many unauthenticated requests"})
		return
	}
	writeJSON(w, status, map[string]any{"error": http.StatusText(status)})
}

// authenticate checks the Authorization header and returns the token
// (nil + a status when it fails). The plaintext is never logged.
func (s *Server) authenticate(r *http.Request) (*token.Token, int) {
	plain := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if r.Header.Get("Authorization") == "" || plain == "" || plain == r.Header.Get("Authorization") {
		return nil, http.StatusUnauthorized
	}
	tok, err := s.tokens.Authenticate(plain)
	if err != nil {
		if errors.Is(err, token.ErrTokenDisabled) {
			return nil, http.StatusForbidden
		}
		return nil, http.StatusUnauthorized
	}
	return tok, 0
}

// reviewerAllowedPath is the whole surface a reviewer-role
// token (cloud independent-review process) may reach: read the
// grey queue, deliver a verdict, and whoami. Everything else —
// report, roots, heartbeat, node status, mesh, files, exec —
// is 403 at the middleware layer, before any handler runs, so
// a leaked reviewer credential cannot be repurposed as a
// worker even if its scopes were somehow widened.
func reviewerAllowedPath(path string) bool {
	switch path {
	case "/api/v1/approvals/review-queue", "/api/v1/whoami":
		return true
	}
	const prefix = "/api/v1/approvals/"
	if strings.HasPrefix(path, prefix) && strings.HasSuffix(path, "/review") {
		id := strings.TrimSuffix(strings.TrimPrefix(path, prefix), "/review")
		return id != "" && !strings.Contains(id, "/")
	}
	return false
}

// rejectReviewerOutOfScope answers 403 when a reviewer token
// reaches outside its three routes. Returns true when it
// answered (caller must stop). Applied in every auth wrapper
// (requireAuth/requireOp/requireScope) so no route family can
// forget it. The 403 is unconditional, but its audit lines go
// through the same aggregate limiter as unauthenticated
// failures: a leaked/misbehaving reviewer credential flooding
// out-of-scope routes must not grow audit.log without bound —
// the first failures per minute are logged individually, the
// rest are counted into aggregate lines.
func (s *Server) rejectReviewerOutOfScope(w http.ResponseWriter, r *http.Request, tok *token.Token) bool {
	if tok.EffectiveRole() != token.RoleReviewer || reviewerAllowedPath(r.URL.Path) {
		return false
	}
	d := s.reviewerAudit.recordFailure(time.Now())
	if d.suppressed > 0 {
		s.auditLog(tok.ID, audit.OpTokenAuth,
			fmt.Sprintf("aggregated %d suppressed reviewer out-of-scope failures", d.suppressed),
			"forbidden: reviewer role")
	}
	if d.audit {
		s.auditLog(tok.ID, audit.OpTokenAuth, r.Method+" "+r.URL.Path, "forbidden: reviewer role")
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "审查者身份只能访问审查队列和裁决接口"})
	return true
}

// requireAuth wraps a handler that needs any valid token (no
// operation switch), for example /api/v1/roots. Every check — pass
// or fail — writes one audit line (design doc section 3 item 10);
// the plaintext is never logged, only the token id.
func (s *Server) requireAuth(next func(w http.ResponseWriter, r *http.Request, tok *token.Token)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, status := s.authenticate(r)
		if status != 0 {
			s.rejectUnauth(w, r, status)
			return
		}
		if s.rejectReviewerOutOfScope(w, r, tok) {
			return
		}
		if isTransferRequest(r) {
			// Authenticated 256 MiB upload/download: lift the
			// ordinary request deadlines (see server.go). Only
			// after auth, so an unauthenticated slow body still
			// dies on the ordinary read deadline.
			extendTransferDeadlines(w)
		}
		// Polling endpoints (node claim/status/whoami) run every few
		// seconds; auditing each success would bury real mesh audit
		// entries. Failures above are still audited.
		if !isPollPath(r.URL.Path) {
			s.auditLog(tok.ID, audit.OpTokenAuth, r.Method+" "+r.URL.Path, "ok")
		}
		next(w, r, tok)
	}
}

func isPollPath(path string) bool {
	switch path {
	case "/api/v1/node/jobs/claim", "/api/v1/node/status", "/api/v1/whoami", "/api/v1/heartbeat", "/api/v1/approvals/review-queue":
		return true
	}
	return false
}

// requireOp wraps a handler that needs a valid token with op
// switched on, the tool's tier not blocked, and a fresh progress
// report (the report-or-no-call rule, 2026-12-08). A token with
// the switch off gets 403; a blocked tool gets 403; a missing or
// stale report gets 403 with instructions Muse can act on.
func (s *Server) requireOp(op token.Op, tool string, next func(w http.ResponseWriter, r *http.Request, tok *token.Token)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, status := s.authenticate(r)
		if status != 0 {
			s.rejectUnauth(w, r, status)
			return
		}
		if s.rejectReviewerOutOfScope(w, r, tok) {
			return
		}
		s.auditLog(tok.ID, audit.OpTokenAuth, r.Method+" "+r.URL.Path, "ok")
		if !tok.Scopes.Allows(op) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "token does not allow " + string(op)})
			return
		}
		if s.act.Tier(tool) == activity.TierBlock {
			s.auditLog(tok.ID, audit.OpToolBlocked, tool, "blocked")
			s.act.Record(activity.Event{TokenID: tok.ID, Tool: tool, Status: "blocked", TaskID: peekTaskID(r), ReasonCode: "tool_blocked", NextStep: "在工具设置里打开这个工具，或换一种做法"})
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "tool " + tool + " is blocked in MuseBridge tool settings",
			})
			return
		}
		taskID := peekTaskID(r)
		if activity.NeedsTask(tool) {
			if _, why, code, next := s.act.ValidateTaskCoded(taskID, tok.ID); why != "" {
				s.auditLog(tok.ID, audit.OpToolBlocked, tool, "no valid task_id")
				s.act.Record(activity.Event{TokenID: tok.ID, Tool: tool, Status: "blocked", TaskID: taskID, Detail: why, ReasonCode: code, NextStep: next})
				writeJSON(w, http.StatusForbidden, map[string]any{"error": why})
				return
			}
		}
		if activity.NeedsTask(tool) {
			if dirs := s.act.TakeDirectives(taskID); len(dirs) > 0 {
				texts := make([]string, len(dirs))
				for i, d := range dirs {
					texts[i] = d.Text
				}
				msg := "user directive (steering from MuseBridge, follow it before continuing): " + strings.Join(texts, " | ")
				s.act.Record(activity.Event{TokenID: tok.ID, Tool: tool, Status: "blocked", TaskID: taskID, Detail: msg, ReasonCode: "directive", NextStep: "先按你的纠偏指令调整，再继续"})
				writeJSON(w, http.StatusConflict, map[string]any{"error": msg, "user_directives": texts})
				return
			}
		}
		if _, fresh := s.act.FreshReport(tok.ID); !fresh {
			s.auditLog(tok.ID, audit.OpToolBlocked, tool, "no fresh progress report")
			s.act.Record(activity.Event{TokenID: tok.ID, Tool: tool, Status: "blocked", TaskID: taskID, ReasonCode: "report_expired", NextStep: "先刷新汇报再重试"})
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "progress report required: POST /api/v1/report with {project, progress, doing, purpose} before calling tools, and refresh it while you work",
			})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), taskIDKey{}, taskID)), tok)
	}
}

type taskIDKey struct{}

// taskIDFrom returns the task id the middleware extracted.
func taskIDFrom(r *http.Request) string {
	if v, ok := r.Context().Value(taskIDKey{}).(string); ok {
		return v
	}
	return ""
}

// peekTaskID extracts task_id from the query string or JSON body
// without consuming the body for the handler. The field is a
// gateway-level attribution field: handlers decode their own
// structs and never forward it to 1MCP.
func peekTaskID(r *http.Request) string {
	if id := r.URL.Query().Get("task_id"); id != "" {
		return id
	}
	if r.Body == nil || r.Method == http.MethodGet {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, (10<<20)+(1<<20)))
	if err != nil {
		return ""
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var probe struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(body, &probe)
	return probe.TaskID
}

// authorizePath resolves (root, rel) through the path guard and then
// checks the result against the token's allowed directory subtrees.
// A path outside the token's subtrees is 400 (design doc section 2.1:
// directory out of scope). It writes the error itself and reports
// whether the caller may continue.
func (s *Server) authorizePath(w http.ResponseWriter, r *http.Request, tok *token.Token, root, rel string) (string, bool) {
	abs, err := s.resolveTokenPath(tok, root, rel)
	if err != nil {
		if errors.Is(err, errOutsideTokenScope) {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return "", false
		}
		writeError(w, err)
		return "", false
	}
	return abs, true
}

// requireScope wraps a handler that needs a valid token with op
// switched on, but no tool-tier or report check. Used for checking
// and cancelling a running job.
func (s *Server) requireScope(op token.Op, next func(w http.ResponseWriter, r *http.Request, tok *token.Token)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, status := s.authenticate(r)
		if status != 0 {
			s.rejectUnauth(w, r, status)
			return
		}
		if s.rejectReviewerOutOfScope(w, r, tok) {
			return
		}
		if !tok.Scopes.Allows(op) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "token does not allow " + string(op)})
			return
		}
		next(w, r, tok)
	}
}
