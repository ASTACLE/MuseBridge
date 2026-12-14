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
	"strings"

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

// ManagedMCPPort is the loopback port of the 1MCP instance
// MuseBridge itself starts and owns (embedded, not an external
// service). It is deliberately not 3050: an external 1MCP left
// running on 3050 must never be silently adopted as if it were
// the embedded one (2026-12-13 owner order: 1MCP runs inside
// MuseBridge, started by it, killed with it).
const ManagedMCPPort = 13050

// DefaultMCPAddr is the embedded 1MCP endpoint.
const DefaultMCPAddr = "http://127.0.0.1:13050/mcp"

// LocalMCPAddr is the embedded loopback endpoint (same as default).
const LocalMCPAddr = DefaultMCPAddr

// Config is the runtime configuration for the skeleton backend.
//
// Machine-specific values (virtual-network listen address, relay
// member address, authorized workspace root) are configuration,
// never compiled-in defaults from one operator's machine. Each
// resolves the same way: environment variable wins, then
// DataDir/config.json, then empty/convention. See README
// "配置（换机器复用）" for the full table.
type Config struct {
	// Addr is the loopback address the backend listens on.
	Addr string
	// ExtraAddr is an optional second listen address on a private
	// virtual-network interface (the PC's EasyTier address) from
	// MUSEBRIDGE_EXTRA_ADDR or config.json "extra_addr". Empty =
	// loopback only (default); there is no guessed fallback
	// address, because a guessed one would point new nodes at a
	// door nobody is listening on.
	ExtraAddr string
	// LocalRelayIP is the relay member address allowed on
	// /local/ routes, from config.json "local_relay_ip"
	// (MUSEBRIDGE_LOCAL_RELAY_IP overrides it at request time;
	// empty = the reserved subnet convention in the gateway).
	LocalRelayIP string
	// WorkspaceRoot is the authorized directory behind the
	// "muse" root alias, from MUSEBRIDGE_WORKSPACE_ROOT or
	// config.json "workspace_root". Empty until configured or
	// migrated from existing token records (see main).
	WorkspaceRoot string
	// MCPAddr is the 1MCP HTTP endpoint the gateway calls.
	MCPAddr string
	// DataDir is where the app keeps its log and (later) token data.
	DataDir string
}

// fileConfig is DataDir/config.json: the one place operator
// settings persist. Every writer must round-trip the whole
// struct — SavePort used to rewrite the file with only the
// port, which would silently drop extra_addr/workspace_root
// the moment the Settings page saved a port.
type fileConfig struct {
	Port          int    `json:"port,omitempty"`
	ExtraAddr     string `json:"extra_addr,omitempty"`
	LocalRelayIP  string `json:"local_relay_ip,omitempty"`
	WorkspaceRoot string `json:"workspace_root,omitempty"`
}

func loadFileConfig(dataDir string) fileConfig {
	var f fileConfig
	if data, err := os.ReadFile(filepath.Join(dataDir, "config.json")); err == nil {
		_ = json.Unmarshal(data, &f)
	}
	return f
}

func saveFileConfig(dataDir string, f fileConfig) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(f, "", "  ")
	return atomicfile.Write(filepath.Join(dataDir, "config.json"), data, 0o600)
}

