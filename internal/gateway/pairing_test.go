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
