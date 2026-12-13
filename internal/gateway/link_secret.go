package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Link (EasyTier) network config MuseBridge hands to a newly
// approved MuseMesh node inside the sealed pairing bundle. The
// network name and peer list are ordinary settings; the network
// secret is not: it is only ever written through the local
// interface, stored AES-256-GCM-encrypted under a machine-local
// key file (0600, same data directory posture as the session
// token), and no interface ever reads it back — the UI only learns
// whether it is set. There is no pre-existing at-rest encryption
// for secrets here (tokens store hashes only), so this is the
// first; the key file next to the ciphertext means this protects
// against casual file browsing / backup leakage of one file, not
// against an attacker who already owns the data directory.

const (
	defaultLinkNetworkName = "Link"
	defaultLinkPeer        = "tcp://129.225.147.78:443"
	linkSecretAAD          = "musemesh-link-secret-v1"
)

type linkConfig struct {
	NetworkName string
	Peers       []string
	Secret      string // plaintext, memory only
}

type linkConfigFile struct {
	Version     int      `json:"version"`
	NetworkName string   `json:"network_name,omitempty"`
	Peers       []string `json:"peers,omitempty"`
	Nonce       string   `json:"nonce,omitempty"`      // base64 std
	Ciphertext  string   `json:"ciphertext,omitempty"` // base64 std, AES-256-GCM
}

var linkConfigMu sync.Mutex

func linkConfigPath(dir string) string { return filepath.Join(dir, "link-config.json") }
func linkKeyPath(dir string) string    { return filepath.Join(dir, "link-secret.key") }

// loadLinkConfig reads the Link config, decrypting the secret.
// A missing file means defaults with no secret set.
func loadLinkConfig(dir string) (linkConfig, error) {
	cfg := linkConfig{NetworkName: defaultLinkNetworkName, Peers: []string{defaultLinkPeer}}
	if dir == "" {
		return cfg, nil
	}
	linkConfigMu.Lock()
	defer linkConfigMu.Unlock()
	return loadLinkConfigLocked(dir, cfg)
}

