package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/config"
)

// No compiled-in peer: a fresh install has no initial node
// until the operator configures one (settings POST or
// MUSEBRIDGE_LINK_PEERS). Shipping one operator's relay as
// every install's default sent new nodes to a stranger's
// server.
func TestLinkPeersNoCompiledDefault(t *testing.T) {
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "")
	cfg, err := loadLinkConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Peers) != 0 {
		t.Fatalf("fresh link config peers = %v, want none", cfg.Peers)
	}
}

// Environment supplies peers for first-run setup; a saved
// config file (existing deployment) wins over the environment
// and keeps working with no environment at all — removing the
// compiled-in default must not disconnect an install that
// already persisted its peers when the secret was saved.
func TestLinkPeersEnvAndPersistedPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "tcp://203.0.113.10:443, udp://203.0.113.11:11010")
	cfg, err := loadLinkConfig(dir)
	if err != nil || len(cfg.Peers) != 2 {
		t.Fatalf("env peers: %+v err=%v", cfg, err)
	}
	if err := saveLinkConfig(dir, linkConfig{
		NetworkName: "Link",
		Peers:       []string{"tcp://198.51.100.7:443"},
		Secret:      "link-pass",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadLinkConfig(dir)
	if err != nil || len(cfg.Peers) != 1 || cfg.Peers[0] != "tcp://198.51.100.7:443" {
		t.Fatalf("persisted peers must win over env: %+v err=%v", cfg, err)
	}
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "")
	cfg, err = loadLinkConfig(dir)
	if err != nil || len(cfg.Peers) != 1 || cfg.Secret != "link-pass" {
		t.Fatalf("existing deployment without env: %+v err=%v", cfg, err)
	}
}

// First-run requirement at the settings boundary: saving a
// secret with no peers anywhere is refused with instructions;
// supplying peers in the same POST works.
func TestLinkSecretSaveRequiresPeers(t *testing.T) {
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "")
	s := &Server{cfg: config.Config{DataDir: t.TempDir()}}
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/local/v1/settings/link-secret", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.localLinkSecretHandler(rec, req)
		return rec
	}
	if rec := post(`{"link_secret":"pw"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("secret without peers: want 400 got %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(`{"link_secret":"pw","link_peers":["tcp://203.0.113.10:443"]}`); rec.Code != http.StatusOK {
		t.Fatalf("secret with peers: want 200 got %d %s", rec.Code, rec.Body.String())
	}
	// Once peers are persisted, rotating only the secret works
	// (the existing-deployment path).
	if rec := post(`{"link_secret":"pw2"}`); rec.Code != http.StatusOK {
		t.Fatalf("secret rotation with persisted peers: want 200 got %d %s", rec.Code, rec.Body.String())
	}
}

// Minting refuses incomplete configuration before creating the
// account: no orphan account, knock re-queued by the caller.
func TestMintBundleIncompleteConfig(t *testing.T) {
	s, dir := v2Server(t)
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "")
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	pr := &pairRequest{
		ID: "p1", Name: "待加入的 Muse",
		ExpiresAt: time.Now().Add(30 * time.Minute),
		State:     "decided", decided: make(chan bool, 1),
	}
	if _, err := s.mintBundle(pr, "AABBCCDD11223344"); !errors.Is(err, errLinkConfigIncomplete) {
		t.Fatalf("mint without peers: err=%v, want errLinkConfigIncomplete", err)
	}
	if pr.AccountID != "" {
		t.Fatalf("account created despite incomplete config: %s", pr.AccountID)
	}
	// Peers present but no ExtraAddr: same refusal.
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "tcp://203.0.113.10:443")
	s.cfg.ExtraAddr = ""
	if _, err := s.mintBundle(pr, "AABBCCDD11223344"); !errors.Is(err, errLinkConfigIncomplete) {
		t.Fatalf("mint without extra addr: err=%v, want errLinkConfigIncomplete", err)
	}
	if pr.AccountID != "" {
		t.Fatalf("account created despite missing extra addr: %s", pr.AccountID)
	}
}
