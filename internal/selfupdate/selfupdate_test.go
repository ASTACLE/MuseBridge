package selfupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestStageVerifyFlipRollback(t *testing.T) {
	src := t.TempDir()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "musebridge.exe"), []byte("new-binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := BuildManifest("v9.9.9", src, []string{"musebridge.exe"})
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m.Sign(priv)
	if err := m.Verify(pub, src); err != nil {
		t.Fatal(err)
	}
	// Tamper after signing: signature must fail.
	bad := m
	bad.Files = append([]FileEntry(nil), m.Files...)
	bad.Files[0].SHA256 = "00"
	if err := bad.Verify(pub, src); err == nil {
		t.Fatal("tampered manifest verified")
	}
	final, err := Stage(root, src, m, pub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(final, "musebridge.exe")); err != nil {
		t.Fatal(err)
	}
	if _, err := FlipPointer(root, "v9.9.8", filepath.Join(root, "release", "MuseBridge-v9.9.8")); err != nil {
		t.Fatal(err)
	}
	p, err := FlipPointer(root, "v9.9.9", final)
	if err != nil || p.Prev == "" {
		t.Fatalf("flip: %+v %v", p, err)
	}
	back, err := RollbackPointer(root)
	if err != nil || back.Dir != p.Prev {
		t.Fatalf("rollback: %+v %v", back, err)
	}
}
