package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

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
	// Protocol is which exchange knocked first (1 = legacy,
	// 2 = MuseMesh node tool). One invite binds one node: the
	// other protocol, or a different node key, is refused after.
	Protocol int
	// NodePubKey is the X25519 public key bound at the first v2
	// knock; the approved bundle is sealed to it. Fingerprint is
	// sha256(pubkey)[:8] hex, shown on the approval row so the
	// user can eyeball which node is asking.
	NodePubKey      []byte
	NodeFingerprint string
	// Bundle is the sealed v2 package, kept 10 minutes after
	// approval so a lost response can be re-fetched by the same
	// code + same node key; then cleared and the code is dead.
	Bundle          *sealedBundle
	BundleExpiresAt time.Time
	VirtualIP       string
	decided         chan bool
	// doneCh is closed on decide so several concurrent v2 knocks
	// (retry while the first still blocks) all wake; approved is
	// the decision. decided stays for the legacy v1 waiter.
	doneCh   chan struct{}
	approved bool
	waiters  int        // v2 knocks currently blocked on the decision
	mintMu   sync.Mutex // serializes bundle minting (idempotent)
}

// pairingWaitTimeout is how long an exchange blocks waiting for
// the user to approve before answering 408 (retryable). A var so
// tests can shorten it.
var pairingWaitTimeout = 110 * time.Second

// ensureDecisionLocked lazily creates the decision channels.
// Caller holds pair.mu.
func (pr *pairRequest) ensureDecisionLocked() {
	if pr.decided == nil {
		pr.decided = make(chan bool, 1)
	}
	if pr.doneCh == nil {
		pr.doneCh = make(chan struct{})
	}
}

// signalDecisionLocked records and broadcasts the decision.
// Caller holds pair.mu.
func (pr *pairRequest) signalDecisionLocked(approve bool) {
	pr.ensureDecisionLocked()
	pr.approved = approve
	select {
	case <-pr.doneCh: // already signalled
	default:
		close(pr.doneCh)
	}
	select {
	case pr.decided <- approve:
	default:
	}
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
		// Sealed bundle re-fetch window over: package cleared,
		// code dead, in-memory access key dropped with it.
		if pr.Bundle != nil && !pr.BundleExpiresAt.IsZero() && now.After(pr.BundleExpiresAt) {
			pr.Bundle = nil
			pr.Code = ""
			if pr.Protocol == 2 {
				pr.AccessKey = ""
			}
		}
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
	// Bound the bucket table: forget sources idle past the window
	// once it grows (per-source buckets otherwise accumulate).
	if len(s.pair.attempts) > 4096 {
		for k, ts := range s.pair.attempts {
			fresh := false
			for _, at := range ts {
				if now.Sub(at) < time.Minute {
					fresh = true
					break
				}
			}
			if !fresh {
				delete(s.pair.attempts, k)
			}
		}
	}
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

// canonicalCode is the one spelling of an invite code used for
// hashing and for the v2 bundle key derivation: uppercase hex,
// grouping spaces/hyphens stripped. Old 8-char codes canonicalize
// the same way, so they keep working.
func canonicalCode(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	c = strings.ReplaceAll(c, "-", "")
	c = strings.ReplaceAll(c, " ", "")
	return c
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(canonicalCode(code)))
	return hex.EncodeToString(h[:])
}

// newInviteCode mints a 16-hex-char (64-bit) invite code. The old
// 8-char code was guessable within its 30-minute life at the
// exchange rate limit across many IPs; 64 bits is not.
func newInviteCode() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(b[:])), nil
}

// defaultEasyTierGateway is the PC's Link address, the fallback
// for the invite sentence when no EasyTier listener is configured,
// so the sentence never carries a broken empty address.
const defaultEasyTierGateway = "http://10.0.0.1:18080"

