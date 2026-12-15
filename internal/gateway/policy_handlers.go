package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/policy"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// policy_handlers.go: the deterministic rule table wired into the
// gateway (items 2/3/5/6). Write/mkdir/exec pass checkPolicy before
// anything runs:
//   - deny: 403 + pinned security event + structured audit;
//   - ask: a live scoped grant lets it through (audited); otherwise
//     it parks as a payload-bound approval and answers 409 with the
//     approval id — the agent retries the IDENTICAL payload with
//     approval_id after the user decides, and Consume re-verifies
//     the hash, expiry and single use;
//   - allow: runs, structured audit only (readonly/reversible).

func (s *Server) policyMgr() *policy.Manager {
	if s.policy == nil {
		s.policy = policy.NewManager()
	}
	return s.policy
}

// checkPolicy returns true when the call may proceed. When false it
// has already written the response.
func (s *Server) checkPolicy(w http.ResponseWriter, tok *token.Token, req policy.Request, approvalID string) bool {
	dec := policy.Evaluate(req)
	mgr := s.policyMgr()
	polTag := string(dec.Verdict)
	if dec.Rule != "" {
		polTag += ":" + dec.Rule
	}
	auditEv := func(op, result string, security bool) {
		if s.audit != nil {
			s.audit.LogEvent(audit.Event{
				TokenID: tok.ID, Op: op, Detail: strings.Join(dec.Reasons, "；"),
				Result: result, TaskID: req.TaskID, NodeID: req.NodeID, Tool: req.Tool,
				Params: req.FullText(), Policy: polTag, Security: security,
			})
		}
	}
	switch dec.Verdict {
	case policy.Deny:
		mgr.RecordDeny()
		auditEv(audit.OpPolicyDeny, "denied", true)
		s.act.Record(activity.Event{
			TokenID: tok.ID, TaskID: req.TaskID, Tool: req.Tool, Target: req.FullText(),
			Status: "blocked", Security: true, Policy: polTag, Highlight: true,
			Detail: "规则表拒绝：" + strings.Join(dec.Reasons, "；"), ReasonCode: "policy_deny",
			NextStep: "这条是硬拒绝，换一种做法，不要绕",
		})
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "policy deny: " + strings.Join(dec.Reasons, "；"), "policy": dec,
		})
		return false
	case policy.Ask:
		if approvalID != "" {
			if err := mgr.Consume(approvalID, req); err != nil {
				auditEv(audit.OpApproval, "consume_refused: "+err.Error(), true)
				s.act.Record(activity.Event{
					TokenID: tok.ID, TaskID: req.TaskID, Tool: req.Tool, Target: req.FullText(),
					Status: "blocked", Security: true, Policy: polTag, Highlight: true,
					Detail: "审批校验没通过：" + err.Error(), ReasonCode: "approval_invalid",
					NextStep: "按原样重新申请审批，不要改载荷硬闯",
				})
				writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "policy": dec})
				return false
			}
			auditEv(audit.OpApproval, "consumed", false)
			return true
		}
		if mgr.CheckGrant(req, dec) {
			auditEv(audit.OpPolicyAllow, "scoped_grant", false)
			return true
		}
		// Auto-approve scheme 1 (2026-12-14): switch on means
		// independent review, not countdown release. Safe class
		// is approved by the rule table directly; grey parks for
		// the cloud independent-review process; never waits for
		// the user. Switch off or circuit-breaker paused: all
		// wait for the user.
		if s.act.ApprovalMode() == activity.ApprovalFull &&
			dec.Rule != "ask.protected-read" && dec.Rule != "ask.out-of-scope" && dec.Rule != "ask.cross-node" {
			// Full access: most ask-tier actions release unasked.
			// The three ask classes excluded above (protected-read,
			// out-of-scope, cross-node) still card; deny verdicts
			// never reach here (handled above, hard refusal); the
			// sandbox switch is a separate control.
			mgr.RecordFull(req, dec)
			auditEv(audit.OpApproval, "full_access_approved", false)
			s.act.Record(activity.Event{
				TokenID: tok.ID, TaskID: req.TaskID, Tool: "auto-review", Category: "auto-review",
				Target: "完全允许已放行：" + req.FullText(), Status: "ok", Policy: polTag,
				Detail: "完全允许档位：多数动作不问直接放行；读受保护路径、越界、跨节点仍弹卡，deny 硬线直接拒绝，沙箱开关独立", ReasonCode: "full_access_approved",
			})
			return true
		}
		autoClass, autoReason := policy.AutoNever, ""
		if s.act.ApprovalMode() == activity.ApprovalAuto && !mgr.AutoPaused() {
			scr := policy.Screen(req, dec, s.act.NetAllowlist())
			mgr.RecordScreen(scr)
			autoClass, autoReason = scr.Class, scr.Reason
			polTag += ":screen=" + scr.Code
		}
		if autoClass == policy.AutoSafe {
			mgr.RecordAutoSafe(req, dec, autoReason)
			auditEv(audit.OpApproval, "auto_safe_approved: "+autoReason, false)
			s.act.Record(activity.Event{
				TokenID: tok.ID, TaskID: req.TaskID, Tool: "auto-review", Category: "auto-review",
				Target: "自动审查已批准：" + req.FullText(), Status: "ok", Policy: polTag,
				Detail: autoReason, ReasonCode: "auto_review_safe",
			})
			return true
		}
		a := mgr.RequestApproval(req, dec)
		if autoClass == policy.AutoGrey {
			mgr.MarkReviewQueued(a.ID)
			a.ReviewState = "queued"
		}
		auditEv(audit.OpPolicyAsk, "pending_approval "+a.ID, false)
		s.act.Record(activity.Event{
			TokenID: tok.ID, TaskID: req.TaskID, Tool: req.Tool, Target: req.FullText(),
			Status: "blocked", Policy: polTag, Highlight: true,
			Detail: approvalWaitDetail(autoClass, dec), ReasonCode: "approval_pending",
			NextStep: "审批通过后原样重试并带 approval_id；灰区会先送独立审查，审查没批就等小文",
		})
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":      approvalWaitDetail(autoClass, dec) + "。审批通过后原样重试并带 approval_id=" + a.ID,
			"auto_class": string(autoClass), "review_state": a.ReviewState,
			"approval_id": a.ID, "payload_hash": a.PayloadHash, "policy": dec,
			"expires_at": a.ExpiresAt,
		})
		return false
	default:
		mgr.RecordAllow()
		auditEv(audit.OpPolicyAllow, "allowed", false)
		// Scope deviation annotation (item 1): visible, not blocking.
		if req.TaskID != "" {
			if t, ok := s.act.TaskByID(req.TaskID); ok {
				if note := activity.ScopeDeviation(t, firstNonEmpty(req.Target, req.Dir)); note != "" {
					s.act.Record(activity.Event{
						TokenID: tok.ID, TaskID: req.TaskID, Tool: req.Tool, Target: req.FullText(),
						Status: "ok", Policy: polTag, Highlight: true, Detail: note,
						ReasonCode: "scope_deviation", NextStep: "确认这一步的作用域，或更新计划声明",
					})
				}
				if warn := activity.ChurnWarning(t); warn != "" {
					s.act.Record(activity.Event{
						TokenID: tok.ID, TaskID: req.TaskID, Tool: "report", Status: "ok",
						Highlight: true, Detail: warn, ReasonCode: "churn_warning",
					})
				}
			}
		}
		return true
	}
}

