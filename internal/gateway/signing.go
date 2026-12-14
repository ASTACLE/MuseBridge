package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
	"github.com/ASTACLE/MuseBridge/internal/audit"
)

// Signing keys (MuseMesh security foundation, 2026-12-14).
//
// Two separate ed25519 key families, deliberately not shared:
//   - bundle keys (active + pre-generated backup): sign pairing v2
//     sealed bundles so a node can verify the bundle really came
//     from this MuseBridge before decrypting it. The Osaka knock
//     relay (or anyone who compromises it) can no longer fabricate
//     a bundle pointing a fresh node at an attacker's network.
//     Public keys are pinned in the node tool; the backup key is
//     pinned at the same time so rotation never needs a flag day.
//   - update key: signs MuseMesh release manifests. Separate so
//     compromising the always-online bundle key cannot sign code,
//     and so the update private key can be exported (encrypted,
//     for the owner's password manager) and then removed from MB,
//     leaving only the public key behind.
//
// Private keys are stored AES-256-GCM-encrypted under a machine-
// local master key file (0600, same posture as link-secret.key:
// protects against casual browsing / single-file backup leakage,
// not against an attacker who owns the data directory). Private
// key material never appears in responses, logs, or the repo;
// only public keys and fingerprints (sha256[:8] hex) are shown.

const (
	signingAAD        = "musemesh-signing-keys-v1"
	bundleSignDomain  = "musemesh-pairing-v2-bundle"
	updateSignDomain  = "musemesh-update-manifest-v2"
	keyExportFormat   = "musemesh-key-export-v1"
	exportPBKDF2Iters = 600000
)

func keyFingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// signingState is the plaintext (memory / inside the encrypted
// file only) form. BundleKeys maps key id (fingerprint) to the
// base64 private key; BundlePubs keeps public keys even if a
// private key is ever removed.
type signingState struct {
	Version      int               `json:"version"`
	BundleActive string            `json:"bundle_active"`
	BundleKeys   map[string]string `json:"bundle_keys"`
	BundlePubs   map[string]string `json:"bundle_pubs"`
	UpdatePriv   string            `json:"update_priv,omitempty"`
	UpdatePub    string            `json:"update_pub"`
	UpdateKeyID  string            `json:"update_key_id"`
}

type signingStore struct {
	mu    sync.Mutex
	dir   string
	state signingState
}

func signingFilePath(dir string) string   { return filepath.Join(dir, "signing-keys.json") }
func signingMasterPath(dir string) string { return filepath.Join(dir, "signing-master.key") }

