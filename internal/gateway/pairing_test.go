package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/files"
)

func TestResolveTokenRootsRelative(t *testing.T) {
	s := &Server{roots: files.DefaultRoots()}
	got := s.resolveTokenRoots([]string{"MuseBridge-v03"})
	if len(got) != 1 || !strings.HasSuffix(got[0], "MuseBridge-v03") || !strings.Contains(got[0], "Workspace") {
		t.Fatalf("relative root not joined to workspace: %v", got)
	}
	if got := s.resolveTokenRoots(nil); len(got) != 1 || !strings.HasSuffix(got[0], "Muse") {
		t.Fatalf("empty roots should mean whole workspace: %v", got)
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

func TestOnboardSentenceEasyTierFlow(t *testing.T) {
	s := onboardSentence("https://github.com/ASTACLE/MuseBridge", "http://10.0.0.1:18080", "", "ABCD1234")
	// The pasted sentence stays short: code + address + follow
	// ONBOARDING.md. Flow details live there, not in the sentence.
	if n := len([]rune(s)); n > 260 {
		t.Fatalf("onboard sentence too long (%d runes): %s", n, s)
	}
	for _, want := range []string{
		"ONBOARDING.md", "ABCD1234", "http://10.0.0.1:18080",
		"大阪网关入口还没上线", "手动版",
		"密码和接入密钥只走安全输入",
		"MuseBridge 已接通",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("sentence missing %q: %s", want, s)
		}
	}
	// The PC's tailnet is disconnected: the sentence must not send
	// the new Muse to join it (mentioning it as dead is fine).
	for _, banned := range []string{"接入我的尾网", "Tailscale 连接器发起入网", "connect.py", "pairing/exchange", "request_api_access"} {
		if strings.Contains(s, banned) {
			t.Fatalf("sentence must not contain %q: %s", banned, s)
		}
	}
}

func TestOnboardSentenceGatewayEntryOnly(t *testing.T) {
	s := onboardSentence("https://github.com/ASTACLE/MuseBridge", "http://10.0.0.1:18080", "https://gw.example.invalid:8443", "ABCD1234")
	if n := len([]rune(s)); n > 320 {
		t.Fatalf("onboard sentence too long (%d runes): %s", n, s)
	}
	for _, want := range []string{"大阪网关入口 https://gw.example.invalid:8443", "邀请码 ABCD1234", "ONBOARDING.md"} {
		if !strings.Contains(s, want) {
			t.Fatalf("sentence missing %q: %s", want, s)
		}
	}
	// Only entry + code: the PC Link address must not ride along.
	if strings.Contains(s, "10.0.0.1") {
		t.Fatalf("gateway sentence must not carry PC Link address: %s", s)
	}
}

func TestGatewayURLPrefersEasyTier(t *testing.T) {
	s := &Server{}
	s.cfg.ExtraAddr = "10.0.0.1:18080"
	if got := s.gatewayURL(); got != "http://10.0.0.1:18080" {
		t.Fatalf("gatewayURL with EasyTier listener = %q", got)
	}
	// No listener and (in tests) no tailnet name: the sentence
	// still gets the Link address, never https://:9444.
	s.cfg.ExtraAddr = ""
	if got := s.gatewayURL(); got == "" || strings.HasPrefix(got, "https://:") {
		t.Fatalf("gatewayURL fallback broken: %q", got)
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
