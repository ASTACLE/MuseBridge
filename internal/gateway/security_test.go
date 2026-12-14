package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/config"
)

func TestSecurityGuard(t *testing.T) {
	s := &Server{cfg: config.Config{ExtraAddr: "10.0.0.1:18080"}, session: "test-session-token-0123456789abcdef"}
	h := s.securityGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	cases := []struct {
		name, method, path, remote, host, origin, session string
		want                                              int
	}{
		{"local ok", "GET", "/local/v1/tokens", "127.0.0.1:5000", "127.0.0.1:18080", "", s.session, 200},
		{"local no token", "GET", "/local/v1/tokens", "127.0.0.1:5000", "127.0.0.1:18080", "", "", 403},
		{"local wrong token", "POST", "/local/v1/exec", "127.0.0.1:5000", "127.0.0.1:18080", "", "nope", 403},
		{"local evil origin", "POST", "/local/v1/elevated/x/approve", "127.0.0.1:5000", "127.0.0.1:18080", "https://evil.example", s.session, 403},
		{"local same origin", "GET", "/local/v1/activity", "127.0.0.1:5000", "127.0.0.1:18080", "http://127.0.0.1:18080", s.session, 200},
		{"local tailnet ui removed", "GET", "/local/v1/activity", "127.0.0.1:5000", "pc.tail1234.ts.net:9444", "https://pc.tail1234.ts.net:9444", s.session, 403},
		{"local from Osaka relay member with token", "GET", "/local/v1/tokens", "10.0.0.10:5000", "10.0.0.1:18080", "", s.session, 200},
		{"local from Osaka relay member no token", "GET", "/local/v1/tokens", "10.0.0.10:5000", "10.0.0.1:18080", "", "", 403},
		{"local from Link node peer even with token", "GET", "/local/v1/tokens", "10.0.0.3:5000", "10.0.0.1:18080", "", s.session, 403},
		{"local from Link node peer 10.0.0.21 even with token", "GET", "/local/v1/tokens", "10.0.0.21:5000", "10.0.0.1:18080", "", s.session, 403},
		{"local from non-Link private", "GET", "/local/v1/tokens", "192.168.1.9:5000", "10.0.0.1:18080", "", s.session, 403},
		{"rebinding host", "GET", "/local/v1/tokens", "127.0.0.1:5000", "evil.example", "", s.session, 403},
		{"rebinding api", "GET", "/api/v1/health", "127.0.0.1:5000", "evil.example", "", "", 403},
		{"api ET host", "GET", "/api/v1/health", "10.0.0.3:5000", "10.0.0.1:18080", "", "", 200},
		{"api tailnet host removed", "GET", "/api/v1/roots", "127.0.0.1:5000", "pc.tail1234.ts.net:9444", "", "", 403},
		{"avatar query token", "GET", "/local/v1/accounts/a1/avatar?s=" + s.session, "127.0.0.1:5000", "127.0.0.1:18080", "", "", 200},
		{"query token elsewhere", "GET", "/local/v1/tokens?s=" + s.session, "127.0.0.1:5000", "127.0.0.1:18080", "", "", 403},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.RemoteAddr = c.remote
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.session != "" {
			req.Header.Set("X-MB-Session", c.session)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: %s %s = %d want %d", c.name, c.method, c.path, rec.Code, c.want)
		}
	}
}

func TestSessionTokenPersists(t *testing.T) {
	dir := t.TempDir()
	a := loadSessionToken(dir)
	b := loadSessionToken(dir)
	if a == "" || a != b {
		t.Errorf("token not persistent: %q vs %q", a, b)
	}
}