func loadSigningMaster(dir string, create bool) ([]byte, error) {
	path := signingMasterPath(dir)
	if b, err := os.ReadFile(path); err == nil {
		if len(b) == 32 {
			return b, nil
		}
		return nil, fmt.Errorf("signing master key file is corrupt")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read signing master key: %w", err)
	}
	if !create {
		return nil, fmt.Errorf("signing master key file missing")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := atomicfile.Write(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("write signing master key: %w", err)
	}
	return key, nil
}

func newBundleKey(state *signingState) (string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	id := keyFingerprint(pub)
	if state.BundleKeys == nil {
		state.BundleKeys = map[string]string{}
	}
	if state.BundlePubs == nil {
		state.BundlePubs = map[string]string{}
	}
	state.BundleKeys[id] = base64.StdEncoding.EncodeToString(priv)
	state.BundlePubs[id] = base64.StdEncoding.EncodeToString(pub)
	return id, nil
}

// loadOrCreateSigningStore loads the encrypted signing state,
// generating bundle active+backup and the update key on first
// run. An empty dir (tests) yields an ephemeral in-memory store.
func loadOrCreateSigningStore(dir string) (*signingStore, error) {
	st := &signingStore{dir: dir}
	if dir != "" {
		if b, err := os.ReadFile(signingFilePath(dir)); err == nil {
			var f struct {
				Version    int    `json:"version"`
				Nonce      string `json:"nonce"`
				Ciphertext string `json:"ciphertext"`
			}
			if err := json.Unmarshal(b, &f); err != nil {
				return nil, fmt.Errorf("parse signing keys file: %w", err)
			}
			master, err := loadSigningMaster(dir, false)
			if err != nil {
				return nil, err
			}
			nonce, err := base64.StdEncoding.DecodeString(f.Nonce)
			if err != nil {
				return nil, fmt.Errorf("signing keys nonce: %w", err)
			}
			ct, err := base64.StdEncoding.DecodeString(f.Ciphertext)
			if err != nil {
				return nil, fmt.Errorf("signing keys ciphertext: %w", err)
			}
			gcm, err := linkGCM(master)
			if err != nil {
				return nil, err
			}
			plain, err := gcm.Open(nil, nonce, ct, []byte(signingAAD))
			if err != nil {
				return nil, fmt.Errorf("decrypt signing keys (master key changed?): %w", err)
			}
			if err := json.Unmarshal(plain, &st.state); err != nil {
				return nil, fmt.Errorf("parse signing state: %w", err)
			}
			if err := st.state.validate(); err != nil {
				return nil, err
			}
			return st, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read signing keys: %w", err)
		}
	}
	// First run: generate everything, then persist encrypted.
	st.state = signingState{Version: 1}
	active, err := newBundleKey(&st.state)
	if err != nil {
		return nil, err
	}
	if _, err := newBundleKey(&st.state); err != nil { // backup, pinned in nodes from day one
		return nil, err
	}
	st.state.BundleActive = active
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	st.state.UpdatePriv = base64.StdEncoding.EncodeToString(priv)
	st.state.UpdatePub = base64.StdEncoding.EncodeToString(pub)
	st.state.UpdateKeyID = keyFingerprint(pub)
	if err := st.saveLocked(); err != nil {
		return nil, err
	}
	return st, nil
}

func (s signingState) validate() error {
	if s.BundleActive == "" || s.BundleKeys[s.BundleActive] == "" {
		return fmt.Errorf("signing state: active bundle key missing")
	}
	if s.UpdatePub == "" || s.UpdateKeyID == "" {
		return fmt.Errorf("signing state: update public key missing")
	}
	for id, b64 := range s.BundleKeys {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) != ed25519.PrivateKeySize {
			return fmt.Errorf("signing state: bundle key %s corrupt", id)
		}
	}
	if s.UpdatePriv != "" {
		raw, err := base64.StdEncoding.DecodeString(s.UpdatePriv)
		if err != nil || len(raw) != ed25519.PrivateKeySize {
			return fmt.Errorf("signing state: update key corrupt")
		}
	}
	return nil
}

