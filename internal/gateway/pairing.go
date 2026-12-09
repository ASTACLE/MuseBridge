package gateway

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/onboard"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Pairing onboarding: local UI mints a short-lived code, the user
// pastes one sentence to Muse, Muse exchanges the code here and
// waits; the user approves locally; only then is a long-term token
// minted and returned machine-to-machine. The long-term secret
// never passes through the user's hands or the chat.

type pairRequest struct {
	ID        string
	CodeHash  string
	Name      string
	Scopes    token.Scopes
	Roots     []string
	ExpiresAt time.Time
	State     string // waiting_muse / waiting_approval / approved / rejected / done
	// PeersBefore snapshots tailnet devices when the wizard started,
	// so a newly joined device can be shown as step-1 progress.
	PeersBefore map[string]bool
	// Self-reported identity from the knock: Muse sends its own
	// name, avatar and device; the approval card shows them.
	ReportedName string
	Avatar       string // data URL or https URL, validated
	Device       string
	decided      chan bool
}

type pairStore struct {
	mu       sync.Mutex
	byID     map[string]*pairRequest
	attempts map[string][]time.Time // exchange attempts per client IP
}

func newPairStore() *pairStore {
	return &pairStore{byID: map[string]*pairRequest{}, attempts: map[string][]time.Time{}}
}

// exchangeAllowed rate-limits code guessing: at most 20 exchange
// attempts per client IP per minute.
func (s *Server) exchangeAllowed(ip string) bool {
	now := time.Now()
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	kept := s.pair.attempts[ip][:0]
	for _, t := range s.pair.attempts[ip] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 20 {
		s.pair.attempts[ip] = kept
		return false
	}
	s.pair.attempts[ip] = append(kept, now)
	return true
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return hex.EncodeToString(h[:])
}

func (s *Server) gatewayURL() string {
	ts := onboard.CheckTailscale()
	return onboard.GatewayURL(ts.DNSName)
}

func (s *Server) localPairingCreateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	s.createPairing(w, r, req)
}

func (s *Server) createPairing(w http.ResponseWriter, r *http.Request, req tokenRequest) {
	roots := s.resolveTokenRoots(req.Roots)
	scopes := token.Scopes{Search: req.Search, Read: req.Read, Write: req.Write, Exec: req.Exec}
	if err := token.ValidateCreate(req.Name, scopes, roots); err != nil {
		writeError(w, err)
		return
	}
	if err := s.validateTokenRoots(r.Context(), roots); err != nil {
		writeError(w, err)
		return
	}
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		writeError(w, err)
		return
	}
	code := strings.ToUpper(hex.EncodeToString(b[:])) // 8 hex chars
	id := "pair_" + strings.ToLower(hex.EncodeToString(b[:2])) + fmt.Sprint(time.Now().Unix()%100000)
	peersBefore := map[string]bool{}
	for _, p := range cachedPeers() {
		peersBefore[p.Name] = true
	}
	pr := &pairRequest{
		ID: id, CodeHash: hashCode(code), Name: req.Name, Scopes: scopes,
		Roots: roots, ExpiresAt: time.Now().Add(10 * time.Minute),
		State: "waiting_muse", PeersBefore: peersBefore, decided: make(chan bool, 1),
	}
	s.pair.mu.Lock()
	for k, old := range s.pair.byID {
		if time.Now().After(old.ExpiresAt) {
			delete(s.pair.byID, k)
		}
	}
	s.pair.byID[id] = pr
	s.pair.mu.Unlock()
	gw := s.gatewayURL()
	copyText := onboardSentence(s.act.Settings().RepoURL, gw, code)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "name": req.Name, "expires_at": pr.ExpiresAt, "copy_text": copyText,
	})
}

func (s *Server) localPairingListHandler(w http.ResponseWriter, r *http.Request) {
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	out := []map[string]any{}
	for _, pr := range s.pair.byID {
		if time.Now().After(pr.ExpiresAt) && pr.State != "done" {
			continue
		}
		out = append(out, map[string]any{
			"id": pr.ID, "name": pr.Name, "state": pr.State,
			"expires_at": pr.ExpiresAt,
			"scopes":     pr.Scopes, "roots": pr.Roots,
		})
	}
	workspace, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{"pairings": out, "workspace": workspace})
}

