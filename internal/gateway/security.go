package gateway

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Local-interface hardening (P0, 2026-12-13). Loopback is not an
// authentication boundary: any website in the user's browser can
// fire simple cross-origin requests at 127.0.0.1, and DNS rebinding
// can make an attacker domain resolve to loopback. Three layers,
// following the MCP Inspector / Jupyter local-server norm:
//
//  1. Host allowlist on every route (kills DNS rebinding: the
//     rebound request still carries the attacker domain in Host).
//  2. Origin check on /local/ when present (kills cross-site
//     browser calls; non-browser local clients send no Origin).
//  3. Session token on /local/: a persistent random token stored
//     in DataDir, injected into index.html as a meta tag, sent back
//     by the UI as X-MB-Session. A cross-origin page cannot read
//     index.html (CORS) nor set the header without a preflight the
//     server never approves, so it cannot forge local calls.
//
// The token-authenticated /api/v1/ routes keep their Bearer auth;
// the Host allowlist still applies to them.

// loadSessionToken reads DataDir/session-token, creating it (0600)
// on first run. Persistent so cached/mirrored frontends stay valid
// across restarts. Falls back to an ephemeral token if the file
// cannot be written.
func loadSessionToken(dataDir string) string {
	path := filepath.Join(dataDir, "session-token")
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); len(tok) >= 32 {
			return tok
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic("musebridge: session token randomness: " + err.Error())
	}
	tok := hex.EncodeToString(buf)
	if dataDir != "" {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			log.Printf("musebridge: session token dir create failed: %v", err)
		} else if err := atomicfile.Write(path, []byte(tok+"\n"), 0o600); err != nil {
			// Write failure = token changes on restart and every
			// connected Muse drops; that must leave a trace.
			log.Printf("musebridge: session token persist failed: %v", err)
		}
	}
	return tok
}

// hostAllowed reports whether a Host header value (or Origin host)
// is one this server legitimately answers to: loopback names/IPs
// and the EasyTier extra-listener host only. Tailnet (*.ts.net)
// names are no longer accepted — that channel was removed.
func (s *Server) hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	if s.cfg.ExtraAddr != "" {
		if h, _, err := net.SplitHostPort(s.cfg.ExtraAddr); err == nil && strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

func (s *Server) sessionOK(r *http.Request) bool {
	got := r.Header.Get("X-MB-Session")
	if got == "" && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/avatar") {
		// <img> cannot set headers; avatar GETs may carry the
		// token in the query (loopback-only route, low value).
		got = r.URL.Query().Get("s")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.session)) == 1
}

// defaultLocalRelayIP is the reserved Link-subnet address of the
// relay member that forwards the owner's phone UI (and the knock
// relay) into Link — a subnet addressing convention (MB itself
// sits at the ExtraAddr host, nodes allocate from .21 up), not a
// machine-specific public address. It is the ONLY non-loopback
// source allowed on /local/ routes by default: previously the
// whole Link /24 was allowed, which meant any joined node that
// obtained the session token (it was injected into index.html
// served to the whole /24) could drive the local console. Now
// index.html is gated the same way (router.go) and /local/
// accepts loopback + this one address. Operators with a
// different relay address set MUSEBRIDGE_LOCAL_RELAY_IP (exact
// IP, or "none" to disable) or local_relay_ip in
// DataDir/config.json; MUSEBRIDGE_LOCAL_ALLOW_IPS adds further
// exact IPs (comma-separated) for e.g. a phone app member —
// explicit opt-in, never a subnet.
const defaultLocalRelayIP = "10.0.0.10"

// localRelayIP resolves the relay address: environment wins,
// then the config file value loaded into cfg, then the reserved
// subnet convention above (kept so existing deployments whose
// relay member sits at the conventional address keep working
// with no configuration change).
func (s *Server) localRelayIP() string {
	if v := strings.TrimSpace(os.Getenv("MUSEBRIDGE_LOCAL_RELAY_IP")); v != "" {
		if strings.EqualFold(v, "none") {
			return ""
		}
		return v
	}
	if v := strings.TrimSpace(s.cfg.LocalRelayIP); v != "" {
		if strings.EqualFold(v, "none") {
			return ""
		}
		return v
	}
	return defaultLocalRelayIP
}

// localSourceAllowed reports whether a request source may use
// /local/ routes and receive the session-bearing index.html.
func (s *Server) localSourceAllowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if relay := s.localRelayIP(); relay != "" {
		if rip := net.ParseIP(relay); rip != nil && rip.Equal(ip) {
			return true
		}
	}
	for _, extra := range strings.Split(os.Getenv("MUSEBRIDGE_LOCAL_ALLOW_IPS"), ",") {
		if eip := net.ParseIP(strings.TrimSpace(extra)); eip != nil && eip.Equal(ip) {
			return true
		}
	}
	return false
}

// exchangeClientIP is the rate-limit bucket key for pairing
// exchanges. Knocks arriving through the Osaka knock relay all
// share the relay's Link source address, so bucketing by
// RemoteAddr alone put every real knock in one shared bucket (an
// attacker could exhaust it and lock out the owner's invite).
// The relay forwards the real client in X-Forwarded-For; that
// header is trusted ONLY when the direct source is the relay
// member itself — a node knocking directly over Link cannot spoof
// its bucket by sending the header.
func (s *Server) exchangeClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.Trim(host, "[]")
	if relay := s.localRelayIP(); relay != "" && host == relay {
		xff := r.Header.Get("X-Forwarded-For")
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if net.ParseIP(cand) != nil {
				return "relay:" + cand
			}
		}
	}
	return host
}

// securityGuard wraps the whole mux: clickjacking headers on
// every response, Host allowlist everywhere, plus
// loopback-or-relay + Origin + session token on /local/ routes.
// The phone UI path arrives from the relay member and still
// needs the session token; other Link members (nodes) are
// refused even with a token.
//
// Clickjacking: the local console can approve exec/elevated
// actions, so no other origin may frame it. X-Frame-Options
// DENY plus CSP frame-ancestors 'none' are set before any
// handler (or rejection) writes, covering the page, its assets
// and API responses alike. Top-level loads are unaffected, so
// the desktop WebView and the Android app (which load MB as
// their top document, never in a frame) keep working.
func (s *Server) securityGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		if !s.hostAllowed(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "host not allowed"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/local/") {
			if !s.localSourceAllowed(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "local routes are loopback only"})
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !s.hostAllowed(u.Host) {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "origin not allowed"})
					return
				}
			}
			if !s.sessionOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "session token required"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