// saveLocked persists the state encrypted. Caller holds st.mu
// (or the store is not yet shared).
func (st *signingStore) saveLocked() error {
	if st.dir == "" {
		return nil
	}
	plain, err := json.Marshal(st.state)
	if err != nil {
		return err
	}
	master, err := loadSigningMaster(st.dir, true)
	if err != nil {
		return err
	}
	gcm, err := linkGCM(master)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	ct := gcm.Seal(nil, nonce, plain, []byte(signingAAD))
	data, err := json.MarshalIndent(map[string]any{
		"version":    1,
		"nonce":      base64.StdEncoding.EncodeToString(nonce),
		"ciphertext": base64.StdEncoding.EncodeToString(ct),
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(st.dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(signingFilePath(st.dir), data, 0o600)
}

func (s *Server) ensureSigning() (*signingStore, error) {
	s.signingOnce.Do(func() {
		s.signing, s.signingErr = loadOrCreateSigningStore(s.cfg.DataDir)
	})
	return s.signing, s.signingErr
}

// bundleSignedBytes is the exact byte string the bundle signature
// covers. It binds the ciphertext to this invite code and this
// node, and carries issued_at + a random bundle nonce so a
// captured bundle cannot be replayed outside its short window
// (the node enforces the window; see MuseMesh pairing.go).
func bundleSignedBytes(keyID string, issuedAt int64, bundleNonce, ephemeral, nonce, ciphertext, canon string, nodePub []byte) []byte {
	codeHash := sha256.Sum256([]byte(canon))
	parts := []string{
		bundleSignDomain,
		keyID,
		strconv.FormatInt(issuedAt, 10),
		bundleNonce,
		ephemeral,
		nonce,
		ciphertext,
		hex.EncodeToString(codeHash[:]),
		base64.StdEncoding.EncodeToString(nodePub),
	}
	return []byte(strings.Join(parts, "\n"))
}

// signBundle stamps a sealed bundle with the active bundle key.
func (st *signingStore) signBundle(b *sealedBundle, canon string, nodePub []byte) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	raw, err := base64.StdEncoding.DecodeString(st.state.BundleKeys[st.state.BundleActive])
	if err != nil {
		return fmt.Errorf("active bundle key corrupt: %w", err)
	}
	nonceRaw := make([]byte, 16)
	if _, err := rand.Read(nonceRaw); err != nil {
		return err
	}
	b.KeyID = st.state.BundleActive
	b.IssuedAt = time.Now().Unix()
	b.BundleNonce = base64.StdEncoding.EncodeToString(nonceRaw)
	msg := bundleSignedBytes(b.KeyID, b.IssuedAt, b.BundleNonce,
		b.EphemeralPubKey, b.Nonce, b.Ciphertext, canon, nodePub)
	b.Signature = base64.StdEncoding.EncodeToString(
		ed25519.Sign(ed25519.PrivateKey(raw), msg))
	return nil
}

// publicView is everything the local UI / node pinning may see:
// public keys and fingerprints only.
func (st *signingStore) publicView() map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()
	ids := make([]string, 0, len(st.state.BundlePubs))
	for id := range st.state.BundlePubs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	bundle := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		bundle = append(bundle, map[string]any{
			"key_id": id, "fingerprint": id,
			"public_key":      st.state.BundlePubs[id],
			"active":          id == st.state.BundleActive,
			"private_present": st.state.BundleKeys[id] != "",
		})
	}
	return map[string]any{
		"bundle_keys": bundle,
		"update_key": map[string]any{
			"key_id": st.state.UpdateKeyID, "fingerprint": st.state.UpdateKeyID,
			"public_key":      st.state.UpdatePub,
			"private_present": st.state.UpdatePriv != "",
		},
	}
}

// rotateBundleKey switches signing to the pre-pinned backup key
// and generates a fresh backup. The old active private key is
// kept (nodes may still pin it; deleting it is a separate,
// deliberate step) but no longer signs.
func (st *signingStore) rotateBundleKey() (string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var backup string
	for id := range st.state.BundleKeys {
		if id != st.state.BundleActive {
			backup = id
			break
		}
	}
	if backup == "" {
		return "", fmt.Errorf("no backup bundle key to rotate to")
	}
	prev := st.state
	st.state.BundleActive = backup
	if _, err := newBundleKey(&st.state); err != nil {
		st.state = prev
		return "", err
	}
	if err := st.saveLocked(); err != nil {
		st.state = prev
		return "", err
	}
	return backup, nil
}

// --- encrypted export / import (password-manager backup) ---