func (s *Server) localPairingDecideHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	approve := strings.HasSuffix(r.URL.Path, "/approve")
	var decideReq *tokenRequest
	if approve && r.ContentLength > 0 {
		var body tokenRequest
		if decodeJSON(w, r, &body) {
			decideReq = &body
		} else {
			return
		}
	}
	if decideReq != nil {
		scopes := token.Scopes{Search: decideReq.Search, Read: decideReq.Read, Write: decideReq.Write, Exec: decideReq.Exec}
		roots := s.resolveTokenRoots(decideReq.Roots)
		if err := token.ValidateCreate("账号", scopes, roots); err != nil {
			writeError(w, err)
			return
		}
		if err := s.validateTokenRoots(r.Context(), roots); err != nil {
			writeError(w, err)
			return
		}
	}
	s.pair.mu.Lock()
	pr := s.pair.byID[r.PathValue("id")]
	// Only a request Muse is actively waiting on can be decided;
	// pre-approving a code nobody has presented yet is refused.
	decidable := pr != nil && pr.State == "waiting_approval" && time.Now().Before(pr.ExpiresAt)
	if decidable {
		pr.State = "decided"
		if decideReq != nil {
			pr.Scopes = token.Scopes{Search: decideReq.Search, Read: decideReq.Read, Write: decideReq.Write, Exec: decideReq.Exec}
			pr.Roots = s.resolveTokenRoots(decideReq.Roots)
		}
	}
	s.pair.mu.Unlock()
	if pr == nil {
		http.Error(w, "这个接入请求不存在或已过期，重新添加一次", http.StatusNotFound)
		return
	}
	if !decidable {
		http.Error(w, "它还没敲门，不能提前批准；等它请求接入后再点允许", http.StatusConflict)
		return
	}
	select {
	case pr.decided <- approve:
	default:
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// pairingExchangeHandler is called by Muse with the short code.
// It blocks until the user approves/rejects locally (or timeout).
func (s *Server) pairingExchangeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Code   string `json:"code"`
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
		Device string `json:"device"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	if !s.exchangeAllowed(ip) {
		http.Error(w, "尝试太频繁了，等一分钟再试", http.StatusTooManyRequests)
		return
	}
	h := hashCode(req.Code)
	s.pair.mu.Lock()
	var pr *pairRequest
	for _, cand := range s.pair.byID {
		if cand.CodeHash == h && time.Now().Before(cand.ExpiresAt) && cand.State == "waiting_muse" {
			pr = cand
			pr.State = "waiting_approval"
			if n := strings.TrimSpace(req.Name); n != "" && len([]rune(n)) <= 40 {
				pr.ReportedName = n
			}
			pr.Avatar = validAvatar(req.Avatar)
			if d := strings.TrimSpace(req.Device); len([]rune(d)) <= 60 {
				pr.Device = d
			}
			break
		}
	}
	s.pair.mu.Unlock()
	if pr == nil {
		http.Error(w, "接入内容不对或已过期，让用户在 MuseBridge 重新添加账号", http.StatusForbidden)
		return
	}
	select {
	case ok := <-pr.decided:
		if !ok {
			pr.State = "rejected"
			http.Error(w, "用户在 MuseBridge 里拒绝了这次接入", http.StatusForbidden)
			return
		}
	case <-time.After(110 * time.Second):
		pr.State = "waiting_muse"
		http.Error(w, "还在等用户在 MuseBridge 点允许，稍后用同一配对码重试", http.StatusRequestTimeout)
		return
	case <-r.Context().Done():
		pr.State = "waiting_muse"
		return
	}
	accountName := pr.Name
	if pr.ReportedName != "" {
		accountName = pr.ReportedName
	}
	tok, plaintext, err := s.tokens.Create(accountName, pr.Scopes, pr.Roots)
	if err != nil {
		writeError(w, err)
		return
	}
	if saved := s.saveAvatar(tok.ID, pr.Avatar); saved != "" {
		_ = s.tokens.SetAvatar(tok.ID, saved)
	}
	pr.State = "done"
	gw := s.gatewayURL()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "token_id": tok.ID, "gateway": gw,
		"install_text": onboard.GenerateText(gw, plaintext, accountName),
	})
}


// onboardSentence is the one sentence the user pastes to a new Muse.
// With a published repo it just points at ONBOARDING.md; until then
// it carries short human steps. Either way: no technical details,
// no secrets beyond the short one-time invite code.
func onboardSentence(repoURL, gateway, code string) string {
	if repoURL != "" {
		return fmt.Sprintf("读这个仓库的 ONBOARDING.md，照着把你接入我电脑上的 MuseBridge：%s 邀请码 %s，MuseBridge 地址 %s。", repoURL, code, gateway)
	}
	return fmt.Sprintf("把你接入我电脑上的 MuseBridge，照三步做：第一步，用你自带的 Tailscale 连接器加入我的尾网，授权链接或批准卡发给我点，入网后确认能看到我的电脑。第二步，到 MuseBridge（地址 %s）敲门，邀请码 %s，同时报上你的名字和头像图片，它会等我在 MuseBridge 里点允许，超时就重试一次。第三步，批准后按返回的说明自己装好连接器并验证，成功后告诉我「MuseBridge 已接通」。", gateway, code)
}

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
