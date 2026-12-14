package gateway

import (
	"net/http"
	"strings"
	"time"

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
		a := mgr.RequestApproval(req, dec)
		auditEv(audit.OpPolicyAsk, "pending_approval "+a.ID, false)
		s.act.Record(activity.Event{
			TokenID: tok.ID, TaskID: req.TaskID, Tool: req.Tool, Target: req.FullText(),
			Status: "blocked", Policy: polTag, Highlight: true,
			Detail: "等小文审批：" + strings.Join(dec.Reasons, "；"), ReasonCode: "approval_pending",
			NextStep: "在 MuseBridge 审批卡里点允许后，原样重试并带 approval_id",
		})
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "需要小文审批：" + strings.Join(dec.Reasons, "；") + "。审批通过后原样重试并带 approval_id=" + a.ID,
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

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- local approval UI API ---

func (s *Server) localApprovalsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"pending": s.policyMgr().Pending(),
		"grants":  s.policyMgr().Grants(),
		"stats":   s.policyMgr().Stats(),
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
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": st, "approval_pass_rate": approveRate,
		"stall": stall, "stall_false_alarm_rate": falseRate,
		"sandbox_on": s.act.SandboxOn(), "net_allowlist": s.act.NetAllowlist(),
	})
}
