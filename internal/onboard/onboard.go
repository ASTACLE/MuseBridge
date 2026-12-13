// Package onboard is the first-run configuration guide's backend:
// autostart, the embedded 1MCP installer/supervisor, and the
// generated text the user copies to their Muse. The only network
// channel is EasyTier (Link); the old Tailscale tailnet backup was
// removed (2026-12-13) — no serve mappings, no peer discovery.
package onboard

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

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