// keyExport is the portable encrypted backup format, shared with
// MuseMesh tools/sign-manifest.go (export/import subcommands) so
// an MB export can be restored offline and vice versa. The
// passphrase never travels with the file; plaintext key material
// exists only in memory during export/import.
type keyExport struct {
	Format     string `json:"format"`
	Which      string `json:"which"` // bundle | update
	KeyID      string `json:"key_id"`
	PublicKey  string `json:"public_key"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

func encryptKeyExport(which, keyID string, pub ed25519.PublicKey, priv ed25519.PrivateKey, passphrase string) (keyExport, error) {
	if len([]rune(passphrase)) < 12 {
		return keyExport{}, fmt.Errorf("passphrase too short: use at least 12 characters (it protects the signing key in your password manager)")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return keyExport{}, err
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, exportPBKDF2Iters, 32)
	if err != nil {
		return keyExport{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return keyExport{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return keyExport{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return keyExport{}, err
	}
	aad := []byte(keyExportFormat + "\n" + which + "\n" + keyID)
	ct := gcm.Seal(nil, nonce, priv, aad)
	return keyExport{
		Format: keyExportFormat, Which: which, KeyID: keyID,
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		KDF:        "pbkdf2-sha256",
		Iterations: exportPBKDF2Iters,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}, nil
}

func decryptKeyExport(exp keyExport, passphrase string) (ed25519.PrivateKey, error) {
	if exp.Format != keyExportFormat || exp.KDF != "pbkdf2-sha256" ||
		exp.Iterations < 100000 || exp.Iterations > 5000000 {
		return nil, fmt.Errorf("not a %s file (or unsupported kdf parameters)", keyExportFormat)
	}
	salt, err := base64.StdEncoding.DecodeString(exp.Salt)
	if err != nil || len(salt) < 16 {
		return nil, fmt.Errorf("export salt invalid")
	}
	nonce, err := base64.StdEncoding.DecodeString(exp.Nonce)
	if err != nil {
		return nil, fmt.Errorf("export nonce invalid")
	}
	ct, err := base64.StdEncoding.DecodeString(exp.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("export ciphertext invalid")
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, exp.Iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	aad := []byte(keyExportFormat + "\n" + exp.Which + "\n" + exp.KeyID)
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, fmt.Errorf("decrypt export failed (wrong passphrase or tampered file)")
	}
	if len(plain) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("export does not contain an ed25519 private key")
	}
	priv := ed25519.PrivateKey(plain)
	if keyFingerprint(priv.Public().(ed25519.PublicKey)) != exp.KeyID {
		return nil, fmt.Errorf("export key id does not match the contained key")
	}
	return priv, nil
}

func (st *signingStore) exportKey(which, passphrase string) (keyExport, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	switch which {
	case "bundle":
		id := st.state.BundleActive
		raw, err := base64.StdEncoding.DecodeString(st.state.BundleKeys[id])
		if err != nil {
			return keyExport{}, fmt.Errorf("active bundle key corrupt")
		}
		priv := ed25519.PrivateKey(raw)
		return encryptKeyExport(which, id, priv.Public().(ed25519.PublicKey), priv, passphrase)
	case "update":
		if st.state.UpdatePriv == "" {
			return keyExport{}, fmt.Errorf("update private key already removed from MuseBridge (restore from your encrypted backup to export again)")
		}
		raw, err := base64.StdEncoding.DecodeString(st.state.UpdatePriv)
		if err != nil {
			return keyExport{}, fmt.Errorf("update key corrupt")
		}
		priv := ed25519.PrivateKey(raw)
		return encryptKeyExport(which, st.state.UpdateKeyID, priv.Public().(ed25519.PublicKey), priv, passphrase)
	default:
		return keyExport{}, fmt.Errorf("which must be bundle or update")
	}
}

// importKey restores an exported key. A bundle import becomes the
// active signing key (recovery path); an update import restores
// the manifest-signing private key and must match the pinned
// public key unless no update key exists yet.
func (st *signingStore) importKey(exp keyExport, passphrase string) error {
	priv, err := decryptKeyExport(exp, passphrase)
	if err != nil {
		return err
	}
	pub := priv.Public().(ed25519.PublicKey)
	st.mu.Lock()
	defer st.mu.Unlock()
	prev := st.state
	// Deep-copy maps so a failed save cannot half-apply.
	prev.BundleKeys = copyStringMap(st.state.BundleKeys)
	prev.BundlePubs = copyStringMap(st.state.BundlePubs)
	switch exp.Which {
	case "bundle":
		if st.state.BundleKeys == nil {
			st.state.BundleKeys = map[string]string{}
		}
		if st.state.BundlePubs == nil {
			st.state.BundlePubs = map[string]string{}
		}
		st.state.BundleKeys[exp.KeyID] = base64.StdEncoding.EncodeToString(priv)
		st.state.BundlePubs[exp.KeyID] = base64.StdEncoding.EncodeToString(pub)
		st.state.BundleActive = exp.KeyID
	case "update":
		if st.state.UpdatePub != "" && st.state.UpdateKeyID != exp.KeyID {
			return fmt.Errorf("update key %s does not match the pinned update public key %s; refusing to swap the update trust root silently", exp.KeyID, st.state.UpdateKeyID)
		}
		st.state.UpdatePriv = base64.StdEncoding.EncodeToString(priv)
		st.state.UpdatePub = base64.StdEncoding.EncodeToString(pub)
		st.state.UpdateKeyID = exp.KeyID
	default:
		return fmt.Errorf("which must be bundle or update")
	}
	if err := st.saveLocked(); err != nil {
		st.state = prev
		return err
	}
	return nil
}

func copyStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (st *signingStore) removeUpdatePrivate() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev := st.state
	st.state.UpdatePriv = ""
	if err := st.saveLocked(); err != nil {
		st.state = prev
		return err
	}
	return nil
}

// signManifest signs a MuseMesh update manifest (v2 bytes) with
// the update key. Local-console only; once the private key is
// exported and removed this refuses, and signing moves offline
// to tools/sign-manifest.go.
func (st *signingStore) signManifest(version, url, shaHex string) (map[string]any, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.state.UpdatePriv == "" {
		return nil, fmt.Errorf("update private key is not in MuseBridge (exported/removed); sign offline with tools/sign-manifest.go")
	}
	raw, err := base64.StdEncoding.DecodeString(st.state.UpdatePriv)
	if err != nil {
		return nil, fmt.Errorf("update key corrupt")
	}
	issuedAt := time.Now().Unix()
	msg := []byte(strings.Join([]string{
		updateSignDomain, version, strings.ToLower(shaHex), url,
		st.state.UpdateKeyID, strconv.FormatInt(issuedAt, 10),
	}, "\n"))
	sig := ed25519.Sign(ed25519.PrivateKey(raw), msg)
	return map[string]any{
		"version": version, "url": url, "sha256": strings.ToLower(shaHex),
		"key_id": st.state.UpdateKeyID, "issued_at": issuedAt,
		"signature": base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// --- local console handlers (/local/, session+allowlist gated) ---

func (s *Server) localSigningKeysHandler(w http.ResponseWriter, r *http.Request) {
	st, err := s.ensureSigning()
	if err != nil {
		writeError(w, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, st.publicView())
	case http.MethodPost:
		var req struct {
			Action     string     `json:"action"` // rotate | export | import | remove-update-private | sign-manifest
			Which      string     `json:"which"`
			Passphrase string     `json:"passphrase"`
			Export     *keyExport `json:"export"`
			Version    string     `json:"version"`
			URL        string     `json:"url"`
			SHA256     string     `json:"sha256"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		switch req.Action {
		case "rotate":
			id, err := st.rotateBundleKey()
			if err != nil {
				writeAPIError(w, http.StatusConflict, err.Error())
				return
			}
			s.auditLog("local", audit.OpSigningKeys, "rotate bundle active="+id, "ok")
			writeJSON(w, http.StatusOK, st.publicView())
		case "export":
			exp, err := st.exportKey(req.Which, req.Passphrase)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, err.Error())
				return
			}
			s.auditLog("local", audit.OpSigningKeys, "export "+req.Which+" key_id="+exp.KeyID, "ok")
			w.Header().Set("Content-Disposition",
				"attachment; filename=musemesh-"+req.Which+"-key-"+exp.KeyID+".json")
			writeJSON(w, http.StatusOK, exp)
		case "import":
			if req.Export == nil {
				writeAPIError(w, http.StatusBadRequest, "export file content required")
				return
			}
			if err := st.importKey(*req.Export, req.Passphrase); err != nil {
				writeAPIError(w, http.StatusBadRequest, err.Error())
				return
			}
			s.auditLog("local", audit.OpSigningKeys, "import "+req.Export.Which+" key_id="+req.Export.KeyID, "ok")
			writeJSON(w, http.StatusOK, st.publicView())
		case "remove-update-private":
			if err := st.removeUpdatePrivate(); err != nil {
				writeError(w, err)
				return
			}
			s.auditLog("local", audit.OpSigningKeys, "remove update private", "ok")
			writeJSON(w, http.StatusOK, st.publicView())
		case "sign-manifest":
			if req.Version == "" || req.URL == "" || len(req.SHA256) != 64 {
				writeAPIError(w, http.StatusBadRequest, "version, url and 64-char sha256 required")
				return
			}
			m, err := st.signManifest(req.Version, req.URL, req.SHA256)
			if err != nil {
				writeAPIError(w, http.StatusConflict, err.Error())
				return
			}
			s.auditLog("local", audit.OpSigningKeys, "sign manifest "+req.Version, "ok")
			writeJSON(w, http.StatusOK, m)
		default:
			writeAPIError(w, http.StatusBadRequest, "unknown action")
		}
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