// TestExchangeClientIPBuckets: knocks through the Osaka relay are
// bucketed by the real client (X-Forwarded-For) only when the
// direct source is the relay member; a direct Link knock cannot
// spoof its bucket with the header.
func TestExchangeClientIPBuckets(t *testing.T) {
	mk := func(remote, xff string) string {
		req := httptest.NewRequest("POST", "/api/v2/pairing/exchange", nil)
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		return (&Server{}).exchangeClientIP(req)
	}
	cases := []struct{ remote, xff, want string }{
		{"10.0.0.10:5000", "203.0.113.7", "relay:203.0.113.7"},
		{"10.0.0.10:5000", "198.51.100.1, 203.0.113.7", "relay:203.0.113.7"},
		{"10.0.0.10:5000", "", "10.0.0.10"},
		{"10.0.0.10:5000", "not-an-ip", "10.0.0.10"},
		{"10.0.0.21:5000", "203.0.113.7", "10.0.0.21"}, // spoof attempt ignored
		{"127.0.0.1:5000", "203.0.113.7", "127.0.0.1"},
	}
	for _, c := range cases {
		if got := mk(c.remote, c.xff); got != c.want {
			t.Errorf("exchangeClientIP(%s, %q) = %q want %q", c.remote, c.xff, got, c.want)
		}
	}
	// Two different real clients behind the relay get separate
	// buckets: exhausting one must not block the other.
	s := &Server{pair: newPairStore()}
	for i := 0; i < 20; i++ {
		if !s.exchangeAllowed("relay:203.0.113.7") {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if s.exchangeAllowed("relay:203.0.113.7") {
		t.Fatal("21st attempt from same client should be limited")
	}
	if !s.exchangeAllowed("relay:203.0.113.8") {
		t.Fatal("different client behind relay must not share the bucket")
	}
}

// Clickjacking guard: every response through securityGuard —
// page, API, and rejections alike — carries DENY +
// frame-ancestors 'none'. Top-level WebView/Android loads are
// not frames and stay unaffected.
func TestFrameProtectionHeaders(t *testing.T) {
	s := &Server{cfg: config.Config{ExtraAddr: "10.0.0.1:18080"}, session: "test-session-token-0123456789abcdef"}
	h := s.securityGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	cases := []struct{ path, remote, host, session string }{
		{"/", "127.0.0.1:5000", "127.0.0.1:18080", ""},
		{"/api/v1/health", "127.0.0.1:5000", "127.0.0.1:18080", ""},
		{"/local/v1/tokens", "127.0.0.1:5000", "127.0.0.1:18080", s.session},
		// Rejections carry the headers too.
		{"/local/v1/tokens", "127.0.0.1:5000", "127.0.0.1:18080", ""},
		{"/api/v1/health", "127.0.0.1:5000", "evil.example", ""},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.path, nil)
		req.RemoteAddr = c.remote
		req.Host = c.host
		if c.session != "" {
			req.Header.Set("X-MB-Session", c.session)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s (%d): X-Frame-Options = %q, want DENY", c.path, rec.Code, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Errorf("%s (%d): CSP = %q, want frame-ancestors 'none'", c.path, rec.Code, got)
		}
	}
}

// Relay address resolution: config file value (cfg) beats the
// reserved-subnet convention, environment beats both, "none"
// disables. Existing deployments with no configuration keep the
// conventional relay address.
func TestLocalRelayIPResolution(t *testing.T) {
	t.Setenv("MUSEBRIDGE_LOCAL_RELAY_IP", "")
	if got := (&Server{}).localRelayIP(); got != defaultLocalRelayIP {
		t.Fatalf("unconfigured relay = %q, want convention %q", got, defaultLocalRelayIP)
	}
	s := &Server{cfg: config.Config{LocalRelayIP: "10.9.8.10"}}
	if got := s.localRelayIP(); got != "10.9.8.10" {
		t.Fatalf("config relay = %q", got)
	}
	t.Setenv("MUSEBRIDGE_LOCAL_RELAY_IP", "10.9.8.11")
	if got := s.localRelayIP(); got != "10.9.8.11" {
		t.Fatalf("env relay = %q", got)
	}
	t.Setenv("MUSEBRIDGE_LOCAL_RELAY_IP", "none")
	if got := s.localRelayIP(); got != "" {
		t.Fatalf("disabled relay = %q, want empty", got)
	}
}