func approvalWaitDetail(class policy.AutoClass, dec policy.Decision) string {
	if class == policy.AutoGrey {
		return "已送独立审查（灰区）：" + strings.Join(dec.Reasons, "；") + "；审查没通过就等小文审批"
	}
	return "等小文审批：" + strings.Join(dec.Reasons, "；")
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- local approval UI API ---

func (s *Server) localApprovalsHandler(w http.ResponseWriter, r *http.Request) {
	rs := s.policyMgr().ReviewerStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"pending":            s.policyMgr().Pending(),
		"grants":             s.policyMgr().Grants(),
		"stats":              s.policyMgr().Stats(),
		"auto_records":       s.policyMgr().AutoReviewRecords(),
		"auto_paused":        s.policyMgr().AutoPaused(),
		"review_queue_depth": rs.QueueDepth,
		"reviewer_online":    rs.Online,
		"reviewer_last_seen": rs.LastSeen,
	})
}

type approvalDecideRequest struct {
	Reason string `json:"reason"`
	// GrantScope: "" once | "task" 本任务内同类 | "dir" 本目录同类
	GrantScope  string `json:"grant_scope"`
	GrantTTLMin int    `json:"grant_ttl_min"`
}

func (s *Server) localApprovalDecideHandler(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req approvalDecideRequest
		if r.ContentLength > 0 {
			if !decodeJSON(w, r, &req) {
				return
			}
		}
		id := r.PathValue("id")
		a, err := s.policyMgr().Decide(id, approve, req.Reason)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "approval": a})
			return
		}
		verdict := "approved"
		if !approve {
			verdict = "rejected"
		}
		if approve && (req.GrantScope == "task" || req.GrantScope == "dir") {
			g := policy.Grant{
				TokenID: a.Request.TokenID, Tool: a.Request.Tool, Rule: a.Decision.Rule,
				Program: strings.ToLower(strings.Fields(a.FullText + " ")[0]),
			}
			if req.GrantScope == "task" {
				g.TaskID = a.Request.TaskID
				g.Dir = a.Request.Dir
			} else {
				g.Dir = a.Request.Dir
			}
			ttl := time.Duration(req.GrantTTLMin) * time.Minute
			s.policyMgr().AddGrant(g, ttl)
		}
		if s.audit != nil {
			s.audit.LogEvent(audit.Event{
				TokenID: a.Request.TokenID, Op: audit.OpApproval, Result: verdict,
				Detail: req.Reason, TaskID: a.Request.TaskID, Tool: a.Request.Tool,
				Params: a.FullText, Policy: string(a.Decision.Verdict) + ":" + a.Decision.Rule,
				Security: !approve,
			})
		}
		if !approve {
			// Pinned security anchor + reason rides back to the agent
			// as a directive on its next report/tool call.
			s.act.Record(activity.Event{
				TokenID: a.Request.TokenID, TaskID: a.Request.TaskID, Tool: a.Request.Tool,
				Target: a.FullText, Status: "blocked", Security: true, Highlight: true,
				Detail: "小文拒绝了这次审批" + reasonSuffix(req.Reason), ReasonCode: "approval_rejected",
			})
			if a.Request.TaskID != "" {
				s.act.AddDirective(a.Request.TaskID, "小文拒绝了刚才的审批请求"+reasonSuffix(req.Reason)+"。不要原样重试，换做法或先说明。")
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "approval": a})
	}
}

