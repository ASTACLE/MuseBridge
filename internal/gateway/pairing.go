package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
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
	ID       string
	CodeHash string
	// Code is the one-time invite code, memory only, so the local
	// UI can re-copy the invite sentence while it is still valid.
	// Cleared the moment the invite ends (approved/rejected/
	// cancelled/expired); never written to disk or logs.
	Code   string
	Name   string
	Scopes token.Scopes
	Roots  []string
	// NetworkEnabled is the per-account networking switch chosen at
	// approval time: may the Osaka gateway auto-issue this Muse a
	// Link (EasyTier) config. Default off; while the gateway is not
	// online yet it only records the choice.
	NetworkEnabled bool
	ExpiresAt      time.Time
	State          string    // waiting_muse / waiting_approval / decided / done / rejected / cancelled / expired
	EndedAt        time.Time // when a terminal state was reached (row retention)
	// PeersBefore snapshots tailnet devices when the invite started,
	// so a newly joined device can be shown as step-1 progress.
	PeersBefore map[string]bool
	// Self-reported identity from the knock: Muse sends its own
	// name, avatar and device; the approval card shows them.
	ReportedName string
	Avatar       string // data URL or https URL, validated
	Device       string
	// AccessKey is the minted account credential, memory only,
	// shown to the user once via the account row copy button so
	// they can paste it into Muse's official connector card.
	// Never returned to Muse, never logged, cleared after copy.
	AccessKey string
	AccountID string
	decided   chan bool
}

type pairStore struct {
	mu       sync.Mutex
	byID     map[string]*pairRequest
	attempts map[string][]time.Time // exchange attempts per client IP
}

func newPairStore() *pairStore {
	return &pairStore{byID: map[string]*pairRequest{}, attempts: map[string][]time.Time{}}
}

// stage is the UI-facing state of one invite row. Exactly one row
// per invite: waiting -> needs approval -> joining -> (account row),
// or a terminal rejected/cancelled/expired row the user can retry.
func (pr *pairRequest) stage() string {
	switch pr.State {
	case "waiting_muse":
		return "waiting_join"
	case "waiting_approval":
		return "waiting_approval"
	case "decided":
		return "joining"
	default:
		return pr.State // rejected / cancelled / expired / done
	}
}

func (pr *pairRequest) terminal() bool {
	switch pr.State {
	case "done", "rejected", "cancelled", "expired":
		return true
	}
	return false
}

// sweepLocked expires overdue invites (clearing the code) and drops
// terminal rows after a retention window so the list stays short.
// Caller holds pair.mu.
func (s *pairStore) sweepLocked(now time.Time) {
	for id, pr := range s.byID {
		if !pr.terminal() && pr.State != "decided" && now.After(pr.ExpiresAt) {
			pr.State = "expired"
			pr.Code = ""
			pr.EndedAt = pr.ExpiresAt
		}
		if pr.terminal() && !pr.EndedAt.IsZero() && now.Sub(pr.EndedAt) > 30*time.Minute {
			if pr.AccessKey != "" && now.Sub(pr.EndedAt) < 24*time.Hour {
				continue // keep until the user copies the access key
			}
			pr.AccessKey = ""
			delete(s.byID, id)
		}
	}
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

// defaultEasyTierGateway is the PC's Link address. It is only a
// fallback for the invite sentence when neither the EasyTier
// listener nor the tailnet backup is configured, so the sentence
// never carries a broken address like https://:9444.
const defaultEasyTierGateway = "http://10.0.0.1:18080"

// gatewayURL is the address a new Muse knocks on: the EasyTier
// main channel (Link) first, the Tailscale Serve backup only when
// no EasyTier listener is configured. The PC's tailnet is
// disconnected, so the old tailnet-first address knocked on a
// dead door.
func (s *Server) gatewayURL() string {
	if s.cfg.ExtraAddr != "" {
		return "http://" + s.cfg.ExtraAddr
	}
	if ts := onboard.CheckTailscale(); ts.DNSName != "" {
		return onboard.GatewayURL(ts.DNSName)
	}
	return defaultEasyTierGateway
}

func (s *Server) localPairingCreateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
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
		ID: id, CodeHash: hashCode(code), Code: code, Name: req.Name, Scopes: scopes,
		Roots: roots, NetworkEnabled: req.NetworkEnabled,
		ExpiresAt: time.Now().Add(30 * time.Minute),
		State:     "waiting_muse", PeersBefore: peersBefore, decided: make(chan bool, 1),
	}
	s.pair.mu.Lock()
	s.pair.sweepLocked(time.Now())
	s.pair.byID[id] = pr
	s.pair.mu.Unlock()
	gw := s.gatewayURL()
	st := s.act.Settings()
	copyText := onboardSentence(st.RepoURL, gw, st.OsakaGatewayURL, code)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "name": req.Name, "expires_at": pr.ExpiresAt, "copy_text": copyText,
	})
}

