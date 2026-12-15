// Package gateway is the HTTP server: routing, health, token auth,
// the 1MCP file bridge, execution, and the activity layer (progress
// reports, tool tiers, live events). Approval belongs to the Muse
// app since 2026-12-08; the gateway enforces token switches,
// authorized directories, tool tiers and the report-or-no-call rule.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"log"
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
	"github.com/ASTACLE/MuseBridge/internal/policy"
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
	// reviewerAudit bounds audit lines from reviewer-role
	// out-of-scope 403s (same aggregate limiter as unauth
	// failures; the 403 itself is never rate-limited away).
	reviewerAudit unauthLimiter
	// reviewerProvisionMu serializes reviewer provision:
	// resolve → mint/rotate → deliver → (disable on failure)
	// must not interleave with a second provision, or the
	// first delivery file could carry a credential the second
	// rotation already killed while both report success.
	reviewerProvisionMu sync.Mutex
	pair                *pairStore
	nodes               *nodeStore
	nodesOnce           sync.Once
	signing             *signingStore
	signingErr          error
	signingOnce         sync.Once
	mesh                *meshStore
	meshOnce            sync.Once
	http                *http.Server
	ln                  net.Listener
	extraMu             sync.Mutex
	extraLn             net.Listener
	extraOff            bool
	session             string
	policy              *policy.Manager
	// OpenMainWindow is set by main: the floating window's expand
	// button asks the shell to show the main window.
	OpenMainWindow func()
	ready          chan struct{}
	stallStop      chan struct{}
}

// NewServer builds the server with its routes. It does not listen yet.
// The MCP client connects lazily on first use, so the backend starts
// even when 1MCP is briefly down; file calls then answer 502.
func NewServer(cfg config.Config, mcpClient *mcp.Client, roots *files.Roots, guard *files.Guard, tokens *token.Store, act *activity.Store, jobs *exec.JobStore, aud *audit.Logger, runner *exec.Runner) *Server {
	s := &Server{cfg: cfg, mcp: mcpClient, roots: roots, guard: guard, tokens: tokens, act: act, jobs: jobs, audit: aud, runner: runner, plugins: plugins.NewStore(cfg.DataDir), elev: elevated.NewStoreAt(cfg.DataDir), policy: policy.NewManager(), pair: newPairStore(), nodes: newNodeStore(), cps: map[string]checkpoint.Info{}, ready: make(chan struct{}), session: loadSessionToken(cfg.DataDir)}
	s.installMarketGate()
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	s.http = &http.Server{
		Addr:    cfg.Addr,
		Handler: s.deadlineGuard(s.securityGuard(mux)),
		// No global ReadTimeout/WriteTimeout: one pair of values
		// cannot fit both ordinary requests and a 256 MiB mesh
		// transfer or an indefinite SSE stream — the old
		// Read 30s / Write 120s killed slow uploads/downloads
		// mid-body and dropped the events stream every 2
		// minutes. Headers and idle keep-alives are bounded
		// here; per-request read/write deadlines are set by
		// deadlineGuard and extended per route (transfer after
		// auth in middleware.go, SSE in events.go).
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
	return s
}

// Request deadline budget. Ordinary requests keep the historical
// 30s read / 120s write bounds (pairing exchange blocks up to
// 110s waiting for approval, exec long-poll caps at 20s, both
// inside the write bound). Mesh file transfer gets long enough
// for 256 MiB over a slow relay (~150 KiB/s). Vars, not consts,
// so tests can shrink them and prove the separation.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
)

var (
	ordinaryReadTimeout  = 30 * time.Second
	ordinaryWriteTimeout = 120 * time.Second
	transferTimeout      = 30 * time.Minute
)

