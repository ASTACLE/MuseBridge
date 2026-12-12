package elevated

import (
	"strings"
	"testing"
	"time"
)

// Guard: a pending request older than pendingTTL expires at
// runtime (not only on reload from disk) and Decide refuses it.
func TestDecideRefusesExpiredPending(t *testing.T) {
	s := NewStore()
	r, err := s.Create(Request{Action: "service-start", Name: "Spooler", Purpose: "测试过期"})
	if err != nil {
		t.Fatal(err)
	}
	// Age it past the TTL as a long-running process would see.
	s.mu.Lock()
	s.items[r.ID].Created = time.Now().Add(-pendingTTL - time.Hour).Format(time.RFC3339)
	s.mu.Unlock()

	if _, err := s.Decide(r.ID, true); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("Decide on expired pending: err=%v, want expired refusal", err)
	}
	if got := s.List(); len(got) != 1 || got[0].Status != "expired" {
		t.Fatalf("expired request not marked: %+v", got)
	}

	// Control: a fresh request still decides normally.
	r2, err := s.Create(Request{Action: "service-start", Name: "Spooler", Purpose: "测试正常"})
	if err != nil {
		t.Fatal(err)
	}
	if r2.ID == r.ID || r2.ID == "el_000000000000" {
		t.Fatalf("suspicious id minted: %q", r2.ID)
	}
	if _, err := s.Decide(r2.ID, false); err != nil {
		t.Fatalf("Decide on fresh pending: %v", err)
	}
}