func (s *Server) localPairingListHandler(w http.ResponseWriter, r *http.Request) {
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	s.pair.sweepLocked(time.Now())
	out := []map[string]any{}
	for _, pr := range s.pair.byID {
		if pr.State == "done" {
			continue
		}
		out = append(out, map[string]any{
			"id": pr.ID, "name": pr.Name, "state": pr.State, "stage": pr.stage(),
			"expires_at": pr.ExpiresAt,
			"scopes":     pr.Scopes, "roots": pr.Roots,
		})
	}
	workspace, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{"pairings": out, "workspace": workspace})
}

func (s *Server) localPairingDecideHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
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
	if decidable && !approve {
		pr.State = "rejected"
		pr.Code = ""
		pr.EndedAt = time.Now()
	} else if decidable {
		pr.State = "decided"
		if decideReq != nil {
			pr.Scopes = token.Scopes{Search: decideReq.Search, Read: decideReq.Read, Write: decideReq.Write, Exec: decideReq.Exec}
			pr.Roots = s.resolveTokenRoots(decideReq.Roots)
			pr.NetworkEnabled = decideReq.NetworkEnabled
		}
	}
	s.pair.mu.Unlock()
	if pr == nil {
		writeAPIError(w, http.StatusNotFound, "这个接入请求不存在或已过期，重新添加一次")
		return
	}
	if !decidable {
		writeAPIError(w, http.StatusConflict, "它还没敲门，不能提前批准；等它请求接入后再点允许")
		return
	}
	select {
	case pr.decided <- approve:
	default:
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localPairingCancelHandler cancels a still-waiting invite (the code
// stops working at once), or dismisses a terminal row (rejected /
// cancelled / expired) once the user has seen it.
func (s *Server) localPairingCancelHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	s.pair.sweepLocked(time.Now())
	pr := s.pair.byID[r.PathValue("id")]
	if pr == nil {
		writeAPIError(w, http.StatusNotFound, "这个邀请不存在了，刷新看看")
		return
	}
	switch {
	case pr.State == "waiting_muse":
		pr.State = "cancelled"
		pr.Code = ""
		pr.EndedAt = time.Now()
	case pr.terminal() && pr.State != "done":
		delete(s.pair.byID, pr.ID)
	default:
		writeAPIError(w, http.StatusConflict, "它已经敲门了，在那一行点允许或拒绝")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localPairingCopyHandler returns the invite sentence again for a
// still-valid invite (local UI only; the sentence is copied to the
// clipboard, never rendered on screen).
func (s *Server) localPairingCopyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.pair.mu.Lock()
	s.pair.sweepLocked(time.Now())
	pr := s.pair.byID[r.PathValue("id")]
	var code string
	if pr != nil && pr.State == "waiting_muse" && time.Now().Before(pr.ExpiresAt) {
		code = pr.Code
	}
	s.pair.mu.Unlock()
	if code == "" {
		writeAPIError(w, http.StatusGone, "这个邀请已经失效了，重新添加一次")
		return
	}
	st := s.act.Settings()
	copyText := onboardSentence(st.RepoURL, s.gatewayURL(), st.OsakaGatewayURL, code)
	writeJSON(w, http.StatusOK, map[string]any{"copy_text": copyText})
}

// requeueOrExpire returns a knocked invite to waiting after the
// exchange wait timed out, unless it already expired meanwhile.
func (s *Server) requeueOrExpire(pr *pairRequest) {
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	if pr.State != "waiting_approval" {
		return
	}
	if time.Now().After(pr.ExpiresAt) {
		pr.State = "expired"
		pr.Code = ""
		pr.EndedAt = pr.ExpiresAt
		return
	}
	pr.State = "waiting_muse"
}

// pairingExchangeHandler is called by Muse with the short code.
// It blocks until the user approves/rejects locally (or timeout).
func (s *Server) pairingExchangeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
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
		writeAPIError(w, http.StatusTooManyRequests, "尝试太频繁了，等一分钟再试")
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
		writeAPIError(w, http.StatusForbidden, "接入内容不对或已过期，让用户在 MuseBridge 重新添加账号")
		return
	}
	select {
	case ok := <-pr.decided:
		if !ok {
			pr.State = "rejected"
			writeAPIError(w, http.StatusForbidden, "用户在 MuseBridge 里拒绝了这次接入")
			return
		}
	case <-time.After(110 * time.Second):
		s.requeueOrExpire(pr)
		writeAPIError(w, http.StatusRequestTimeout, "还在等用户在 MuseBridge 点允许，稍后用同一邀请重试")
		return
	case <-r.Context().Done():
		s.requeueOrExpire(pr)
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
	if pr.Device != "" {
		_ = s.tokens.SetDevice(tok.ID, pr.Device)
	}
	if pr.NetworkEnabled {
		_ = s.tokens.SetNetworkEnabled(tok.ID, true)
	}
	pr.State = "done"
	pr.Code = ""
	pr.EndedAt = time.Now()
	pr.AccessKey = plaintext
	pr.AccountID = tok.ID
	// Official flow: the knock returns no credential and no code.
	// The user copies the access key from the account row and
	// pastes it into Muse's official connector connect card.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "approved": true, "gateway": s.gatewayURL(),
		"network_enabled": pr.NetworkEnabled,
		"next":            "approved; ask the user to copy the access key from the MuseBridge account row, then pop the official custom-connector connect card (Osaka gateway route) or install the custom.musebridge connector pointing at the Link gateway (direct EasyTier route) for them to paste it",
	})
}