// deadlineGuard applies the ordinary per-request read/write
// deadlines. It runs after headers are read (ReadHeaderTimeout
// bounds that phase), so the read deadline covers the body and
// the write deadline covers handler + response, matching the old
// global ReadTimeout/WriteTimeout semantics for ordinary routes.
func (s *Server) deadlineGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		now := time.Now()
		_ = rc.SetReadDeadline(now.Add(ordinaryReadTimeout))
		_ = rc.SetWriteDeadline(now.Add(ordinaryWriteTimeout))
		next.ServeHTTP(w, r)
	})
}

// isTransferRequest reports whether r is a mesh file transfer
// (256 MiB upload or download) needing extended deadlines.
func isTransferRequest(r *http.Request) bool {
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/mesh/send-file" {
		return true
	}
	return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/mesh/files/")
}

// extendTransferDeadlines lifts both deadlines for an
// authenticated transfer. Called from requireAuth after the
// token check, never before: an unauthenticated client trickling
// a body at the upload route still hits the ordinary read
// deadline.
func extendTransferDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(transferTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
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
		if err := s.startExtra(); err != nil {
			// The EasyTier interface may not be up yet at boot
			// (virtual IP not assigned): retry until it binds
			// instead of leaving the only remote channel down
			// until a manual restart. A user pause stops the
			// retry; Shutdown ends it with the process.
			log.Printf("musebridge: extra listener (EasyTier) failed: %v (retrying)", err)
			go s.retryExtra()
		}
	}
	close(s.ready)
	go s.autoConnect()
	// Stall feedback must queue even while the window is hidden in
	// the tray (UI polling stops then), so the backend sweeps on
	// its own ticker instead of relying on snapshot polls.
	stallStop := make(chan struct{})
	s.stallStop = stallStop
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stallStop:
				return
			case <-tick.C:
				s.act.SweepStallFeedback()
			}
		}
	}()
	if err := s.http.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

var errExtraPaused = errors.New("easytier listener paused")

// startExtra (re)opens the EasyTier listener (boot and manual
// resume: clears any pause).
func (s *Server) startExtra() error { return s.startExtraMode(false) }

// startExtraMode binds the listener under extraMu. With
// respectPause the paused check happens inside the same lock as
// the bind, so a user pause landing mid-retry can never be
// silently overridden by the retry loop (the pause is the remote
// channel's kill switch).
func (s *Server) startExtraMode(respectPause bool) error {
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	if s.extraLn != nil {
		return nil
	}
	if respectPause && s.extraOff {
		return errExtraPaused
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

// retryExtra re-attempts the EasyTier listener every few seconds
// while it is down and not user-paused.
func (s *Server) retryExtra() {
	for {
		time.Sleep(5 * time.Second)
		s.extraMu.Lock()
		down := s.extraLn == nil && !s.extraOff
		s.extraMu.Unlock()
		if !down {
			return
		}
		err := s.startExtraMode(true)
		if errors.Is(err, errExtraPaused) {
			return
		}
		if err == nil {
			log.Printf("musebridge: extra listener (EasyTier) up on %s", s.cfg.ExtraAddr)
			return
		}
	}
}

// stopExtra pauses the EasyTier listener (main channel off;
// the loopback UI stays up, remote Muse cannot reach the PC).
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
	// The embedded 1MCP is MuseBridge's child: quitting the app
	// stops it too (the Job Object also kills it if the app is
	// force-killed).
	s.extraMu.Lock()
	s.extraOff = true // stop any listener retry
	s.extraMu.Unlock()
	if s.stallStop != nil {
		close(s.stallStop)
		s.stallStop = nil
	}
	onboard.StopManagedMCP()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
}

// autoConnect starts the embedded 1MCP in the background:
// connecting a Muse needs no wizard, the program prepares itself
// and the user only mints a token. EasyTier (Link) is the only
// remote channel; there is no tailnet backup to mount.
func (s *Server) autoConnect() {
	if dir, ok := s.roots.Dir("muse"); ok {
		onboard.EnsureMCPAt(s.cfg.DataDir, dir)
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
