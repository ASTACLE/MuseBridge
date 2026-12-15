package gateway

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// tokens_local.go: the LOCAL token-management routes (design doc
// section 1.5). These live under /local/v1/, never under /api/v1/:
// a Muse calling /api/v1/ gets 404 for any token-management path, and
// token creation, rotation, disabling and revocation only happen
// through this local UI on loopback. Responses never contain a hash;
// the plaintext appears only in the single create/rotate response that
// minted it.

// tokenRequest is the POST /local/v1/tokens body.
type tokenRequest struct {
	Name string `json:"name"`
	// Role: "" / "worker" (default) or "reviewer" (cloud
	// independent-review process; scopes/roots forced empty).
	Role   string   `json:"role"`
	Search bool     `json:"search"`
	Read   bool     `json:"read"`
	Write  bool     `json:"write"`
	Exec   bool     `json:"exec"`
	Roots  []string `json:"roots"`
	// NetworkEnabled: per-account networking switch (Osaka gateway
	// may auto-issue a Link config). Default off.
	NetworkEnabled bool `json:"network_enabled"`
}

// tokenResponse is one token as the local UI sees it, plus the
// plaintext exactly when it was just minted (create/rotate only).
type tokenResponse struct {
	token.Public
	Plaintext string `json:"plaintext,omitempty"`
	Pairing   string `json:"pairing,omitempty"`
}

func (s *Server) tokensListHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	list, err := s.tokens.List()
	if err != nil {
		writeError(w, err)
		return
	}
	if list == nil {
		list = []token.Public{}
	}
	last := map[string]any{}
	for _, rep := range s.act.Snapshot(50).Reports {
		if _, seen := last[rep.TokenID]; !seen {
			last[rep.TokenID] = rep.At
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list, "last_report": last})
}

func (s *Server) tokensCreateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Role == token.RoleReviewer {
		// The reviewer identity is minted ONLY by the Settings
		// one-click provision, which delivers the plaintext to
		// the chosen node as reviewer-token.txt and never puts
		// it in an HTTP response. Minting one here would return
		// the plaintext to the caller and could leave a second
		// live reviewer — refuse, mint nothing.
		writeAPIError(w, http.StatusConflict, "审查者身份只能在设置页一键启用/轮换并下发到节点，本地 tokens 接口不创建审查者、也不回明文")
		return
	}
	if req.Role != "" && req.Role != token.RoleWorker {
		writeAPIError(w, http.StatusBadRequest, "role 只能是 worker 或 reviewer")
		return
	}
	roots := s.resolveTokenRoots(req.Roots)
	scopes := token.Scopes{
		Search: req.Search, Read: req.Read, Write: req.Write, Exec: req.Exec,
	}
	if err := token.ValidateCreate(req.Name, scopes, roots); err != nil {
		writeError(w, err)
		return
	}
	if err := s.validateTokenRoots(r.Context(), roots); err != nil {
		writeError(w, err)
		return
	}
	tok, plaintext, err := s.tokens.Create(req.Name, scopes, roots)
	if err != nil {
		writeError(w, err)
		return
	}
	if req.NetworkEnabled {
		_ = s.tokens.SetNetworkEnabled(tok.ID, true)
		tok.NetworkEnabled = true
	}
	writeJSON(w, http.StatusCreated, tokenResponse{Public: tok.Public(), Plaintext: plaintext, Pairing: s.pairingFor(plaintext)})
}

func (s *Server) tokensRotateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if cur, err := s.tokens.Get(r.PathValue("id")); err == nil && cur.EffectiveRole() == token.RoleReviewer {
		// Same rule as create: reviewer rotation goes through
		// Settings provision (delivered as reviewer-token.txt);
		// this endpoint must not rotate it and hand back the
		// plaintext. Nothing is rotated, the live credential
		// keeps working.
		writeAPIError(w, http.StatusConflict, "审查者令牌只能在设置页一键轮换并下发到节点，本地 tokens 接口不轮换审查者、也不回明文")
		return
	}
	tok, plaintext, err := s.tokens.Rotate(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, token.ErrTokenNotFound) {
			writeAPIError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{Public: tok.Public(), Plaintext: plaintext, Pairing: s.pairingFor(plaintext)})
}

func (s *Server) tokensDisableHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.tokensSetStatusHandler(w, r, token.StatusDisabled)
}

func (s *Server) tokensEnableHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.tokensSetStatusHandler(w, r, token.StatusActive)
}

func (s *Server) tokensSetStatusHandler(w http.ResponseWriter, r *http.Request, status string) {
	tok, err := s.tokens.SetStatus(r.PathValue("id"), status)
	if err != nil {
		if errors.Is(err, token.ErrTokenNotFound) {
			writeAPIError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, err)
		return
	}
	if status == token.StatusDisabled {
		s.meshRevokeNode(tok.ID) // queued mesh work dies with the disable
		s.auditLog(tok.ID, audit.OpTokenDisable, "token "+tok.ID+" disabled via local UI", "disabled")
	} else {
		s.auditLog(tok.ID, audit.OpTokenEnable, "token "+tok.ID+" enabled via local UI", "active")
	}
	writeJSON(w, http.StatusOK, tokenResponse{Public: tok.Public()})
}

// tokensRevokeHandler serves both remove routes: the Accounts page
// posts to /local/v1/accounts/{id}/remove (action-style POST, like
// disable/enable), while /local/v1/tokens/{id}/revoke keeps its
// original DELETE. Accepting only DELETE made every UI removal fail
// with 405. Both stay behind the same local-route guard; any other
// method is still refused.
func (s *Server) tokensRevokeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if err := s.tokens.Revoke(id); err != nil {
		if errors.Is(err, token.ErrTokenNotFound) {
			writeAPIError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, err)
		return
	}
	s.meshRevokeNode(id)
	s.auditLog(id, audit.OpTokenRevoke, "token "+id+" revoked via local UI", "revoked")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// validateTokenRoots checks every requested root against what 1MCP can
// actually serve (design doc section 3.7: a root outside the 1MCP
// allowed directories is refused at creation time, not at first use).
// An unreachable 1MCP means creation fails with 502 rather than
// minting a token that cannot work.
func (s *Server) validateTokenRoots(ctx context.Context, roots []string) error {
	allowed, err := files.AllowedDirs(ctx, s.mcp)
	if err != nil {
		return err
	}
	for _, root := range roots {
		if !files.RootAllowed(root, allowed) {
			return &tokenRootError{root: root}
		}
	}
	return nil
}

// tokenRootError is a 400: the requested root is outside the 1MCP
// allowed directories.
type tokenRootError struct{ root string }

func (e *tokenRootError) Error() string {
	return "工作区「" + e.root + "」不在工作区里，检查一下名字填对没有"
}

// resolveTokenRoots turns UI input into absolute roots: empty means
// the whole workspace; a relative entry (the UI example is just a
// folder name like "MuseBridge-v03") is joined onto the workspace;
// absolute paths pass through. Escapes via ".." are left for
// validateTokenRoots to refuse in Chinese.
func (s *Server) resolveTokenRoots(in []string) []string {
	base, _ := s.roots.Dir("muse")
	out := []string{}
	for _, r := range in {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if filepath.IsAbs(r) || (len(r) >= 2 && r[1] == ':') || strings.HasPrefix(r, `\\`) {
			out = append(out, filepath.Clean(r))
		} else if base != "" {
			out = append(out, filepath.Join(base, filepath.FromSlash(r)))
		} else {
			out = append(out, r)
		}
	}
	if len(out) == 0 && base != "" {
		out = []string{base}
	}
	return out
}
