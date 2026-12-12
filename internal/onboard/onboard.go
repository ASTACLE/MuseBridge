// Package onboard is the first-run configuration guide's backend:
// environment checks (Tailscale, serve mappings), automatic
// tailnet-only serve setup, autostart, and the generated text the
// user copies to their Muse. The user only installs, logs into
// Tailscale on both sides, copies one text, and clicks approval
// cards; everything here is the program doing the rest.
package onboard

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GatewayPort is the tailnet HTTPS port the gateway is served on;
// MCPPort is 1MCP's. Both are tailnet-only (serve, not funnel).
const (
	GatewayPort = 9444
	MCPPort     = 9443
)

// TailscaleState is what the guide's first step shows.
type TailscaleState struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	DNSName   string `json:"dns_name"`
	// ServeGateway / ServeMCP: the tailnet mappings already exist.
	ServeGateway bool `json:"serve_gateway"`
	ServeMCP     bool `json:"serve_mcp"`
}

func tailscaleExe() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\Tailscale\tailscale.exe`,
		`C:\Program Files (x86)\Tailscale\tailscale.exe`,
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func runTailscale(args ...string) (string, error) {
	exe := tailscaleExe()
	if exe == "" {
		return "", fmt.Errorf("tailscale not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	procwin.Hide(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// CheckTailscale reports install/login state and existing serve
// mappings. It never changes anything.
func CheckTailscale() TailscaleState {
	st := TailscaleState{Installed: tailscaleExe() != ""}
	if !st.Installed {
		return st
	}
	out, err := runTailscale("status", "--json")
	if err == nil {
		var parsed struct {
			BackendState string
			Self         struct{ DNSName string }
		}
		if json.Unmarshal([]byte(out), &parsed) == nil {
			st.Running = parsed.BackendState == "Running"
			st.DNSName = strings.TrimSuffix(parsed.Self.DNSName, ".")
		}
	}
	if serve, err := runTailscale("serve", "status"); err == nil {
		st.ServeGateway = strings.Contains(serve, fmt.Sprintf(":%d", GatewayPort))
		st.ServeMCP = strings.Contains(serve, fmt.Sprintf(":%d", MCPPort))
	}
	return st
}

// SetupServe mounts the gateway and 1MCP on the tailnet (serve =
// tailnet only, never funnel/public). Idempotent: re-running with
// the same mapping is fine. gatewayAddr is host:port of the local
// backend; mcpLocal is 1MCP's local address.
func SetupServe(gatewayAddr, mcpLocal string) error {
	if _, err := runTailscale("serve", "--bg",
		fmt.Sprintf("--https=%d", GatewayPort), "http://"+gatewayAddr); err != nil {
		return fmt.Errorf("serve gateway: %w", err)
	}
	if _, err := runTailscale("serve", "--bg",
		fmt.Sprintf("--https=%d", MCPPort), "http://"+mcpLocal); err != nil {
		return fmt.Errorf("serve 1mcp: %w", err)
	}
	return nil
}

// StopServe pauses the tailnet mappings (MuseLink-style pause):
// gateway and 1MCP stop being reachable from the tailnet until
// SetupServe runs again. Local window keeps working.
func StopServe() error {
	for _, port := range []int{GatewayPort, MCPPort} {
		if _, err := runTailscale("serve", fmt.Sprintf("--https=%d", port), "off"); err != nil {
			return fmt.Errorf("serve off %d: %w", port, err)
		}
	}
	return nil
}

// GatewayURL is the address Muse calls, once serve is set up.
func GatewayURL(dnsName string) string {
	return fmt.Sprintf("https://%s:%d", dnsName, GatewayPort)
}

// State persists whether the guide finished, so first run opens it
// and later runs go straight to the dashboard.
type State struct {
	Done bool `json:"done"`
}

func LoadState(dir string) State {
	data, err := os.ReadFile(filepath.Join(dir, "onboard.json"))
	if err != nil {
		return State{}
	}
	var st State
	_ = json.Unmarshal(data, &st)
	return st
}

func SaveState(dir string, st State) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, _ := json.Marshal(st)
	return atomicfile.Write(filepath.Join(dir, "onboard.json"), data, 0o600)
}

// Peer is one other device on the tailnet, as the account wizard
// shows it while waiting for a new Muse to join.
type Peer struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

// Peers lists tailnet devices (excluding this machine). Empty when
// Tailscale is not installed/running; callers must treat the knock
// request, not this list, as the source of truth.
func Peers() []Peer {
	out, err := runTailscale("status", "--json")
	if err != nil {
		return nil
	}
	var parsed struct {
		Peer map[string]struct {
			HostName string
			DNSName  string
			Online   bool
		}
	}
	if json.Unmarshal([]byte(out), &parsed) != nil {
		return nil
	}
	peers := []Peer{}
	seen := map[string]bool{}
	for _, p := range parsed.Peer {
		name := p.HostName
		if name == "" {
			name = strings.TrimSuffix(p.DNSName, ".")
		}
		// Funnel ingress nodes are Tailscale plumbing, not devices
		// the user would recognize; duplicates collapse to one.
		if name == "" || name == "funnel-ingress-node" || seen[name] {
			continue
		}
		seen[name] = true
		peers = append(peers, Peer{Name: name, Online: p.Online})
	}
	return peers
}
