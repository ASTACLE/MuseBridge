package gateway

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/files"
)

func TestResolveTokenRootsRelative(t *testing.T) {
	// Inject the workspace explicitly. This used to ride on
	// files.DefaultRoots() returning one operator's hardcoded
	// drive layout; the root is configuration now (env/config.json,
	// empty = unconfigured and refused, never guessed), so a test
	// that wants a workspace must say which one — ambient env on
	// the test machine must not decide the outcome.
	workspace := filepath.Join(t.TempDir(), "Workspace", "Muse")
	s := &Server{roots: files.NewRoots(workspace)}
	got := s.resolveTokenRoots([]string{"MuseBridge-v03"})
	if want := filepath.Join(workspace, "MuseBridge-v03"); len(got) != 1 || got[0] != want {
		t.Fatalf("relative root not joined to workspace: %v want [%s]", got, want)
	}
	if got := s.resolveTokenRoots(nil); len(got) != 1 || got[0] != workspace {
		t.Fatalf("empty roots should mean whole workspace: %v", got)
	}
	// Unconfigured workspace: nothing is guessed. Relative input
	// stays relative and empty stays empty, so ValidateCreate /
	// validateTokenRoots refuse it instead of minting a token
	// against an invented directory.
	bare := &Server{roots: files.NewRoots("")}
	if got := bare.resolveTokenRoots([]string{"MuseBridge-v03"}); len(got) != 1 || got[0] != "MuseBridge-v03" {
		t.Fatalf("unconfigured workspace must not invent a root: %v", got)
	}
	if got := bare.resolveTokenRoots(nil); len(got) != 0 {
		t.Fatalf("unconfigured workspace + empty roots must stay empty: %v", got)
	}
}

func TestPairingCannotPreApprove(t *testing.T) {
	s := &Server{pair: newPairStore()}
	s.pair.byID["p1"] = &pairRequest{
		ID: "p1", State: "waiting_muse",
		ExpiresAt: time.Now().Add(time.Minute), decided: make(chan bool, 1),
	}
	req := httptest.NewRequest(http.MethodPost, "/local/v1/pairing/p1/approve", nil)
	req.SetPathValue("id", "p1")
	rec := httptest.NewRecorder()
	s.localPairingDecideHandler(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("pre-approve should be 409, got %d", rec.Code)
	}
	// Once Muse is waiting, approval goes through.
	s.pair.byID["p1"].State = "waiting_approval"
	rec = httptest.NewRecorder()
	s.localPairingDecideHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve while waiting should be 200, got %d", rec.Code)
	}
}