func loadLinkConfigLocked(dir string, cfg linkConfig) (linkConfig, error) {
	b, err := os.ReadFile(linkConfigPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read link config: %w", err)
	}
	var f linkConfigFile
	if err := json.Unmarshal(b, &f); err != nil {
		return cfg, fmt.Errorf("parse link config: %w", err)
	}
	if strings.TrimSpace(f.NetworkName) != "" {
		cfg.NetworkName = f.NetworkName
	}
	if len(f.Peers) > 0 {
		cfg.Peers = f.Peers
	}
	if f.Ciphertext == "" {
		return cfg, nil
	}
	key, err := loadLinkKey(dir, false)
	if err != nil {
		return cfg, err
	}
	nonce, err := base64.StdEncoding.DecodeString(f.Nonce)
	if err != nil {
		return cfg, fmt.Errorf("link secret nonce: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(f.Ciphertext)
	if err != nil {
		return cfg, fmt.Errorf("link secret ciphertext: %w", err)
	}
	gcm, err := linkGCM(key)
	if err != nil {
		return cfg, err
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte(linkSecretAAD))
	if err != nil {
		return cfg, fmt.Errorf("decrypt link secret (key file changed?): %w", err)
	}
	cfg.Secret = string(plain)
	return cfg, nil
}

func linkGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// loadLinkKey reads the machine-local encryption key, creating it
// (32 random bytes, 0600) when create is set.
func loadLinkKey(dir string, create bool) ([]byte, error) {
	path := linkKeyPath(dir)
	if b, err := os.ReadFile(path); err == nil {
		if len(b) == 32 {
			return b, nil
		}
		return nil, fmt.Errorf("link secret key file is corrupt")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read link secret key: %w", err)
	}
	if !create {
		return nil, fmt.Errorf("link secret key file missing")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := atomicfile.Write(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("write link secret key: %w", err)
	}
	return key, nil
}

// saveLinkConfig persists cfg, encrypting the secret. An empty
// secret clears the stored ciphertext.
func saveLinkConfig(dir string, cfg linkConfig) error {
	if dir == "" {
		return fmt.Errorf("no data directory for link config")
	}
	linkConfigMu.Lock()
	defer linkConfigMu.Unlock()
	f := linkConfigFile{Version: 1, NetworkName: cfg.NetworkName, Peers: cfg.Peers}
	if cfg.Secret != "" {
		key, err := loadLinkKey(dir, true)
		if err != nil {
			return err
		}
		gcm, err := linkGCM(key)
		if err != nil {
			return err
		}
		nonce := make([]byte, gcm.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		ct := gcm.Seal(nil, nonce, []byte(cfg.Secret), []byte(linkSecretAAD))
		f.Nonce = base64.StdEncoding.EncodeToString(nonce)
		f.Ciphertext = base64.StdEncoding.EncodeToString(ct)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(linkConfigPath(dir), data, 0o600)
}

// saveLinkSecret replaces only the secret, keeping name/peers.
func saveLinkSecret(dir, secret string) error {
	cfg, err := loadLinkConfig(dir)
	if err != nil {
		// A corrupt existing file must not block re-setting the
		// secret; start from defaults and overwrite.
		cfg = linkConfig{NetworkName: defaultLinkNetworkName, Peers: []string{defaultLinkPeer}}
	}
	cfg.Secret = secret
	return saveLinkConfig(dir, cfg)
}

// linkSecretSet reports whether a Link secret is stored and
// decryptable, without exposing it.
func (s *Server) linkSecretSet() bool {
	cfg, err := loadLinkConfig(s.cfg.DataDir)
	return err == nil && cfg.Secret != ""
}

// localLinkSecretHandler answers GET/POST /local/v1/settings/link-secret.
// GET returns only whether the secret is set plus the non-secret
// network name/peers. POST writes (empty string clears); the
// plaintext is never echoed in any response.
func (s *Server) localLinkSecretHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := loadLinkConfig(s.cfg.DataDir)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"link_secret_set":   cfg.Secret != "",
			"link_network_name": cfg.NetworkName,
			"link_peers":        cfg.Peers,
		})
	case http.MethodPost:
		var req struct {
			LinkSecret      *string   `json:"link_secret"`
			LinkNetworkName *string   `json:"link_network_name"`
			LinkPeers       *[]string `json:"link_peers"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		cfg, err := loadLinkConfig(s.cfg.DataDir)
		if err != nil {
			cfg = linkConfig{NetworkName: defaultLinkNetworkName, Peers: []string{defaultLinkPeer}}
		}
		if req.LinkSecret != nil {
			if len(*req.LinkSecret) > 256 {
				writeAPIError(w, http.StatusBadRequest, "Link 密码太长了")
				return
			}
			cfg.Secret = *req.LinkSecret
		}
		if req.LinkNetworkName != nil {
			name := strings.TrimSpace(*req.LinkNetworkName)
			if name == "" || len([]rune(name)) > 64 {
				writeAPIError(w, http.StatusBadRequest, "组网名字不能为空（最多 64 字）")
				return
			}
			cfg.NetworkName = name
		}
		if req.LinkPeers != nil {
			peers := make([]string, 0, len(*req.LinkPeers))
			for _, p := range *req.LinkPeers {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				if len(p) > 256 || (!strings.HasPrefix(p, "tcp://") && !strings.HasPrefix(p, "udp://")) {
					writeAPIError(w, http.StatusBadRequest, "初始节点要填 tcp:// 或 udp:// 开头的地址")
					return
				}
				peers = append(peers, p)
			}
			if len(peers) == 0 || len(peers) > 16 {
				writeAPIError(w, http.StatusBadRequest, "初始节点至少填一个（最多 16 个）")
				return
			}
			cfg.Peers = peers
		}
		if err := saveLinkConfig(s.cfg.DataDir, cfg); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "link_secret_set": cfg.Secret != "",
			"link_network_name": cfg.NetworkName, "link_peers": cfg.Peers,
		})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
