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

func TestLocalTokensReviewerCreateRotateRefusedNoPlaintext(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	h := reviewerMux(s)
	// Create via local tokens: refused, nothing minted, no
	// plaintext in the response — provision is the only path.
	body, _ := json.Marshal(map[string]any{"name": "云端独立审查进程", "role": "reviewer", "exec": true, "read": true, "roots": []string{s.cfg.DataDir}})
	rec := callMux(h, http.MethodPost, "/local/v1/tokens", "", string(body))
	if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "plaintext") || strings.Contains(rec.Body.String(), "mbt_") {
		t.Fatalf("local reviewer create must refuse without plaintext: %d %s", rec.Code, rec.Body.String())
	}
	list, err := s.tokens.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Role == token.RoleReviewer {
			t.Fatalf("refused local create minted a reviewer: %+v", p)
		}
	}
	rec = callMux(h, http.MethodPost, "/local/v1/tokens", "", `{"name":"x","role":"admin"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad role: want 400 got %d %s", rec.Code, rec.Body.String())
	}
	// Rotate / access-key reset of an existing reviewer: refused,
	// nothing rotated, live credential keeps working, no plaintext.
	rev, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/local/v1/tokens/" + rev.ID + "/rotate",
		"/local/v1/accounts/" + rev.ID + "/access-key",
		"/local/v1/accounts/" + rev.ID + "/access-key/reset",
	} {
		rec = callMux(h, http.MethodPost, path, "", `{}`)
		if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), revPlain) || strings.Contains(rec.Body.String(), "mbt_") {
			t.Fatalf("%s must refuse without plaintext: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if _, err := s.tokens.Authenticate(revPlain); err != nil {
		t.Fatalf("refused rotate must not kill the live reviewer credential: %v", err)
	}
}

func TestReviewerCannotSetNetworkOrMeshViaLocalAPI(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	rev, _, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	h := reviewerMux(s)
	rec := callMux(h, http.MethodPost, "/local/v1/accounts/"+rev.ID+"/update", "", `{"network_enabled":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("reviewer network enable: want 400 got %d %s", rec.Code, rec.Body.String())
	}
	rec = callMux(h, http.MethodPost, "/local/v1/accounts/"+rev.ID+"/mesh", "", `{"mesh":{"role":"file"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("reviewer mesh file tier: want 400 got %d %s", rec.Code, rec.Body.String())
	}
	// Clearing stays allowed.
	rec = callMux(h, http.MethodPost, "/local/v1/accounts/"+rev.ID+"/mesh", "", `{"mesh":{"role":"report"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reviewer mesh clear: %d %s", rec.Code, rec.Body.String())
	}
	got, err := s.tokens.Get(rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NetworkEnabled || !got.Mesh.Empty() {
		t.Fatalf("reviewer widened via local API: %+v", got)
	}
}

func TestReviewVerdictMethodBodyAndMissingApprove(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	w, _, err := s.tokens.Create("W", token.Scopes{Exec: true, Read: true}, []string{s.cfg.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	_, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	s.act.SetApprovalMode(activity.ApprovalAuto)
	h := reviewerMux(s)
	// Method checks on both reviewer routes.
	if rec := callMux(h, http.MethodPost, "/api/v1/approvals/review-queue", revPlain, `{}`); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("queue POST: want 405 got %d", rec.Code)
	}
	greyID := queueGrey(t, s, w.ID, "curl https://unknown.example/a")
	if rec := callMux(h, http.MethodGet, "/api/v1/approvals/"+greyID+"/review", revPlain, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("verdict GET: want 405 got %d", rec.Code)
	}
	// Missing approve is 400 and never counts toward the breaker:
	// three malformed verdicts must not pause auto-review, and
	// the card stays queued.
	for i := 0; i < 3; i++ {
		rec := callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", revPlain, `{"reason":"拿不准"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("missing approve: want 400 got %d %s", rec.Code, rec.Body.String())
		}
	}
	if s.policyMgr().AutoPaused() {
		t.Fatal("missing-approve verdicts must not trip the circuit breaker")
	}
	if got, ok := s.policyMgr().Get(greyID); !ok || got.ReviewState != "queued" {
		t.Fatalf("card must stay queued after malformed verdicts: %+v", got)
	}
	// Reason cap and body cap.
	rec := callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", revPlain,
		`{"approve":false,"reason":"`+strings.Repeat("长", maxReviewReasonRunes+1)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("overlong reason: want 400 got %d", rec.Code)
	}
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", revPlain,
		`{"approve":false,"reason":"`+strings.Repeat("x", maxReviewVerdictBodyBytes)+`"}`)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("overlong body: want 413 got %d", rec.Code)
	}
	if s.policyMgr().AutoPaused() {
		t.Fatal("capped verdicts must not trip the circuit breaker")
	}
	// A well-formed verdict still works afterwards.
	rec = callMux(h, http.MethodPost, "/api/v1/approvals/"+greyID+"/review", revPlain, `{"approve":false,"reason":"拿不准"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid verdict after malformed ones: %d %s", rec.Code, rec.Body.String())
	}
}

func TestReviewerOutOfScopeAuditRateLimited(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	_, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	h := reviewerMux(s)
	for i := 0; i < 30; i++ {
		if rec := callMux(h, http.MethodGet, "/api/v1/roots", revPlain, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("out-of-scope %d: want 403 got %d", i, rec.Code)
		}
	}
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.Result == "forbidden: reviewer role" {
			n++
		}
	}
	if n != unauthAuditPerMinute {
		t.Fatalf("reviewer out-of-scope audit lines = %d, want capped at %d", n, unauthAuditPerMinute)
	}
}

func TestAutoReviewBreakerAndResumeAudited(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	w, _, err := s.tokens.Create("W", token.Scopes{Exec: true, Read: true}, []string{s.cfg.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	_, revPlain, err := s.tokens.CreateWithRole("云端独立审查进程", token.Scopes{}, nil, token.RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	s.act.SetApprovalMode(activity.ApprovalAuto)
	h := reviewerMux(s)
	for _, cmd := range []string{
		"curl https://unknown.example/a",
		"curl https://unknown.example/b",
		"curl https://unknown.example/c",
	} {
		id := queueGrey(t, s, w.ID, cmd)
		rec := callMux(h, http.MethodPost, "/api/v1/approvals/"+id+"/review", revPlain, `{"approve":false,"reason":"拿不准"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("verdict: %d %s", rec.Code, rec.Body.String())
		}
	}
	if !s.policyMgr().AutoPaused() {
		t.Fatal("breaker must pause after 3 rejections")
	}
	rec := callMux(h, http.MethodPost, "/local/v1/auto-review/resume", "", `{}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"was_paused":true`) {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body.String())
	}
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	var paused, resumed bool
	for _, e := range entries {
		paused = paused || e.Result == "auto_review_paused"
		resumed = resumed || e.Result == "auto_review_resumed"
	}
	if !paused || !resumed {
		t.Fatalf("breaker/resume audit missing: paused=%v resumed=%v", paused, resumed)
	}
}