func TestExchangeRateLimit(t *testing.T) {
	s := &Server{pair: newPairStore()}
	for i := 0; i < 20; i++ {
		if !s.exchangeAllowed("1.2.3.4") {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if s.exchangeAllowed("1.2.3.4") {
		t.Fatal("21st attempt in a minute should be rate limited")
	}
	if !s.exchangeAllowed("5.6.7.8") {
		t.Fatal("other IP should not be limited")
	}
}

func TestInviteCancelAndDismiss(t *testing.T) {
	s := &Server{pair: newPairStore()}
	s.pair.byID["p1"] = &pairRequest{
		ID: "p1", State: "waiting_muse", Code: "ABCD1234",
		ExpiresAt: time.Now().Add(time.Minute), decided: make(chan bool, 1),
	}
	req := httptest.NewRequest(http.MethodPost, "/local/v1/pairing/p1/cancel", nil)
	req.SetPathValue("id", "p1")
	rec := httptest.NewRecorder()
	s.localPairingCancelHandler(rec, req)
	if rec.Code != http.StatusOK || s.pair.byID["p1"].State != "cancelled" || s.pair.byID["p1"].Code != "" {
		t.Fatalf("cancel waiting invite: code=%d state=%s", rec.Code, s.pair.byID["p1"].State)
	}
	// Re-copy after cancel must refuse: the invite is dead.
	rec = httptest.NewRecorder()
	s.localPairingCopyHandler(rec, req)
	if rec.Code != http.StatusGone {
		t.Fatalf("copy after cancel should be 410, got %d", rec.Code)
	}
	// Second cancel dismisses the terminal row.
	rec = httptest.NewRecorder()
	s.localPairingCancelHandler(rec, req)
	if rec.Code != http.StatusOK || s.pair.byID["p1"] != nil {
		t.Fatalf("dismiss terminal row: code=%d", rec.Code)
	}
}

func TestInviteExpiryAndStages(t *testing.T) {
	s := newPairStore()
	now := time.Now()
	s.byID["old"] = &pairRequest{ID: "old", State: "waiting_muse", Code: "X", ExpiresAt: now.Add(-time.Minute)}
	s.byID["rej"] = &pairRequest{ID: "rej", State: "rejected", ExpiresAt: now.Add(time.Minute), EndedAt: now}
	s.byID["gone"] = &pairRequest{ID: "gone", State: "expired", ExpiresAt: now.Add(-time.Hour), EndedAt: now.Add(-time.Hour)}
	s.sweepLocked(now)
	if s.byID["old"].State != "expired" || s.byID["old"].Code != "" || s.byID["old"].stage() != "expired" {
		t.Fatalf("overdue invite should expire and clear code: %+v", s.byID["old"])
	}
	if s.byID["rej"] == nil || s.byID["rej"].stage() != "rejected" {
		t.Fatal("rejected row should be retained for display")
	}
	if s.byID["gone"] != nil {
		t.Fatal("terminal row past retention should be dropped")
	}
	for state, want := range map[string]string{
		"waiting_muse": "waiting_join", "waiting_approval": "waiting_approval", "decided": "joining",
	} {
		if got := (&pairRequest{State: state}).stage(); got != want {
			t.Fatalf("stage(%s)=%s want %s", state, got, want)
		}
	}
}

func TestRejectEndsInviteImmediately(t *testing.T) {
	s := &Server{pair: newPairStore()}
	s.pair.byID["p1"] = &pairRequest{
		ID: "p1", State: "waiting_approval", Code: "ABCD1234",
		ExpiresAt: time.Now().Add(time.Minute), decided: make(chan bool, 1),
	}
	req := httptest.NewRequest(http.MethodPost, "/local/v1/pairing/p1/reject", nil)
	req.SetPathValue("id", "p1")
	rec := httptest.NewRecorder()
	s.localPairingDecideHandler(rec, req)
	pr := s.pair.byID["p1"]
	if rec.Code != http.StatusOK || pr.State != "rejected" || pr.Code != "" || pr.EndedAt.IsZero() {
		t.Fatalf("reject: code=%d state=%s", rec.Code, pr.State)
	}
	select {
	case ok := <-pr.decided:
		if ok {
			t.Fatal("reject should signal false to the waiting exchange")
		}
	default:
		t.Fatal("reject should wake the waiting exchange")
	}
}

func TestOnboardSentenceMuseMeshShortPrompt(t *testing.T) {
	for _, entry := range []string{"", "https://gw.example.invalid:8443"} {
		s := onboardSentence("https://github.com/ASTACLE/MuseBridge", "http://10.0.0.1:18080", entry, "ABCD1234")
		if n := len([]rune(s)); n > 320 {
			t.Fatalf("onboard sentence too long (%d runes): %s", n, s)
		}
		for _, want := range []string{"接入 MuseMesh", "ONBOARDING.md", "邀请码 ABCD1234", "不要在聊天里问我要任何密钥或密码", "组网配置会自动下发"} {
			if !strings.Contains(s, want) {
				t.Fatalf("sentence missing %q: %s", want, s)
			}
		}
		// No internal address, gateway entry or secret rides along.
		for _, banned := range []string{"10.0.0.1", "gw.example", "尾网", "Tailscale"} {
			if strings.Contains(s, banned) {
				t.Fatalf("sentence must not contain %q: %s", banned, s)
			}
		}
	}
}

func TestGatewayURLPrefersEasyTier(t *testing.T) {
	s := &Server{}
	s.cfg.ExtraAddr = "10.0.0.1:18080"
	if got := s.gatewayURL(); got != "http://10.0.0.1:18080" {
		t.Fatalf("gatewayURL with EasyTier listener = %q", got)
	}
	// No listener configured: honest empty, never a guessed
	// address from one operator's subnet layout (callers surface
	// "not configured" instead of knocking on a dead door).
	s.cfg.ExtraAddr = ""
	if got := s.gatewayURL(); got != "" {
		t.Fatalf("gatewayURL unconfigured = %q, want empty", got)
	}
}

func TestAccessKeyShownOnce(t *testing.T) {
	s := &Server{pair: newPairStore()}
	s.pair.byID["p1"] = &pairRequest{ID: "p1", State: "done", AccountID: "a1", AccessKey: "secret-key"}
	req := httptest.NewRequest(http.MethodPost, "/local/v1/accounts/a1/access-key", nil)
	req.SetPathValue("id", "a1")
	rec := httptest.NewRecorder()
	s.accountAccessKeyHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "secret-key") {
		t.Fatalf("first copy: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.accountAccessKeyHandler(rec, req)
	if rec.Code != http.StatusGone {
		t.Fatalf("second copy should be 410, got %d", rec.Code)
	}
}
