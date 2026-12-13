package gateway

import (
	"errors"
	"net/http"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/config"
)

// The retry loop must never reopen a channel the user paused:
// respectPause is judged inside the bind lock.
func TestExtraRetryRespectsPause(t *testing.T) {
	s := &Server{cfg: config.Config{ExtraAddr: "127.0.0.1:0"}, http: &http.Server{}}
	s.stopExtra()
	if err := s.startExtraMode(true); !errors.Is(err, errExtraPaused) {
		t.Fatalf("paused retry bind = %v, want errExtraPaused", err)
	}
	if s.extraLn != nil {
		t.Fatal("paused channel must stay unbound")
	}
	// Manual resume clears the pause and binds.
	if err := s.startExtra(); err != nil {
		t.Fatalf("manual resume: %v", err)
	}
	if s.extraLn == nil || s.extraOff {
		t.Fatal("manual resume must bind and clear pause")
	}
	s.stopExtra()
	if s.extraLn != nil || !s.extraOff {
		t.Fatal("stop must unbind and set pause")
	}
}