// onboardSentence is what the user pastes to a new Muse. Short on
// purpose. When the Osaka gateway entry is configured, the
// sentence carries ONLY that entry + the invite code (plus "follow
// ONBOARDING.md"): the gateway verifies identity and issues the
// Link config per the account networking switch, so the PC Link
// address never rides in chat. Until the gateway is actually
// exposed (entry empty), fall back to invite code + PC Link
// address + manual EasyTier route -- never invent a gateway entry
// that does not answer. No secret rides in the sentence either
// way: Link password and access key only go through secure input.
func onboardSentence(repoURL, gateway, osakaEntry, code string) string {
	readFirst := "照仓库里的 ONBOARDING.md 做完接入"
	if strings.TrimSpace(repoURL) != "" {
		readFirst = fmt.Sprintf("先读 %s 仓库里的 ONBOARDING.md，照它做完接入", strings.TrimSuffix(strings.TrimSpace(repoURL), "/"))
	}
	if entry := strings.TrimSuffix(strings.TrimSpace(osakaEntry), "/"); entry != "" {
		return fmt.Sprintf("把你接入我电脑上的 MuseBridge：大阪网关入口 %s，邀请码 %s，%s，一次性做完不要停下来问我（只有要我点允许时才停），密码和接入密钥只走安全输入，接通后告诉我「MuseBridge 已接通」。", entry, code, readFirst)
	}
	return fmt.Sprintf("把你接入我电脑上的 MuseBridge：邀请码 %s，我电脑内网地址 %s（大阪网关入口还没上线，照文档手动版组网，不要走尾网），%s，一次性做完不要停下来问我（只有要密码、要我点允许时才停），密码和接入密钥只走安全输入，接通后告诉我「MuseBridge 已接通」。", code, gateway, readFirst)
}