// gatewayURL is the address a new Muse knocks on: the EasyTier
// main channel (Link) only. The tailnet backup was removed; a
// sentence pointing at it would knock on a dead door.
func (s *Server) gatewayURL() string {
	if s.cfg.ExtraAddr != "" {
		return "http://" + s.cfg.ExtraAddr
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
	code, err := newInviteCode() // 16 hex chars
	if err != nil {
		writeError(w, err)
		return
	}
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		writeError(w, err)
		return
	}
	id := "pair_" + strings.ToLower(hex.EncodeToString(b[:2])) + fmt.Sprint(time.Now().Unix()%100000)
	pr := &pairRequest{
		ID: id, CodeHash: hashCode(code), Code: code, Name: req.Name, Scopes: scopes,
		Roots: roots, NetworkEnabled: req.NetworkEnabled,
		ExpiresAt: time.Now().Add(30 * time.Minute),
		State:     "waiting_muse", decided: make(chan bool, 1),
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
		row := map[string]any{
			"id": pr.ID, "name": pr.Name, "state": pr.State, "stage": pr.stage(),
			"expires_at": pr.ExpiresAt,
			"scopes":     pr.Scopes, "roots": pr.Roots,
		}
		if pr.NodeFingerprint != "" {
			row["node_fingerprint"] = pr.NodeFingerprint
		}
		if pr.Protocol != 0 {
			row["protocol"] = pr.Protocol
		}
		out = append(out, row)
	}
	workspace, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{"pairings": out, "workspace": workspace, "link_secret_set": s.linkSecretSet()})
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
	// A v2 approval seals the Link secret into the bundle; with no
	// secret stored there is nothing honest to hand over, so the
	// approval is refused (knock stays waiting) until the user
	// fills it in Settings. Never seal an empty password.
	needsLinkSecret := decidable && approve && pr.Protocol == 2 && !s.linkSecretSet()
	if decidable && !needsLinkSecret && !approve {
		pr.State = "rejected"
		pr.Code = ""
		pr.EndedAt = time.Now()
		pr.signalDecisionLocked(false)
	} else if decidable && !needsLinkSecret {
		pr.State = "decided"
		if decideReq != nil {
			pr.Scopes = token.Scopes{Search: decideReq.Search, Read: decideReq.Read, Write: decideReq.Write, Exec: decideReq.Exec}
			pr.Roots = s.resolveTokenRoots(decideReq.Roots)
			pr.NetworkEnabled = decideReq.NetworkEnabled
		}
		pr.signalDecisionLocked(true)
	}
	s.pair.mu.Unlock()
	if pr == nil {
		writeAPIError(w, http.StatusNotFound, "这个接入请求不存在或已过期，重新添加一次")
		return
	}
	if needsLinkSecret {
		writeAPIError(w, http.StatusPreconditionFailed, "还没填 Link 组网密码，批准了也下发不了组网配置。先到设置里填 Link 密码，再回来点允许")
		return
	}
	if !decidable {
		writeAPIError(w, http.StatusConflict, "它还没敲门，不能提前批准；等它请求接入后再点允许")
		return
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
	if !s.exchangeAllowed(exchangeClientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "尝试太频繁了，等一分钟再试")
		return
	}
	h := hashCode(req.Code)
	s.pair.mu.Lock()
	var pr *pairRequest
	for _, cand := range s.pair.byID {
		// One invite binds one node: a code already knocked by the
		// v2 node tool cannot be redeemed through the legacy path.
		if cand.CodeHash == h && time.Now().Before(cand.ExpiresAt) && cand.State == "waiting_muse" && cand.Protocol != 2 {
			pr = cand
			pr.Protocol = 1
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
	case <-time.After(pairingWaitTimeout):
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
	// Persist the profile the user approved. Every setter writes
	// the token file; a failure used to be swallowed and the
	// response echoed the *requested* network switch, so the
	// account silently ended up with networking off (or no
	// avatar/device) while both sides believed it was on.
	// Report what actually persisted, and surface failures.
	var setAvatar, setDevice, setNetwork func() error
	var avatarWarning string
	if saved := s.saveAvatar(tok.ID, pr.Avatar); saved != "" {
		setAvatar = func() error { return s.tokens.SetAvatar(tok.ID, saved) }
	} else if pr.Avatar != "" {
		avatarWarning = "头像没存上（保存头像文件失败）"
	}
	if pr.Device != "" {
		setDevice = func() error { return s.tokens.SetDevice(tok.ID, pr.Device) }
	}
	if pr.NetworkEnabled {
		setNetwork = func() error { return s.tokens.SetNetworkEnabled(tok.ID, true) }
	}
	networkEnabled, persistFailures := persistPairingProfile(setAvatar, setDevice, setNetwork, pr.NetworkEnabled)
	if avatarWarning != "" {
		persistFailures = append([]string{avatarWarning}, persistFailures...)
	}
	if len(persistFailures) > 0 {
		// NOTE: audit.Log returns no error (internal/audit), so a
		// failed audit write is still silent here; the response
		// warnings below are the visible channel until the audit
		// package surfaces write errors to this wrapper.
		s.auditLog(tok.ID, "pairing_profile", strings.Join(persistFailures, "; "), "failed")
	}
	pr.State = "done"
	pr.Code = ""
	pr.EndedAt = time.Now()
	pr.AccessKey = plaintext
	pr.AccountID = tok.ID
	// Official flow: the knock returns no credential and no code.
	// The user copies the access key from the account row and
	// pastes it into Muse's official connector connect card.
	resp := map[string]any{
		"ok": true, "approved": true, "gateway": s.gatewayURL(),
		"network_enabled": networkEnabled,
		"next":            "approved; ask the user to copy the access key from the MuseBridge account row, then pop the official custom-connector connect card (Osaka gateway route) or install the custom.musebridge connector pointing at the Link gateway (direct EasyTier route) for them to paste it",
	}
	if len(persistFailures) > 0 {
		resp["warnings"] = persistFailures
		resp["next"] = "approved, but some account settings failed to save (see warnings); tell the user to check the account row in MuseBridge and re-enable networking there if needed. " + resp["next"].(string)
	}
	writeJSON(w, http.StatusOK, resp)
}

// onboardSentence is what the user pastes to a new Muse: the
// MuseMesh short prompt, verbatim-aligned with the node side's
// ONBOARDING.md. It carries only the invite code and where to
// read; the node tool knocks with its own keypair and the sealed
// bundle delivers every secret after approval, so nothing secret
// rides in the sentence and no secure-input dialog is involved.
func onboardSentence(repoURL, gateway, osakaEntry, code string) string {
	readFirst := "读仓库介绍页 ONBOARDING.md，按它一条命令部署 MuseMesh 节点工具"
	if strings.TrimSpace(repoURL) != "" {
		readFirst = fmt.Sprintf("读 %s ONBOARDING.md，按它一条命令部署 MuseMesh 节点工具", strings.TrimSuffix(strings.TrimSpace(repoURL), "/"))
	}
	return fmt.Sprintf("接入 MuseMesh：%s。邀请码 %s（30 分钟内有效）。部署后它会自动敲门，我会在 MuseBridge 点批准，组网配置会自动下发，不要在聊天里问我要任何密钥或密码。连上后向 MuseBridge 报计划验证；只有要我点允许时才停下来找我。", readFirst, code)
}

// persistPairingProfile runs the non-nil profile setters and
// reports the network switch as it actually persisted (requested
// AND saved), plus a human-readable failure per setter that
// errored. A nil setter means "nothing to save", not a failure.
func persistPairingProfile(setAvatar, setDevice, setNetwork func() error, wantNetwork bool) (networkEnabled bool, failures []string) {
	if setAvatar != nil {
		if err := setAvatar(); err != nil {
			failures = append(failures, "头像没存上："+err.Error())
		}
	}
	if setDevice != nil {
		if err := setDevice(); err != nil {
			failures = append(failures, "设备名没存上："+err.Error())
		}
	}
	if wantNetwork {
		if setNetwork == nil {
			failures = append(failures, "组网开关没存上：没有可用的保存路径")
		} else if err := setNetwork(); err != nil {
			failures = append(failures, "组网开关没存上（账号已建、组网仍是关的，可在账号页重新打开）："+err.Error())
		} else {
			networkEnabled = true
		}
	}
	return networkEnabled, failures
}