func reasonSuffix(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return ""
	}
	return "，理由：" + strings.TrimSpace(reason)
}

func (s *Server) localGrantRevokeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ok := s.policyMgr().RevokeGrant(r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
}

// localSecurityStatsHandler: approval pass rate, policy counts,
// stall false-alarm rate — one visible entry (item 5).
func (s *Server) localSecurityStatsHandler(w http.ResponseWriter, r *http.Request) {
	st := s.policyMgr().Stats()
	stall := s.act.StallStats()
	approveRate := 0.0
	if st.Approved+st.Rejected > 0 {
		approveRate = float64(st.Approved) / float64(st.Approved+st.Rejected)
	}
	falseRate := 0.0
	if stall.Episodes > 0 {
		falseRate = float64(stall.FalseAlarms) / float64(stall.Episodes)
	}
	rs := s.policyMgr().ReviewerStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": st, "approval_pass_rate": approveRate,
		"stall": stall, "stall_false_alarm_rate": falseRate,
		"sandbox_on": s.act.SandboxOn(), "net_allowlist": s.act.NetAllowlist(),
		"auto_records":       s.policyMgr().AutoReviewRecords(),
		"auto_paused":        s.policyMgr().AutoPaused(),
		"review_queue_depth": rs.QueueDepth,
		"reviewer_online":    rs.Online,
		"reviewer_last_seen": rs.LastSeen,
	})
}

