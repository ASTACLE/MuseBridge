package config

import (
	"context"
	"encoding/json"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// mcpServePort is the Tailscale Serve port 1MCP is exposed on. The
// gateway reaches 1MCP through Serve (not loopback) because 1MCP
// refuses dc tools from loopback sessions; see DefaultMCPAddr.
const mcpServePort = "9443"

// discoverMCPAddr finds the 1MCP Serve address without configuration:
// it asks the local Tailscale CLI for this machine's tailnet DNS name
// and builds https://<name>:9443/mcp. This is what makes a plain
// double-click work — no environment variable, no launcher script.
// Returns "" when Tailscale is absent, stopped, or has no DNS name;
// the caller then falls back to the placeholder, which fails loudly.
func discoverMCPAddr() string {
	bin := tailscaleBinary()
	if bin == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "status", "--json")
	procwin.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	var status struct {
		Self struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return ""
	}
	name := strings.TrimSuffix(strings.TrimSpace(status.Self.DNSName), ".")
	if name == "" {
		return ""
	}
	return "https://" + name + ":" + mcpServePort + "/mcp"
}

// tailscaleBinary locates the Tailscale CLI: PATH first, then the
// standard Windows install location (the installer does not always
// add it to PATH).
func tailscaleBinary() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\Tailscale\tailscale.exe`,
		filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"),
	} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
