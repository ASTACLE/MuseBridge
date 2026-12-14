// Package selfupdate: atomic version switch with signed manifest,
// health gate and rollback (2026-12-14 部署自更新）.
//
// Root gaps it closes: deploy used to stop the old exe, copy new
// exes over it in place, and hope; a bad build left MB offline
// until SSH revived it, and the deploy process itself was a child
// of MB, so stopping MB killed the deploy mid-switch. Now the
// new version stages into its own directory, hashes verify
// against the manifest before anything stops, the current-version
// pointer flips atomically (temp file + rename), and a failed
// health check flips it back and restarts the previous version.
package selfupdate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// SignDomain separates self-update signatures from every other
// signing use (bundle/update-manifest keys are never reused
// across domains).
const SignDomain = "musebridge-selfupdate-v1"

type FileEntry struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is the signed release description. Signature covers
// Canonical() bytes with the update key; KeyID is its fingerprint.
type Manifest struct {
	Version   string      `json:"version"`
	Files     []FileEntry `json:"files"`
	IssuedAt  int64       `json:"issued_at"`
	KeyID     string      `json:"key_id,omitempty"`
	Signature string      `json:"signature,omitempty"`
}

func (m Manifest) Canonical() []byte {
	files := append([]FileEntry(nil), m.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	parts := []string{SignDomain, m.Version, fmt.Sprint(m.IssuedAt), m.KeyID}
	for _, f := range files {
		parts = append(parts, f.Name+" "+strings.ToLower(f.SHA256)+" "+fmt.Sprint(f.Size))
	}
	return []byte(strings.Join(parts, "\n"))
}

// Sign fills KeyID/Signature with the update private key.
func (m *Manifest) Sign(priv ed25519.PrivateKey) {
	pub := priv.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	m.KeyID = hex.EncodeToString(sum[:8])
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.Canonical()))
}

// Verify checks signature (when pub given) and that every file in
// dir matches its manifest hash/size. Extra files are ignored;
// missing or altered files fail closed.
func (m Manifest) Verify(pub ed25519.PublicKey, dir string) error {
	if m.Version == "" || len(m.Files) == 0 {
		return fmt.Errorf("manifest empty")
	}
	if pub != nil {
		sig, err := base64.StdEncoding.DecodeString(m.Signature)
		if err != nil || !ed25519.Verify(pub, m.Canonical(), sig) {
			return fmt.Errorf("manifest signature invalid")
		}
	}
	for _, f := range m.Files {
		if filepath.Base(f.Name) != f.Name {
			return fmt.Errorf("manifest file name not bare: %s", f.Name)
		}
		data, err := os.ReadFile(filepath.Join(dir, f.Name))
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Name, err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != strings.ToLower(f.SHA256) || int64(len(data)) != f.Size {
			return fmt.Errorf("hash mismatch: %s", f.Name)
		}
	}
	return nil
}

// BuildManifest hashes the named files in dir.
func BuildManifest(version, dir string, names []string) (Manifest, error) {
	m := Manifest{Version: version, IssuedAt: time.Now().Unix()}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return m, err
		}
		sum := sha256.Sum256(data)
		m.Files = append(m.Files, FileEntry{Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))})
	}
	return m, nil
}

// Pointer is the atomically-flipped current-version record.
type Pointer struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	Prev    string `json:"prev,omitempty"`
	At      int64  `json:"at"`
}

func pointerPath(deployRoot string) string {
	return filepath.Join(deployRoot, "current.json")
}

func ReadPointer(deployRoot string) (Pointer, error) {
	var p Pointer
	data, err := os.ReadFile(pointerPath(deployRoot))
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(data, &p)
	return p, err
}

// FlipPointer atomically records dir as current, remembering the
// previous dir for rollback.
func FlipPointer(deployRoot, version, dir string) (Pointer, error) {
	prev, _ := ReadPointer(deployRoot)
	p := Pointer{Version: version, Dir: dir, Prev: prev.Dir, At: time.Now().Unix()}
	data, _ := json.Marshal(p)
	if err := atomicfile.Write(pointerPath(deployRoot), data, 0o600); err != nil {
		return p, err
	}
	return p, nil
}

// RollbackPointer flips back to Prev; error when none recorded.
func RollbackPointer(deployRoot string) (Pointer, error) {
	cur, err := ReadPointer(deployRoot)
	if err != nil {
		return cur, err
	}
	if cur.Prev == "" {
		return cur, fmt.Errorf("no previous version recorded")
	}
	p := Pointer{Version: filepath.Base(cur.Prev), Dir: cur.Prev, Prev: cur.Dir, At: time.Now().Unix()}
	data, _ := json.Marshal(p)
	if err := atomicfile.Write(pointerPath(deployRoot), data, 0o600); err != nil {
		return p, err
	}
	return p, nil
}

// Stage copies manifest files from srcDir into a fresh staging
// dir under deployRoot/release, verifies hashes there, then
// renames it to release/MuseBridge-<version> in one rename.
// The running version is never touched.
func Stage(deployRoot, srcDir string, m Manifest, pub ed25519.PublicKey) (string, error) {
	if err := m.Verify(pub, srcDir); err != nil {
		return "", err
	}
	releaseRoot := filepath.Join(deployRoot, "release")
	if err := os.MkdirAll(releaseRoot, 0o700); err != nil {
		return "", err
	}
	staging := filepath.Join(releaseRoot, ".staging-"+m.Version)
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return "", err
	}
	for _, f := range m.Files {
		data, err := os.ReadFile(filepath.Join(srcDir, f.Name))
		if err != nil {
			return "", err
		}
		if err := atomicfile.Write(filepath.Join(staging, f.Name), data, 0o700); err != nil {
			return "", err
		}
	}
	if err := m.Verify(pub, staging); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	final := filepath.Join(releaseRoot, "MuseBridge-"+m.Version)
	if _, err := os.Stat(final); err == nil {
		backup := final + ".prev-" + fmt.Sprint(time.Now().Unix())
		if err := os.Rename(final, backup); err != nil {
			return "", err
		}
	}
	if err := os.Rename(staging, final); err != nil {
		return "", err
	}
	return final, nil
}