// Default returns the skeleton configuration. The 1MCP address is
// the embedded instance MuseBridge starts itself; the
// MUSEBRIDGE_MCP_ADDR override exists only for development.
func Default() Config {
	mcpAddr := os.Getenv("MUSEBRIDGE_MCP_ADDR")
	if mcpAddr == "" {
		mcpAddr = DefaultMCPAddr
	}
	dir := defaultDataDir()
	f := loadFileConfig(dir)
	return Config{
		Addr:          "127.0.0.1:" + strconv.Itoa(Port(dir)),
		ExtraAddr:     ExtraAddr(dir),
		LocalRelayIP:  strings.TrimSpace(f.LocalRelayIP),
		WorkspaceRoot: WorkspaceRoot(dir),
		MCPAddr:       mcpAddr,
		DataDir:       dir,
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
	if f := loadFileConfig(dataDir); ValidPort(f.Port) {
		return f.Port
	}
	return 18080
}

func ValidPort(n int) bool { return n >= 1024 && n <= 65535 }

// SavePort persists the chosen port for the next start,
// preserving every other config.json key.
func SavePort(dataDir string, port int) error {
	if !ValidPort(port) {
		return fmt.Errorf("port %d out of range 1024-65535", port)
	}
	f := loadFileConfig(dataDir)
	f.Port = port
	return saveFileConfig(dataDir, f)
}

// SaveWorkspaceRoot persists the authorized workspace root
// (first-run configuration or migration from token records),
// preserving every other config.json key.
func SaveWorkspaceRoot(dataDir, root string) error {
	f := loadFileConfig(dataDir)
	f.WorkspaceRoot = root
	return saveFileConfig(dataDir, f)
}

// WorkspaceRoot resolves the authorized workspace root:
// MUSEBRIDGE_WORKSPACE_ROOT wins, then config.json
// "workspace_root", else "" (unconfigured — file routes refuse
// the root instead of guessing an operator's drive layout).
func WorkspaceRoot(dataDir string) string {
	if v := strings.TrimSpace(os.Getenv("MUSEBRIDGE_WORKSPACE_ROOT")); v != "" {
		return v
	}
	return strings.TrimSpace(loadFileConfig(dataDir).WorkspaceRoot)
}

// CommonWorkspaceRoot picks the migration candidate from
// existing token records. Callers pass ACTIVE tokens only (a
// disabled token's roots must not veto or steer migration).
// The bar is deliberately strict: every rooted token's FULL
// roots list must agree exactly — same entries, same order —
// after filepath.Clean normalization (trailing separators and
// "." segments are spelling, not disagreement; comparison is
// case-insensitive for Windows paths). Comparing only roots[0]
// migrated a root while tokens actually authorized different
// sets, silently dropping the difference. It never widens
// access (no common-ancestor guessing). On failure it returns
// "" plus a human reason for the startup log, so "no migration"
// is never a silent mystery; the operator then configures the
// root explicitly. Rootless tokens do not vote.
func CommonWorkspaceRoot(tokenRoots [][]string) (string, string) {
	var agreed []string // cleaned roots of the first rooted token
	rooted := 0
	for _, roots := range tokenRoots {
		cleaned := make([]string, 0, len(roots))
		for _, r := range roots {
			if r = strings.TrimSpace(r); r != "" {
				cleaned = append(cleaned, filepath.Clean(r))
			}
		}
		if len(cleaned) == 0 {
			continue
		}
		rooted++
		if agreed == nil {
			agreed = cleaned
			continue
		}
		if len(cleaned) != len(agreed) {
			return "", fmt.Sprintf("active tokens authorize different root sets (%v vs %v)", agreed, cleaned)
		}
		for i := range cleaned {
			if !strings.EqualFold(cleaned[i], agreed[i]) {
				return "", fmt.Sprintf("active tokens authorize different root sets (%v vs %v)", agreed, cleaned)
			}
		}
	}
	if rooted == 0 {
		return "", "no active token carries roots to migrate from"
	}
	return agreed[0], ""
}

// ExtraAddr returns the validated virtual-network listen
// address: MUSEBRIDGE_EXTRA_ADDR wins, then config.json
// "extra_addr". The value must be a private or loopback IP with
// a valid port, else "". Public or wildcard binds are refused
// so the gateway can never be exposed to the open internet by a
// stray environment variable or config value.
func ExtraAddr(dataDir string) string {
	v := strings.TrimSpace(os.Getenv("MUSEBRIDGE_EXTRA_ADDR"))
	if v == "" {
		v = strings.TrimSpace(loadFileConfig(dataDir).ExtraAddr)
	}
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
