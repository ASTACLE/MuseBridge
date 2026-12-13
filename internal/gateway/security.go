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
// is one this server legitimately answers to: loopback names/IPs,
// the EasyTier extra-listener host, and Tailscale Serve names
// (*.ts.net, which only resolve inside the tailnet).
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
	return strings.HasSuffix(host, ".ts.net")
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

// securityGuard wraps the whole mux: Host allowlist everywhere,
// plus loopback-or-Link-peer + Origin + session token on /local/
// routes. Tailscale Serve proxies from loopback with a *.ts.net
// Host, so the tailnet UI path keeps working; the phone UI path
// arrives from the Link /24 (see linkPeer) and still needs the
// session token.
func (s *Server) securityGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "host not allowed"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/local/") {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			if ip := net.ParseIP(host); ip == nil || (!ip.IsLoopback() && !s.linkPeer(ip)) {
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

// linkPeer reports whether ip sits in the same /24 as the EasyTier
// listener (ExtraAddr, e.g. 10.0.0.1). The phone reaches the UI
// through the Osaka node, so /local/ requests arrive from the Osaka
// member (10.0.0.10), not loopback; the session token and Origin
// checks below still gate every such request.
func (s *Server) linkPeer(ip net.IP) bool {
	if s.cfg.ExtraAddr == "" {
		return false
	}
	h, _, err := net.SplitHostPort(s.cfg.ExtraAddr)
	if err != nil {
		return false
	}
	base := net.ParseIP(h).To4()
	peer := ip.To4()
	if base == nil || peer == nil {
		return false
	}
	return base[0] == peer[0] && base[1] == peer[1] && base[2] == peer[2]
}
