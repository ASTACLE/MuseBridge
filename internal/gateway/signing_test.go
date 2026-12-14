package gateway

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Signing keys: generated on first run (bundle active+backup and
// a separate update key), persisted encrypted (no private key
// material in the file), stable across reloads, rotatable to the
// pre-pinned backup, exportable/importable with a passphrase,
// and the update private key can be removed leaving the pubkey.
func TestSigningStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	st, err := loadOrCreateSigningStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	view := st.publicView()
	bundle := view["bundle_keys"].([]map[string]any)
	if len(bundle) != 2 {
		t.Fatalf("want active+backup bundle keys, got %d", len(bundle))
	}
	active := 0
	for _, k := range bundle {
		if k["active"].(bool) {
			active++
		}
		if k["public_key"].(string) == "" || k["fingerprint"].(string) == "" {
			t.Fatal("bundle key missing public material")
		}
	}
	if active != 1 {
		t.Fatalf("want exactly one active bundle key, got %d", active)
	}
	upd := view["update_key"].(map[string]any)
	if upd["public_key"].(string) == "" || !upd["private_present"].(bool) {
		t.Fatal("update key not generated")
	}
	// Bundle and update keys must be different keys.
	for _, k := range bundle {
		if k["public_key"] == upd["public_key"] {
			t.Fatal("bundle and update keys must be separate")
		}
	}
	// Encrypted at rest: no private key bytes in the file.
	raw, err := os.ReadFile(signingFilePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, priv := range st.state.BundleKeys {
		if strings.Contains(string(raw), priv) {
			t.Fatal("bundle private key found in plaintext on disk")
		}
	}
	if strings.Contains(string(raw), st.state.UpdatePriv) {
		t.Fatal("update private key found in plaintext on disk")
	}
	if fi, err := os.Stat(signingMasterPath(dir)); err == nil && fi.Mode().Perm() != 0o600 {
		// Windows has no unix perm bits; only assert where meaningful.
		if os.PathSeparator == '/' {
			t.Fatalf("master key perm %v want 0600", fi.Mode().Perm())
		}
	}
	// Reload: same keys, no regeneration.
	st2, err := loadOrCreateSigningStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st2.state.BundleActive != st.state.BundleActive ||
		st2.state.UpdateKeyID != st.state.UpdateKeyID {
		t.Fatal("keys changed across reload")
	}
	// Sign + verify a bundle envelope; tampering breaks it.
	b := &sealedBundle{EphemeralPubKey: "eph", Nonce: "n", Ciphertext: "ct"}
	nodePub := make([]byte, 32)
	if err := st.signBundle(b, "ABCD1234", nodePub); err != nil {
		t.Fatal(err)
	}
	pubRaw, _ := base64.StdEncoding.DecodeString(st.state.BundlePubs[b.KeyID])
	msg := bundleSignedBytes(b.KeyID, b.IssuedAt, b.BundleNonce,
		b.EphemeralPubKey, b.Nonce, b.Ciphertext, "ABCD1234", nodePub)
	sig, _ := base64.StdEncoding.DecodeString(b.Signature)
	if !ed25519.Verify(ed25519.PublicKey(pubRaw), msg, sig) {
		t.Fatal("bundle signature does not verify")
	}
	tampered := bundleSignedBytes(b.KeyID, b.IssuedAt, b.BundleNonce,
		b.EphemeralPubKey, b.Nonce, "evil", "ABCD1234", nodePub)
	if ed25519.Verify(ed25519.PublicKey(pubRaw), tampered, sig) {
		t.Fatal("tampered bundle verified")
	}
	// Rotation switches to the backup and mints a fresh backup.
	oldActive := st.state.BundleActive
	newActive, err := st.rotateBundleKey()
	if err != nil {
		t.Fatal(err)
	}
	if newActive == oldActive || st.state.BundleActive != newActive {
		t.Fatal("rotation did not switch to backup")
	}
	if len(st.state.BundleKeys) != 3 {
		t.Fatalf("want old+active+new backup keys, got %d", len(st.state.BundleKeys))
	}
	// Export/import round-trip; wrong passphrase and short
	// passphrase refused; export contains no plaintext key.
	exp, err := st.exportKey("update", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(exp.Ciphertext, st.state.UpdatePriv) {
		t.Fatal("export leaks private key")
	}
	if _, err := st.exportKey("update", "short"); err == nil {
		t.Fatal("short passphrase accepted")
	}
	if err := st.removeUpdatePrivate(); err != nil {
		t.Fatal(err)
	}
	if st.state.UpdatePriv != "" || st.state.UpdatePub == "" {
		t.Fatal("remove-update-private must keep the public key")
	}
	if _, err := st.signManifest("v9.9.9", "https://example.invalid/x", strings.Repeat("a", 64)); err == nil {
		t.Fatal("sign-manifest must refuse after private removal")
	}
	if err := st.importKey(exp, "wrong passphrase entirely"); err == nil {
		t.Fatal("import with wrong passphrase accepted")
	}
	if err := st.importKey(exp, "correct horse battery staple"); err != nil {
		t.Fatalf("import restore failed: %v", err)
	}
	if st.state.UpdatePriv == "" {
		t.Fatal("update private not restored")
	}
	// Manifest signing verifies under the update public key.
	m, err := st.signManifest("v9.9.9", "https://example.invalid/x", strings.Repeat("A", 64))
	if err != nil {
		t.Fatal(err)
	}
	updPub, _ := base64.StdEncoding.DecodeString(st.state.UpdatePub)
	msig, _ := base64.StdEncoding.DecodeString(m["signature"].(string))
	mmsg := []byte(strings.Join([]string{
		updateSignDomain, "v9.9.9", strings.Repeat("a", 64),
		"https://example.invalid/x", st.state.UpdateKeyID,
		strconv.FormatInt(m["issued_at"].(int64), 10),
	}, "\n"))
	if !ed25519.Verify(ed25519.PublicKey(updPub), mmsg, msig) {
		t.Fatal("manifest signature does not verify")
	}
	// A foreign update key import is refused (no silent trust swap).
	other, err := loadOrCreateSigningStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := other.exportKey("update", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.importKey(foreign, "correct horse battery staple"); err == nil {
		t.Fatal("foreign update key import accepted")
	}
}
