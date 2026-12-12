// Package gateway is the HTTP server: routing, health, token auth,
// the 1MCP file bridge, execution, and the activity layer (progress
// reports, tool tiers, live events). Approval belongs to the Muse
// app since 2026-12-08; the gateway enforces token switches,
// authorized directories, tool tiers and the report-or-no-call rule.
package gateway

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/checkpoint"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/mcp"
	"github.com/ASTACLE/MuseBridge/internal/onboard"
	"github.com/ASTACLE/MuseBridge/internal/plugins"
	"github.com/ASTACLE/MuseBridge/internal/token"
	"sync"
)

// Server is the loopback-only HTTP server.
type Server struct {
	cfg       config.Config
	mcp       *mcp.Client
	roots     *files.Roots
	guard     *files.Guard
	tokens    *token.Store
	act       *activity.Store
	jobs      *exec.JobStore
	audit     *audit.Logger
	runner    *exec.Runner
	plugins   *plugins.Store
	elev      *elevated.Store
	cpMu      sync.Mutex
	cps       map[string]checkpoint.Info
	execSlots map[string]chan struct{}
	unauth    unauthLimiter
	pair      *pairStore
	http      *http.Server
	ln        net.Listener
	extraMu   sync.Mutex
	extraLn   net.Listener
	extraOff  bool
	// OpenMainWindow is set by main: the floating window's expand
	// button asks the shell to show the main window.
	OpenMainWindow func()
	ready          chan struct{}
}

// NewServer builds the server with its routes. It does not listen yet.
// The MCP client connects lazily on first use, so the backend starts
// even when 1MCP is briefly down; file calls then answer 502.
func NewServer(cfg config.Config, mcpClient *mcp.Client, roots *files.Roots, guard *files.Guard, tokens *token.Store, act *activity.Store, jobs *exec.JobStore, aud *audit.Logger, runner *exec.Runner) *Server {
	s := &Server{cfg: cfg, mcp: mcpClient, roots: roots, guard: guard, tokens: tokens, act: act, jobs: jobs, audit: aud, runner: runner, plugins: plugins.NewStore(cfg.DataDir), elev: elevated.NewStoreAt(cfg.DataDir), pair: newPairStore(), cps: map[string]checkpoint.Info{}, ready: make(chan struct{})}
	s.installMarketGate()
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	s.http = &http.Server{
		Addr:         cfg.Addr,
		Handler:      localGuard(mux),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
	}
	return s
}

// Start listens on the loopback address and serves until Shutdown or a
// fatal listen error. It blocks; callers run it in a goroutine.
func (s *Server) Start() error {
	ln, err := listenWithFallback(s.cfg.Addr)
	if err != nil {
		return err
	}
	s.cfg.Addr = ln.Addr().String()
	s.ln = ln
	if s.cfg.ExtraAddr != "" {
		_ = s.startExtra()
	}
	close(s.ready)
	go s.autoConnect()
	if err := s.http.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// startExtra (re)opens the EasyTier listener.
func (s *Server) startExtra() error {
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	if s.extraLn != nil {
		return nil
	}
	ln, err := net.Listen("tcp", s.cfg.ExtraAddr)
	if err != nil {
		return err
	}
	s.extraLn = ln
	s.extraOff = false
	go func() { _ = s.http.Serve(ln) }()
	return nil
}

// stopExtra pauses the EasyTier listener (main channel off,
// loopback UI and Tailscale fallback stay up).
func (s *Server) stopExtra() {
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	if s.extraLn != nil {
		_ = s.extraLn.Close()
		s.extraLn = nil
	}
	s.extraOff = true
}

// extraStatus reports EasyTier listener state for the access page.
func (s *Server) extraStatus() map[string]any {
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	return map[string]any{
		"addr":      s.cfg.ExtraAddr,
		"listening": s.extraLn != nil,
		"paused":    s.extraOff,
	}
}

// WaitReady waits until the server is listening, or the timeout passes.
func (s *Server) WaitReady(timeout time.Duration) error {
	select {
	case <-s.ready:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("timed out waiting for %s", s.cfg.Addr)
	}
}

// Shutdown stops the server gracefully.
func (s *Server) Shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
}

// autoConnect mounts the tailnet mappings and starts the bundled
// 1MCP in the background: connecting a Muse needs no wizard, the
// program prepares itself and the user only mints a token.
func (s *Server) autoConnect() {
	if ts := onboard.CheckTailscale(); ts.Running {
		_ = onboard.SetupServe(s.cfg.Addr, "127.0.0.1:3050")
	}
	if dir, ok := s.roots.Dir("muse"); ok {
		onboard.EnsureMCP(dir)
	}
}

// listenWithFallback tries the configured port, then the next 20,
// so a busy port never stops the app from starting.
func listenWithFallback(addr string) (net.Listener, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return net.Listen("tcp", addr)
	}
	port, _ := strconv.Atoi(portStr)
	var lastErr error
	for i := 0; i <= 20; i++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port+i)))
		if err == nil {
			return ln, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("listen on %s (+20 fallback ports): %w", addr, lastErr)
}

// Addr is the actual listening address (after port fallback).
func (s *Server) Addr() string { return s.cfg.Addr }

// localGuard keeps the unauthenticated /local/v1/ console routes
// loopback-only even when an ExtraAddr listener exposes the
// token-authenticated /api/v1/ routes on a virtual network
// (EasyTier). Tailscale Serve proxies from loopback, so the
// existing tailnet UI path is unaffected.
func localGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/local/") {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "local routes are loopback only"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
