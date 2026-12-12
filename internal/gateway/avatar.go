package gateway

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// validAvatar accepts a small image data URL or an https URL.
// Anything else is dropped (card falls back to a name color block).
func validAvatar(a string) string {
	a = strings.TrimSpace(a)
	if strings.HasPrefix(a, "https://") && len(a) < 2048 {
		return a
	}
	for _, prefix := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,", "data:image/gif;base64,"} {
		if strings.HasPrefix(a, prefix) {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(a, prefix))
			if err == nil && len(raw) > 0 && len(raw) <= 512*1024 {
				return a
			}
			return ""
		}
	}
	return ""
}

// saveAvatar persists a data-URL avatar next to the token store and
// returns the filename; https URLs are stored as-is.
func (s *Server) saveAvatar(accountID, avatar string) string {
	if avatar == "" || strings.HasPrefix(avatar, "https://") {
		return avatar
	}
	comma := strings.Index(avatar, ",")
	if comma < 0 {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(avatar[comma+1:])
	if err != nil || len(raw) == 0 {
		return ""
	}
	ext := ".png"
	switch {
	case bytes.HasPrefix(raw, []byte{0xFF, 0xD8}):
		ext = ".jpg"
	case bytes.HasPrefix(raw, []byte("GIF")):
		ext = ".gif"
	case len(raw) > 12 && string(raw[8:12]) == "WEBP":
		ext = ".webp"
	}
	dir := filepath.Join(filepath.Dir(s.tokens.Path()), "avatars")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	name := accountID + ext
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		return ""
	}
	return name
}

// accountAvatarHandler serves a locally stored account avatar.
func (s *Server) accountAvatarHandler(w http.ResponseWriter, r *http.Request) {
	list, err := s.tokens.List()
	if err != nil {
		writeError(w, err)
		return
	}
	for _, a := range list {
		if a.ID == r.PathValue("id") && a.Avatar != "" && !strings.HasPrefix(a.Avatar, "https://") {
			path := filepath.Join(filepath.Dir(s.tokens.Path()), "avatars", filepath.Base(a.Avatar))
			http.ServeFile(w, r, path)
			return
		}
	}
	http.NotFound(w, r)
}
