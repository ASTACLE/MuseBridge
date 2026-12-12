// Package config holds the backend configuration and the data directory.
// No tokens, secrets, or machine-specific values live here.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Version is the app version. version.txt at the repo root is
// the single source of truth: scripts/build.ps1 injects it at
// link time (-X .../internal/config.Version), and a guard test
// (version_test.go) fails if web/package.json drifts from it.
// The "dev" default marks a binary built outside build.ps1 —
// a hardcoded copy here silently went stale (v0.4.18 while
// version.txt said v0.4.34), which is why there is none anymore.
// APIVersion is the /api/v1/ interface version from the design
// doc section 2.1, not the app version.
var Version = "dev"

const APIVersion = "1"

// DefaultAddr is the loopback address the backend listens on. The backend
// never listens on 0.0.0.0.
const DefaultAddr = "127.0.0.1:18080"

// DefaultMCPAddr is the 1MCP endpoint the gateway talks to first:
// loopback on the same PC. Verified 2026-12-12 against 1MCP 0.40.3:
// dc get_config and start_process succeed over loopback repeatedly,
// so the gateway no longer depends on Tailscale Serve for 1MCP.
// If loopback connect fails, the client rediscovers the Tailscale
// Serve address (DiscoverMCPAddr) as fallback, then alternates.
const DefaultMCPAddr = "http://127.0.0.1:3050/mcp"

// LocalMCPAddr is the loopback 1MCP endpoint (same as default).
const LocalMCPAddr = DefaultMCPAddr

// Config is the runtime configuration for the skeleton backend.
type Config struct {
	// Addr is the loopback address the backend listens on.
	Addr string
	// ExtraAddr is an optional second listen address on a private
	// virtual-network interface (e.g. EasyTier 10.0.0.1:18080) from
	// MUSEBRIDGE_EXTRA_ADDR. Empty = loopback only (default).
	ExtraAddr string
	// MCPAddr is the 1MCP HTTP endpoint the gateway calls.
	MCPAddr string
	// DataDir is where the app keeps its log and (later) token data.
	DataDir string
}

// Default returns the skeleton configuration. The 1MCP address comes
// from MUSEBRIDGE_MCP_ADDR when set; otherwise loopback
// DefaultMCPAddr, with Tailscale Serve rediscovery as fallback on
// connect failure (see cmd/musebridge alternating rediscover).
func Default() Config {
	mcpAddr := os.Getenv("MUSEBRIDGE_MCP_ADDR")
	if mcpAddr == "" {
		mcpAddr = DefaultMCPAddr
	}
	dir := defaultDataDir()
	return Config{
		Addr:      "127.0.0.1:" + strconv.Itoa(Port(dir)),
		ExtraAddr: ExtraAddr(),
		MCPAddr:   mcpAddr,
		DataDir:   dir,
	}
}

// BackendURL is the address the window loads the frontend from.
func (c Config) BackendURL() string {
	return "http://" + c.Addr
}

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "MuseBridge")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "MuseBridge-data"
	}
	return filepath.Join(home, ".config", "MuseBridge")
}

// Port resolves the gateway port: MUSEBRIDGE_PORT env wins, then
// DataDir/config.json {"port": N} (written by the Settings page),
// then 18080. Invalid values fall back to the default.
func Port(dataDir string) int {
	if v := os.Getenv("MUSEBRIDGE_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && ValidPort(n) {
			return n
		}
	}
	if data, err := os.ReadFile(filepath.Join(dataDir, "config.json")); err == nil {
		var f struct {
			Port int `json:"port"`
		}
		if json.Unmarshal(data, &f) == nil && ValidPort(f.Port) {
			return f.Port
		}
	}
	return 18080
}

func ValidPort(n int) bool { return n >= 1024 && n <= 65535 }

// SavePort persists the chosen port for the next start.
func SavePort(dataDir string, port int) error {
	if !ValidPort(port) {
		return fmt.Errorf("port %d out of range 1024-65535", port)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(map[string]int{"port": port}, "", "  ")
	return atomicfile.Write(filepath.Join(dataDir, "config.json"), data, 0o600)
}

// ExtraAddr returns the validated MUSEBRIDGE_EXTRA_ADDR value: a
// private or loopback IP with a valid port, else "". Public or
// wildcard binds are refused so the gateway can never be exposed
// to the open internet by a stray environment variable.
func ExtraAddr() string {
	v := os.Getenv("MUSEBRIDGE_EXTRA_ADDR")
	host, portStr, err := net.SplitHostPort(v)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(host)
	port, err := strconv.Atoi(portStr)
	if ip == nil || err != nil || !ValidPort(port) {
		return ""
	}
	if !ip.IsPrivate() && !ip.IsLoopback() {
		return ""
	}
	return net.JoinHostPort(host, portStr)
}