func TestReviewerProvisionSerializedAndFailureDisables(t *testing.T) {
	s, _, _, bID, _ := meshServer(t)
	markNodeOnline(s, bID, "node-b")
	if err := s.tokens.SetMesh(bID, token.MeshPerms{Role: token.MeshRoleFile}.Normalized()); err != nil {
		t.Fatal(err)
	}
	h := reviewerMux(s)
	// While the provision mutex is held, a provision request
	// must wait instead of interleaving mint/deliver.
	s.reviewerProvisionMu.Lock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- callMux(h, http.MethodPost, "/local/v1/reviewer/provision", "", `{"node_id":"`+bID+`"}`)
	}()
	select {
	case rec := <-done:
		s.reviewerProvisionMu.Unlock()
		t.Fatalf("provision ran while mutex held: %d %s", rec.Code, rec.Body.String())
	case <-time.After(150 * time.Millisecond):
	}
	s.reviewerProvisionMu.Unlock()
	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Fatalf("provision after release: %d %s", rec.Code, rec.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provision did not complete after mutex release")
	}

	// Delivery failure (spool dir is a regular file): the
	// reviewer is disabled and the message says so.
	s2, _, _, b2ID, _ := meshServer(t)
	markNodeOnline(s2, b2ID, "node-b")
	if err := s2.tokens.SetMesh(b2ID, token.MeshPerms{Role: token.MeshRoleFile}.Normalized()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s2.cfg.DataDir, "mesh-spool"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h2 := reviewerMux(s2)
	rec := callMux(h2, http.MethodPost, "/local/v1/reviewer/provision", "", `{"node_id":"`+b2ID+`"}`)
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "已禁用") {
		t.Fatalf("delivery failure must report disabled: %d %s", rec.Code, rec.Body.String())
	}
	list, err := s2.tokens.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Role == token.RoleReviewer && p.Status == token.StatusActive {
			t.Fatalf("delivery failure left a live reviewer: %+v", p)
		}
	}
	// Disable-failure wording never claims disabled.
	msg := reviewerProvisionFailureMessage("spool boom", errTestDisable)
	if !strings.Contains(msg, "可能仍处于启用状态") || strings.Contains(msg, "已禁用（不会留孤儿令牌）") {
		t.Fatalf("disable-failure message dishonest: %s", msg)
	}
	if msg := reviewerProvisionFailureMessage("spool boom", nil); !strings.Contains(msg, "已禁用") {
		t.Fatalf("disabled message: %s", msg)
	}
}

var errTestDisable = &testError{"disk full"}

type testError struct{ s string }

func (e *testError) Error() string { return e.s }