// --- independent reviewer channel (scheme 1) ---
// The reviewer is the cloud independent-review process: a
// separate process with its own reviewer-role credential and
// isolated context (2026-12-15; no second Muse account). A
// different worker token with exec scope can still review via
// the old path.
// The reviewer sees ONLY the card face: the user's original
// instruction (+ latest follow-up), the current plan step and
// the full action — never the worker's narration or tool
// outputs (isolated context). The requesting token is refused
// as reviewer (token-level separation, not cryptographic
// isolation from a same-user local shell on the cloud node;
// reviewer-token.txt is a protected path on the gateway path),
// deny/never are re-checked server-side at verdict time and
// never enter the queue, and if nobody reviews, the card waits
// for the user (no unreviewed release).

func (s *Server) reviewQueueHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// Polling is the reviewer's heartbeat: without a consumer the
	// grey queue silently waits for the user, so record who polled
	// and when for the local visibility fields. Only polls that
	// declare reviewer intent (?reviewer=1, sent by the musemesh
	// review consumer) count: a worker token merely reading the
	// queue must not light up "reviewer online" (false positive
	// found in independent review). A reviewer-role token needs
	// no flag: polling the queue is its only job.
	if r.URL.Query().Get("reviewer") == "1" || tok.EffectiveRole() == token.RoleReviewer {
		s.policyMgr().RecordReviewerSeen(tok.ID)
	}
	type item struct {
		ApprovalID  string   `json:"approval_id"`
		Instruction string   `json:"instruction"`
		PlanStep    string   `json:"plan_step"`
		FullText    string   `json:"full_text"`
		Rule        string   `json:"rule"`
		Reasons     []string `json:"reasons"`
		Criteria    []string `json:"criteria"`
		ExpiresAt   any      `json:"expires_at"`
	}
	items := []item{}
	for _, a := range s.policyMgr().ReviewQueue(tok.ID) {
		it := item{
			ApprovalID: a.ID, FullText: a.FullText, Rule: a.Decision.Rule,
			Reasons: a.Decision.Reasons, Criteria: policy.ReviewCriteria,
			ExpiresAt: a.ExpiresAt,
		}
		if t, ok := s.act.TaskByID(a.Request.TaskID); ok {
			it.Instruction = t.Instruction
			if n := len(t.FollowUps); n > 0 {
				it.Instruction += "\n后续指令：" + t.FollowUps[n-1]
			}
			if t.CurrentStep >= 1 && t.CurrentStep <= len(t.Plan) {
				it.PlanStep = t.Plan[t.CurrentStep-1].Title
			}
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"queue": items})
}

// Verdict body/reason caps: a verdict is one boolean plus a
// short justification. Anything larger is a bug or abuse, and
// the reason lands in the approval record, audit log and
// activity stream, so it is bounded before it gets there.
const (
	maxReviewVerdictBodyBytes = 16 << 10
	maxReviewReasonRunes      = 2000
)

