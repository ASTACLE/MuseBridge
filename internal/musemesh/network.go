package musemesh

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

// NetworkManager runs easytier-core in no-tun mode as a child process:
//
//   - no TUN device, no system network changes, no VPN slot;
//   - the mesh is reachable through a loopback port-forward pinned to
//     exactly one target (MuseBridge) plus an optional socks5;
//   - the network secret goes through ET_NETWORK_SECRET env, never
//     argv (argv is world-readable in the process list).
//
// How the core binary ships (go:embed release vs download-on-install
// vs linked library) is a packaging decision tracked in
// docs/musemesh-research.md; this manager only needs a path, resolved
// from config, then beside the musemesh binary, then PATH.
type NetworkManager struct {
	cfg    NetworkConfig
	secret func() string
	Home   string // node state dir; embedded core extracts under Home/bin

	mu      sync.Mutex
	cmd     *exec.Cmd
	started time.Time
	lastErr string
}

func NewNetworkManager(cfg NetworkConfig, secret func() string) *NetworkManager {
	return &NetworkManager{cfg: cfg, secret: secret}
}

// ResolveCorePath finds the easytier-core binary.
func (m *NetworkManager) ResolveCorePath() (string, error) {
	if p := strings.TrimSpace(m.cfg.CorePath); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("configured easytier-core %s: %w", p, err)
		}
		return p, nil
	}
	if exe, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(exe), "easytier-core")
		if _, err := os.Stat(beside); err == nil {
			return beside, nil
		}
	}
	if p, err := exec.LookPath("easytier-core"); err == nil {
		return p, nil
	}
	if data := EmbeddedCore(); len(data) > 0 && m.Home != "" {
		return extractCore(data, filepath.Join(m.Home, "bin", "easytier-core"))
	}
	return "", fmt.Errorf("easytier-core not found (set network.core_path)")
}

// Args builds the easytier-core argument list. Exported for tests and
// for the status endpoint; contains no secret by construction.
func (m *NetworkManager) Args() []string {
	n := m.cfg
	args := []string{
		"--console-log-level", "warn",
		"--network-name", n.NetworkName,
		"--no-tun", "true",
		"--bind-device", "false",
		"--disable-ipv6", "true",
		"--rpc-portal", "127.0.0.1:" + strconv.Itoa(n.RPCPort),
		"--port-forward", fmt.Sprintf("tcp://127.0.0.1:%d/%s:%d", n.ForwardPort, n.MBVirtualIP, n.MBPort),
	}
	if n.VirtualIP != "" {
		args = append(args, "--ipv4", n.VirtualIP)
	}
	if n.SocksPort > 0 {
		args = append(args, "--socks5", strconv.Itoa(n.SocksPort))
	}
	for _, peer := range n.Peers {
		args = append(args, "--peers", peer)
	}
	return args
}

// Start launches easytier-core if not already running.
func (m *NetworkManager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil && m.cmd.Process != nil && m.cmd.ProcessState == nil {
		return nil
	}
	secret := ""
	if m.secret != nil {
		secret = m.secret()
	}
	if secret == "" {
		return fmt.Errorf("no link secret stored yet: finish onboarding first")
	}
	core, err := m.ResolveCorePath()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, core, m.Args()...)
	procwin.Hide(cmd) // no console flash if ever run on Windows
	cmd.Env = append(os.Environ(), "ET_NETWORK_SECRET="+secret)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		m.lastErr = err.Error()
		return fmt.Errorf("start easytier-core: %w", err)
	}
	m.cmd = cmd
	m.started = time.Now()
	m.lastErr = ""
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		if err != nil {
			m.lastErr = err.Error()
		}
	}()
	return nil
}

// Stop terminates the core process.
func (m *NetworkManager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil && m.cmd.Process != nil && m.cmd.ProcessState == nil {
		_ = m.cmd.Process.Kill()
	}
	m.cmd = nil
}

// NetworkStatus is the honest, queryable network state. Running only
// means the core process is alive; reachability of MuseBridge is
// proven separately by the daemon's health checks — never conflated.
type NetworkStatus struct {
	Enabled bool      `json:"enabled"`
	Running bool      `json:"running"`
	Since   time.Time `json:"since,omitempty"`
	LastErr string    `json:"last_err,omitempty"`
	Args    []string  `json:"args,omitempty"`
}

func (m *NetworkManager) Status() NetworkStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := NetworkStatus{Enabled: m.cfg.Enabled, LastErr: m.lastErr}
	if m.cmd != nil && m.cmd.Process != nil && m.cmd.ProcessState == nil {
		st.Running = true
		st.Since = m.started
		st.Args = m.Args()
	}
	return st
}
