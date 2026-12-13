package musemesh

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Self-update (step 8). The manifest is a small JSON document:
//
//	{"version":"0.5.0","url":"https://.../musemesh_linux_amd64",
//	 "sha256":"<hex>","signature":"<base64 ed25519 over version+sha256>"}
//
// Rules, from docs/musemesh-research.md: checksum alone is not enough
// (same-source swap), so a signature by the pinned public key in
// config is mandatory; the previous binary is kept as .old and a
// failed post-update self-check rolls back. No manifest URL or no
// public key = updates refused, honestly reported, never silent.

type UpdateManifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

func manifestSignedBytes(m UpdateManifest) []byte {
	return []byte(m.Version + "\n" + strings.ToLower(m.SHA256) + "\n" + m.URL)
}

// VerifyManifest checks the ed25519 signature against the pinned key.
func VerifyManifest(m UpdateManifest, pubKeyB64 string) error {
	if strings.TrimSpace(pubKeyB64) == "" {
		return fmt.Errorf("no update public key pinned in config: refusing update")
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKeyB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("bad update public key in config")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.Signature))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), manifestSignedBytes(m), sig) {
		return fmt.Errorf("update manifest signature verification failed")
	}
	if len(m.SHA256) != 64 || m.Version == "" || m.URL == "" {
		return fmt.Errorf("update manifest incomplete")
	}
	return nil
}

// ApplyUpdate downloads, verifies and swaps the running binary,
// keeping the previous one at <exe>.old for rollback. It does not
// restart the process; the caller (service manager / watchdog) does,
// and RollbackUpdate restores .old if the new binary fails its
// self-check.
func ApplyUpdate(ctx context.Context, m UpdateManifest, pubKeyB64, exePath string) error {
	if err := VerifyManifest(m, pubKeyB64); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("update download http %d", resp.StatusCode)
	}
	dir := filepath.Dir(exePath)
	tmp, err := os.CreateTemp(dir, ".musemesh-update-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 512<<20)); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	_ = tmp.Close()
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(m.SHA256) {
		_ = os.Remove(tmpName)
		return fmt.Errorf("update binary sha256 mismatch, discarded")
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("keep previous binary: %w", err)
	}
	if err := os.Rename(tmpName, exePath); err != nil {
		_ = os.Rename(oldPath, exePath) // roll back the swap itself
		return fmt.Errorf("install new binary: %w", err)
	}
	return nil
}

// RollbackUpdate restores <exe>.old over the current binary.
func RollbackUpdate(exePath string) error {
	oldPath := exePath + ".old"
	if _, err := os.Stat(oldPath); err != nil {
		return fmt.Errorf("no previous binary to roll back to")
	}
	bad := exePath + ".bad"
	_ = os.Remove(bad)
	if err := os.Rename(exePath, bad); err != nil {
		return err
	}
	if err := os.Rename(oldPath, exePath); err != nil {
		_ = os.Rename(bad, exePath)
		return err
	}
	_ = os.Remove(bad)
	return nil
}

// CheckUpdate fetches and verifies the manifest; returns it only when
// it names a different version than the running one.
func (d *Daemon) CheckUpdate(ctx context.Context) (*UpdateManifest, error) {
	if strings.TrimSpace(d.cfg.UpdateManifestURL) == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.cfg.UpdateManifestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update manifest http %d", resp.StatusCode)
	}
	var m UpdateManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, err
	}
	if err := VerifyManifest(m, d.cfg.UpdatePubKey); err != nil {
		return nil, err
	}
	if m.Version == Version {
		return nil, nil
	}
	return &m, nil
}

// updateLoop checks daily-ish. Applying requires a restart to take
// effect, so the loop only downloads+swaps and reports; the service
// layer restarts, and the new binary's first /status self-check is
// the health gate (see docs/musemesh.md). A version that fails once
// is cooled down in-process to avoid update/rollback loops.
func (d *Daemon) updateLoop(ctx context.Context) {
	if strings.TrimSpace(d.cfg.UpdateManifestURL) == "" {
		return
	}
	cooldown := map[string]bool{}
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		m, err := d.CheckUpdate(ctx)
		switch {
		case err != nil:
			d.log.Printf("musemesh: update check failed: %v", err)
		case m != nil && !cooldown[m.Version]:
			exe, err := os.Executable()
			if err != nil {
				d.log.Printf("musemesh: update: locate executable: %v", err)
				break
			}
			if err := ApplyUpdate(ctx, *m, d.cfg.UpdatePubKey, exe); err != nil {
				cooldown[m.Version] = true
				d.log.Printf("musemesh: update to %s failed (cooled down): %v", m.Version, err)
			} else {
				d.log.Printf("musemesh: updated binary to %s; restart to apply, previous kept as .old", m.Version)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