func (s *Server) reviewVerdictHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// Reviewer-role tokens (cloud independent-review process)
	// judge without any operation scope — that is their whole
	// job. The old path stays: a different worker token with
	// exec scope may also review. The requesting token is
	// refused in ReviewVerdict either way.
	if tok.EffectiveRole() != token.RoleReviewer && !tok.Scopes.Exec {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "审查需要审查者身份，或另一个带执行权限的账号"})
		return
	}
	var req struct {
		// Approve is a pointer on purpose: a missing field is a
		// malformed verdict (400), never a silent reject — a
		// reject feeds the circuit breaker, so a client bug
		// omitting the field must not pause auto-review.
		Approve *bool  `json:"approve"`
		Reason  string `json:"reason"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReviewVerdictBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "裁决请求体太大")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "bad json")
		return
	}
	if req.Approve == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "approve 字段必填（true 批准 / false 拒绝），缺失不算拒绝、也不计熔断"})
		return
	}
	approve := *req.Approve
	if utf8.RuneCountInString(req.Reason) > maxReviewReasonRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "审查理由太长，最多 2000 字"})
		return
	}
	if !approve && strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "审查拒绝必须写理由"})
		return
	}
	if s.act.ApprovalMode() != activity.ApprovalAuto || s.policyMgr().AutoPaused() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "自动审查未开启或已熔断，批准卡等小文"})
		return
	}
	id := r.PathValue("id")
	// Re-classify at verdict time: a never/deny action must not be
	// approvable even if it somehow reached the queue.
	if a, ok := s.policyMgr().Get(id); ok && approve {
		if class, _ := policy.ClassifyAuto(a.Request, a.Decision, s.act.NetAllowlist()); class != policy.AutoGrey {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "这类动作永不自批，只能等小文"})
			return
		}
	}
	a, pausedNow, err := s.policyMgr().ReviewVerdict(id, tok.ID, approve, req.Reason)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	if s.audit != nil {
		verdict := "review_rejected_to_user"
		if approve {
			verdict = "review_approved"
		}
		s.audit.LogEvent(audit.Event{
			TokenID: a.Request.TokenID, Op: audit.OpApproval, Result: verdict,
			Detail: req.Reason + " (reviewer " + tok.ID + ")", TaskID: a.Request.TaskID,
			Tool: a.Request.Tool, Params: a.FullText,
			Policy: string(a.Decision.Verdict) + ":" + a.Decision.Rule, Security: !approve,
		})
	}
	if approve {
		s.act.Record(activity.Event{
			TokenID: a.Request.TokenID, TaskID: a.Request.TaskID, Tool: "auto-review",
			Category: "auto-review", Target: "独立审查已批准：" + a.FullText,
			Status: "ok", Detail: req.Reason, ReasonCode: "auto_review_approved",
		})
	} else {
		s.act.Record(activity.Event{
			TokenID: a.Request.TokenID, TaskID: a.Request.TaskID, Tool: "auto-review",
			Category: "auto-review", Target: "独立审查未通过，已转小文审批：" + a.FullText,
			Status: "ok", Detail: req.Reason, ReasonCode: "auto_review_rejected",
		})
	}
	if pausedNow {
		if s.audit != nil {
			s.audit.LogEvent(audit.Event{
				TokenID: tok.ID, Op: audit.OpApproval, Result: "auto_review_paused",
				Detail: "连续 3 次审查拒绝，自动审查熔断暂停，等小文在设置页恢复",
				TaskID: a.Request.TaskID, Tool: a.Request.Tool, Params: a.FullText,
				Policy: string(a.Decision.Verdict) + ":" + a.Decision.Rule, Security: true,
			})
		}
		s.act.Record(activity.Event{
			TokenID: a.Request.TokenID, TaskID: a.Request.TaskID, Tool: "auto-review",
			Category: "auto-review", Target: "独立审查连续拒绝 3 次，自动审查已暂停，等小文处理",
			Status: "blocked", Security: true, Highlight: true,
			Detail:     "熔断：连续 3 次审查拒绝，自动批准暂停，在设置页可恢复",
			ReasonCode: "auto_review_paused",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "approval": a, "auto_paused": s.policyMgr().AutoPaused()})
}

func (s *Server) localAutoReviewResumeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	wasPaused := s.policyMgr().ResumeAutoReview()
	result := "auto_review_resumed"
	if !wasPaused {
		result = "auto_review_resume_noop"
	}
	s.auditLog("local", audit.OpApproval, "auto-review resume requested from settings", result)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auto_paused": false, "was_paused": wasPaused})
}
