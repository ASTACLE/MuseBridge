package gateway

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/ASTACLE/MuseBridge/internal/selfupdate"
)

// localSelfUpdateVerifyHandler verifies a staged release dir's
// update-manifest.json: file hashes always, ed25519 signature
// against the update public key when the manifest is signed.
// Local-console only (session+allowlist gated by the router).
func (s *Server) localSelfUpdateVerifyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Dir string `json:"dir"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	data, err := os.ReadFile(filepath.Join(req.Dir, "update-manifest.json"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "read manifest: "+err.Error())
		return
	}
	var m selfupdate.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		writeAPIError(w, http.StatusBadRequest, "parse manifest: "+err.Error())
		return
	}
	var pub ed25519.PublicKey
	if m.Signature != "" {
		st, err := s.ensureSigning()
		if err != nil {
			writeError(w, err)
			return
		}
		raw, err := base64.StdEncoding.DecodeString(st.state.UpdatePub)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			writeAPIError(w, http.StatusInternalServerError, "update public key corrupt")
			return
		}
		pub = ed25519.PublicKey(raw)
	}
	if err := m.Verify(pub, req.Dir); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "version": m.Version, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": m.Version, "signed": m.Signature != ""})
}
