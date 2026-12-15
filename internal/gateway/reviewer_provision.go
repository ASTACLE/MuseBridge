package gateway

import (
	"net/http"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// reviewer_provision.go: one-click enable/rotate for the cloud
// independent-review process (2026-12-15, replaces the second
// Muse account design). The user picks an online node in
// Settings; MB mints or rotates THE reviewer-role identity and
// delivers its plaintext to that node through the existing
// mesh file channel as reviewer-token.txt (the node tool lands
// it at share/inbox/reviewer-token.txt and the review process
// reads it there). The plaintext never appears in the HTTP
// response, the audit log, or any log line — only token/job/
// node ids do. Every precondition (target exists, active, not
// itself a reviewer, online, file-transfer tier on) is checked
// BEFORE minting, and a delivery failure disables the reviewer
// token, so a failed provision never leaves a live orphan
// credential nobody holds.

const reviewerTokenFileName = "reviewer-token.txt"
const reviewerTokenName = "云端独立审查进程"

type reviewerProvisionRequest struct {
	// NodeID is the target node's account/token id (from
	// GET /local/v1/nodes). Name is the account or node name.
	// Both empty = the single online node, if exactly one.
	NodeID string `json:"node_id"`
	Name   string `json:"name"`
}

func (s *Server) localReviewerProvisionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// Serialize the whole provision (resolve → preconditions →
	// mint/rotate → deliver → disable-on-failure). Two
	// concurrent provisions interleaving would rotate the
	// credential out from under the first delivery job while
	// both report success — the node could land the dead
	// plaintext last and the reviewer silently never comes up.
	s.reviewerProvisionMu.Lock()
	defer s.reviewerProvisionMu.Unlock()
	var req reviewerProvisionRequest
	if r.ContentLength > 0 {
		if !decodeJSON(w, r, &req) {
			return
		}
	}
	target, status, msg := s.resolveReviewerProvisionTarget(req)
	if msg != "" {
		writeAPIError(w, status, msg)
		return
	}
	// Preconditions before minting anything: a refusal here
	// leaves the existing reviewer credential untouched.
	if target.EffectiveRole() == token.RoleReviewer {
		writeAPIError(w, http.StatusBadRequest, "审查者身份本身不是节点，选一个在线的 Muse 节点下发")
		return
	}
	if target.Status != token.StatusActive {
		writeAPIError(w, http.StatusForbidden, "目标账号已停用，先在账号页启用再下发审查者身份")
		return
	}
	if !s.nodeOnline(target.ID) {
		writeAPIError(w, http.StatusConflict, "目标节点不在线（最近 3 分钟没心跳），等它上线再点启用；没有生成新令牌")
		return
	}
	if !target.Mesh.CanFileTransfer() {
		writeAPIError(w, http.StatusForbidden, "目标节点的文件互传没开：先在节点总控把它的权限档位开到「可传文件」或以上，再点启用；没有生成新令牌")
		return
	}

	rev, plaintext, created, err := s.tokens.CreateOrRotateReviewer(reviewerTokenName)
	if err != nil {
		writeError(w, err)
		return
	}
	job, status, msg := s.meshSpoolFileJob(nil, target, reviewerTokenFileName, []byte(plaintext+"\n"))
	if msg != "" {
		// Delivery failed: the new plaintext exists nowhere
		// usable, so disable the identity instead of leaving
		// a live credential nobody holds. Retrying provision
		// rotates and re-activates it. If disabling ALSO fails,
		// say so plainly — never claim "已禁用" for a credential
		// that may still be live.
		_, disableErr := s.tokens.SetStatus(rev.ID, token.StatusDisabled)
		if disableErr != nil {
			s.auditLog("local", audit.OpApproval,
				"reviewer provision failed token_id="+rev.ID+" node_id="+target.ID,
				"disable_failed: "+msg+"; disable error: "+disableErr.Error())
			writeAPIError(w, status, reviewerProvisionFailureMessage(msg, disableErr))
			return
		}
		s.auditLog("local", audit.OpApproval,
			"reviewer provision failed token_id="+rev.ID+" node_id="+target.ID, "disabled: "+msg)
		writeAPIError(w, status, reviewerProvisionFailureMessage(msg, nil))
		return
	}
	action := "rotated"
	if created {
		action = "created"
	}
	s.auditLog("local", audit.OpApproval,
		"reviewer provision "+action+" token_id="+rev.ID+" job_id="+job.ID+" node_id="+target.ID,
		"provisioned")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "token_id": rev.ID, "job_id": job.ID,
		"node_id": target.ID, "node_name": target.Name,
		"file_name": reviewerTokenFileName, "created": created,
	})
}

// reviewerProvisionFailureMessage is the honest failure wording:
// disabled only when the disable actually succeeded; when it
// failed, the reviewer may still be live and the user is told
// exactly that plus how to close it.
func reviewerProvisionFailureMessage(deliveryMsg string, disableErr error) string {
	if disableErr != nil {
		return "下发审查者令牌失败，且禁用审查者身份也失败（" + disableErr.Error() +
			"）：审查者身份可能仍处于启用状态，不要当它已禁用——请在账号页手动禁用它，或修好后重新点一键启用/轮换。下发失败原因：" + deliveryMsg
	}
	return "下发审查者令牌失败，审查者身份已禁用（不会留孤儿令牌）：" + deliveryMsg
}

// resolveReviewerProvisionTarget picks the delivery node:
// explicit node_id/name via the mesh target resolver, or the
// single online worker node when neither is given.
func (s *Server) resolveReviewerProvisionTarget(req reviewerProvisionRequest) (*token.Token, int, string) {
	if id := strings.TrimSpace(req.NodeID); id != "" {
		return s.resolveMeshTarget(id)
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		return s.resolveMeshTarget(name)
	}
	list, err := s.tokens.List()
	if err != nil {
		return nil, http.StatusInternalServerError, "读取账号名单失败：" + err.Error()
	}
	var online []token.Public
	for _, p := range list {
		if p.Role == token.RoleReviewer || p.Status != token.StatusActive {
			continue
		}
		if s.nodeOnline(p.ID) {
			online = append(online, p)
		}
	}
	switch len(online) {
	case 1:
		tok, err := s.tokens.Get(online[0].ID)
		if err != nil {
			return nil, http.StatusInternalServerError, "读取目标账号失败：" + err.Error()
		}
		return tok, http.StatusOK, ""
	case 0:
		return nil, http.StatusConflict, "现在没有在线节点：先让云端节点的 MuseMesh 上线，再点启用；没有生成新令牌"
	default:
		names := make([]string, 0, len(online))
		for _, p := range online {
			names = append(names, p.Name)
		}
		return nil, http.StatusBadRequest, "有多个在线节点（" + strings.Join(names, "、") + "），在下拉里选一个再启用"
	}
}

// nodeOnline reports whether the node's last status heartbeat
// is inside the stale window (same rule as the node console).
func (s *Server) nodeOnline(tokenID string) bool {
	s.ensureNodes()
	s.nodes.mu.Lock()
	defer s.nodes.mu.Unlock()
	n, ok := s.nodes.nodes[tokenID]
	return ok && time.Since(n.LastSeen) <= nodeStaleAfter
}
