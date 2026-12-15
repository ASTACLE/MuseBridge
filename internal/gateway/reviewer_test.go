package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/policy"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

func reviewerMux(s *Server) http.Handler {
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	return mux
}

func callMux(h http.Handler, method, target, plain, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if plain != "" {
		req.Header.Set("Authorization", "Bearer "+plain)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestReviewerTokenConfinedToReviewRoutes(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	_, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	h := reviewerMux(s)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/v1/whoami", http.StatusOK},
		{http.MethodGet, "/api/v1/approvals/review-queue", http.StatusOK},
		{http.MethodPost, "/api/v1/report", http.StatusForbidden},
		{http.MethodGet, "/api/v1/roots", http.StatusForbidden},
		{http.MethodPost, "/api/v1/heartbeat", http.StatusForbidden},
		{http.MethodPost, "/api/v1/node/status", http.StatusForbidden},
		{http.MethodGet, "/api/v1/mesh/peers", http.StatusForbidden},
		{http.MethodPost, "/api/v1/mesh/send-file?to=x&name=y", http.StatusForbidden},
		{http.MethodPost, "/api/v1/node/jobs/claim", http.StatusForbidden},
		{http.MethodGet, "/api/v1/list", http.StatusForbidden},      // requireOp
		{http.MethodGet, "/api/v1/exec/job1", http.StatusForbidden}, // requireScope
		{http.MethodPost, "/api/v1/watchdog/claim", http.StatusForbidden},
	} {
		rec := callMux(h, tc.method, tc.path, revPlain, `{}`)
		if rec.Code != tc.want {
			t.Errorf("%s %s: want %d got %d %s", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}
	rec := callMux(h, http.MethodGet, "/api/v1/whoami", revPlain, "")
	if !strings.Contains(rec.Body.String(), `"role":"reviewer"`) {
		t.Fatalf("whoami must expose role: %s", rec.Body.String())
	}
}

func queueGrey(t *testing.T, s *Server, workerID, cmd string) string {
	t.Helper()
	req := policy.Request{Tool: "exec", Command: cmd, TokenID: workerID, TaskID: "t-1"}
	a := s.policyMgr().RequestApproval(req, policy.Evaluate(req))
	s.policyMgr().MarkReviewQueued(a.ID)
	return a.ID
}

func TestReviewerQueueVerdictSelfReviewAndNever(t *testing.T) {
	s, aID, aPlain, _, _ := meshServer(t)
	// Worker with exec for the old review path + self-review.
	w, wPlain, err := s.tokens.Create("W", token.Scopes{Exec: true, Read: true}, []string{s.cfg.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	_, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	s.act.SetApprovalMode(activity.ApprovalAuto)
	h := reviewerMux(s)

	greyID := queueGrey(t, s, w.ID, "curl https://unknown.example/a")
	// Reviewer sees it; the requesting worker does not see own.
	rec := callMux(h, http.MethodGet, "/api/v1/approvals/review-queue", revPlain, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), greyID) {
		t.Fatalf("reviewer queue: %d %s", rec.Code, rec.Body.String())
	}
	if !s.policyMgr().ReviewerStatus().Online {
		t.Fatal("reviewer-role poll must count as reviewer online")
	}
	rec = callMux(h, http.MethodGet, "/api/v1/approvals/review-queue", wPlain, "")
	if strings.Contains(rec.Body.String(), greyID) {
		t.Fatalf("worker must not see own card in queue: %s", rec.Body.String())
	}
	// Self-review refused even with exec scope.
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", wPlain, `{"approve":true,"reason":"自己批"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("self-review: want 409 got %d %s", rec.Code, rec.Body.String())
	}
	// Reviewer (no scopes at all) approves the grey card.
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", revPlain, `{"approve":true,"reason":"计划内只读查询"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("reviewer verdict: %d %s", rec.Code, rec.Body.String())
	}
	// Old path: different worker with exec can still review.
	grey2 := queueGrey(t, s, aID, "curl https://unknown.example/b")
	_ = aPlain
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+grey2+"/review", wPlain, `{"approve":false,"reason":"拿不准"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("worker old-path verdict: %d %s", rec.Code, rec.Body.String())
	}
	// Never-class stays user-only even if queued and reviewer approves.
	neverID := queueGrey(t, s, w.ID, "git push origin main")
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+neverID+"/review", revPlain, `{"approve":true,"reason":"批"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("never verdict: want 403 got %d %s", rec.Code, rec.Body.String())
	}
}

func markNodeOnline(s *Server, id, name string) {
	s.ensureNodes()
	s.nodes.mu.Lock()
	s.nodes.nodes[id] = &nodeStatus{TokenID: id, Name: name, LastSeen: time.Now()}
	s.nodes.mu.Unlock()
}

func TestReviewerProvisionDeliversViaMeshFileNoPlaintext(t *testing.T) {
	s, _, _, bID, bPlain := meshServer(t)
	markNodeOnline(s, bID, "node-b")
	if err := s.tokens.SetMesh(bID, token.MeshPerms{Role: token.MeshRoleFile}.Normalized()); err != nil {
		t.Fatal(err)
	}
	h := reviewerMux(s)
	rec := callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{"node_id":"`+bID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("provision: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		TokenID  string `json:"token_id"`
		JobID    string `json:"job_id"`
		NodeID   string `json:"node_id"`
		FileName string `json:"file_name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.TokenID == "" || out.JobID == "" || out.NodeID != bID || out.FileName != "reviewer-token.txt" {
		t.Fatalf("provision shape: %+v", out)
	}
	// Plaintext lives only in the spool file, never the response.
	spool, err := os.ReadFile(filepath.Join(s.meshSpoolDir(), out.JobID))
	if err != nil {
		t.Fatal(err)
	}
	plain := strings.TrimSpace(string(spool))
	if plain == "" || strings.Contains(rec.Body.String(), plain) {
		t.Fatal("provision response must not contain the plaintext")
	}
	rev, err := s.tokens.Authenticate(plain)
	if err != nil || rev.ID != out.TokenID || rev.EffectiveRole() != token.RoleReviewer || rev.Scopes.Any() || len(rev.Roots) != 0 {
		t.Fatalf("delivered token: %v %+v", err, rev)
	}
	// Audit carries ids only, never the plaintext.
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Detail+e.Result+e.Params, plain) {
			t.Fatalf("audit leaked plaintext: %+v", e)
		}
	}
	// Node claims and downloads exactly reviewer-token.txt.
	rec = callMux(h, http.MethodPost, "/api/v1/node/jobs/claim", bPlain, `{}`)
	if !strings.Contains(rec.Body.String(), out.JobID) || !strings.Contains(rec.Body.String(), "reviewer-token.txt") {
		t.Fatalf("claim: %s", rec.Body.String())
	}
	rec = callMux(h, http.MethodGet, "/api/v1/mesh/files/"+out.JobID, bPlain, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != plain {
		t.Fatalf("download: %d", rec.Code)
	}
	// Re-provision rotates: same identity, old plaintext dead.
	rec = callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{"name":"node-b"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-provision by node name: %d %s", rec.Code, rec.Body.String())
	}
	var out2 struct {
		TokenID string `json:"token_id"`
		JobID   string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out2); err != nil {
		t.Fatal(err)
	}
	if out2.TokenID != out.TokenID {
		t.Fatalf("rotate must keep token id: %s vs %s", out2.TokenID, out.TokenID)
	}
	if _, err := s.tokens.Authenticate(plain); err == nil {
		t.Fatal("old reviewer plaintext must die after re-provision")
	}
}

func TestReviewerProvisionRefusalsLeaveNoOrphan(t *testing.T) {
	s, aID, _, bID, _ := meshServer(t)
	h := reviewerMux(s)
	// Offline target: refused, nothing minted.
	rec := callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{"node_id":"`+aID+`"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("offline provision: want 409 got %d %s", rec.Code, rec.Body.String())
	}
	// Online but file tier off: refused, nothing minted.
	markNodeOnline(s, bID, "node-b")
	rec = callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{"node_id":"`+bID+`"}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "文件互传没开") {
		t.Fatalf("file-off provision: %d %s", rec.Code, rec.Body.String())
	}
	list, err := s.tokens.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Role == token.RoleReviewer {
			t.Fatalf("refused provision left orphan reviewer %+v", p)
		}
	}
	// Empty body with exactly one online + file-on node defaults to it.
	if err := s.tokens.SetMesh(bID, token.MeshPerms{Role: token.MeshRoleFile}.Normalized()); err != nil {
		t.Fatal(err)
	}
	rec = callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"node_id":"`+bID+`"`) {
		t.Fatalf("default unique online provision: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLocalTokensCreateReviewer(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	h := reviewerMux(s)
	rec := callMux(h, http.MethodPost, "/local/v1/tokens", "",
		`{"name":"云端独立审查进程","role":"reviewer","exec":true,"read":true,"roots":["`+s.cfg.DataDir+`"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create reviewer: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Role   string       `json:"role"`
		Scopes token.Scopes `json:"scopes"`
		Roots  []string     `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Role != token.RoleReviewer || out.Scopes.Any() || len(out.Roots) != 0 {
		t.Fatalf("local reviewer create widened: %+v", out)
	}
	rec = callMux(h, http.MethodPost, "/local/v1/tokens", "", `{"name":"x","role":"admin"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad role: want 400 got %d %s", rec.Code, rec.Body.String())
	}
}
