package gateway

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Pairing protocol v2 (MuseMesh node onboarding).
//
// The old flow deadlocked for a fresh sub-account: the node tool
// could not join Link without the network secret, so it could not
// reach MuseBridge to knock, and the access key could not be fed
// through a secure dialog on a machine nobody sits at. V2 follows
// the established Tailscale/WireGuard-style registration pattern
// (one-time
// auth key + node-generated public key, private key never leaves
// the node; coordination server assigns the virtual IP) combined
// with an age/X25519 sealed box for delivering secrets (ephemeral
// X25519 ECDH -> HKDF-SHA256 -> AEAD, cf. age's X25519 recipient
// stanza): the node knocks over the Osaka https forwarder with the
// invite code and its public key, the user approves locally, and
// only then is the bundle (access key + Link config) sealed to
// that public key. The forwarder and the chat see only ciphertext.
//
// Wire contract (shared with the node tool, do not drift):
//   POST /api/v2/pairing/exchange
//   req  {code,name,avatar,device,node_pubkey(b64 std,32B),protocol:2}
//   200  {approved:true,ephemeral_pubkey,nonce,ciphertext,
//         key_id,issued_at,bundle_nonce,signature} (b64 std)
//   signature = ed25519 by MB's bundle key (pinned in the node
//   tool, active+backup) over bundleSignedBytes (signing.go);
//   the node verifies BEFORE decrypting and enforces the
//   issued_at window (anti-replay). Old nodes ignore the extra
//   fields; new nodes refuse unsigned bundles (upgrade MB first).
//   bundle plaintext JSON {access_key,account_id,account_name,
//     link_network_name,link_secret,virtual_ip,peers,
//     mb_virtual_ip,mb_port}
//   key  = HKDF-SHA256(ECDH(ephemeral,node_pubkey),
//          salt=sha256(canonical code), info="musemesh-pairing-v2", 32)
//   seal = AES-256-GCM, random nonce,
//          AAD = sha256(canonical code) || node_pubkey bytes
//   408 while approval is pending (retry same code+key), uniform
//   403 for wrong/expired code or a different node key (the
//   response never reveals whether a code exists), 429 rate limit.
//   After approval the same code+key may re-fetch the identical
//   sealed bundle for 10 minutes (lost-response safety); then the
//   bundle is cleared and the code is dead. One invite, one node.

type sealedBundle struct {
	EphemeralPubKey string
	Nonce           string
	Ciphertext      string
	// Signature envelope (signing.go): the node verifies this
	// against its pinned MB public keys BEFORE decrypting.
	KeyID       string
	IssuedAt    int64
	BundleNonce string
	Signature   string
}

const pairingUniformError = "接入内容不对或已过期，让用户在 MuseBridge 重新添加账号"

var errLinkSecretMissing = errors.New("link secret not set")

// errLinkConfigIncomplete: secret present but peers or the MB
// virtual address unconfigured. Same handling as a missing
// secret — knock re-queued, operator told what to fill in —
// because minting a bundle with guessed addressing strands the
// new node outside the network with no visible reason.
var errLinkConfigIncomplete = errors.New("link peers or extra addr not configured")

func nodeFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

func (s *Server) pairingExchangeV2Handler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Code       string `json:"code"`
		Name       string `json:"name"`
		Avatar     string `json:"avatar"`
		Device     string `json:"device"`
		NodePubKey string `json:"node_pubkey"`
		Protocol   int    `json:"protocol"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Shape validation first, identical for every code, so it
	// cannot be used to probe whether a code exists.
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.NodePubKey))
	if req.Protocol != 2 || err != nil || len(pub) != 32 || bytes.Equal(pub, make([]byte, 32)) {
		writeAPIError(w, http.StatusBadRequest, "接入请求格式不对（需要 protocol 2 和节点公钥）")
		return
	}
	if _, err := ecdh.X25519().NewPublicKey(pub); err != nil {
		writeAPIError(w, http.StatusBadRequest, "接入请求格式不对（节点公钥无效）")
		return
	}
	if !s.exchangeAllowed(s.exchangeClientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "尝试太频繁了，等一分钟再试")
		return
	}
	canon := canonicalCode(req.Code)
	h := hashCode(req.Code)
	now := time.Now()

	s.pair.mu.Lock()
	s.pair.sweepLocked(now)
	var pr *pairRequest
	for _, cand := range s.pair.byID {
		if cand.CodeHash == h {
			pr = cand
			break
		}
	}
	// Uniform refusal: unknown code, expired invite, legacy-bound
	// invite, or a different node key than the one first bound.
	if pr == nil || pr.Protocol == 1 ||
		(len(pr.NodePubKey) > 0 && !bytes.Equal(pr.NodePubKey, pub)) {
		s.pair.mu.Unlock()
		writeAPIError(w, http.StatusForbidden, pairingUniformError)
		return
	}
	switch pr.State {
	case "waiting_muse", "waiting_approval":
		if !now.Before(pr.ExpiresAt) {
			s.pair.mu.Unlock()
			writeAPIError(w, http.StatusForbidden, pairingUniformError)
			return
		}
		if len(pr.NodePubKey) == 0 {
			pr.Protocol = 2
			pr.NodePubKey = append([]byte(nil), pub...)
			pr.NodeFingerprint = nodeFingerprint(pub)
			if n := strings.TrimSpace(req.Name); n != "" && len([]rune(n)) <= 40 {
				pr.ReportedName = n
			}
			pr.Avatar = validAvatar(req.Avatar)
			if d := strings.TrimSpace(req.Device); len([]rune(d)) <= 60 {
				pr.Device = d
			}
		}
		pr.State = "waiting_approval"
		pr.ensureDecisionLocked()
		pr.waiters++
		doneCh := pr.doneCh
		s.pair.mu.Unlock()
		s.waitPairingDecision(w, r, pr, canon, doneCh)
		return
	case "decided":
		// Approved while no exchange was blocked (the knock timed
		// out in the same instant): mint now.
		s.pair.mu.Unlock()
		s.finishPairingV2(w, pr, canon)
		return
	case "done":
		bundle := pr.Bundle
		s.pair.mu.Unlock()
		if bundle != nil && now.Before(pr.BundleExpiresAt) {
			writeSealedBundle(w, bundle)
			return
		}
		writeAPIError(w, http.StatusForbidden, pairingUniformError)
		return
	default: // rejected / cancelled / expired
		s.pair.mu.Unlock()
		writeAPIError(w, http.StatusForbidden, pairingUniformError)
		return
	}
}

// waitPairingDecision blocks one v2 knock until the user decides,
// the wait times out (408, retryable), or the client goes away.
func (s *Server) waitPairingDecision(w http.ResponseWriter, r *http.Request, pr *pairRequest, canon string, doneCh chan struct{}) {
	leave := func() {
		s.pair.mu.Lock()
		pr.waiters--
		last := pr.waiters <= 0
		s.pair.mu.Unlock()
		if last {
			s.requeueOrExpire(pr)
		}
	}
	select {
	case <-doneCh:
		s.pair.mu.Lock()
		pr.waiters--
		approved := pr.approved
		s.pair.mu.Unlock()
		if !approved {
			writeAPIError(w, http.StatusForbidden, "用户在 MuseBridge 里拒绝了这次接入")
			return
		}
		s.finishPairingV2(w, pr, canon)
	case <-time.After(pairingWaitTimeout):
		leave()
		writeAPIError(w, http.StatusRequestTimeout, "还在等用户在 MuseBridge 点允许，稍后用同一邀请重试")
	case <-r.Context().Done():
		leave()
	}
}

// finishPairingV2 mints (once) and returns the sealed bundle for
// an approved invite. Concurrent/repeat calls return the same
// bundle; nothing secret is ever returned before approval.
func (s *Server) finishPairingV2(w http.ResponseWriter, pr *pairRequest, canon string) {
	bundle, err := s.mintBundle(pr, canon)
	if errors.Is(err, errLinkSecretMissing) || errors.Is(err, errLinkConfigIncomplete) {
		// Secret was cleared between approval and minting: put
		// the knock back to waiting so the user can fill it in
		// and approve again; the node retries the same code+key.
		s.pair.mu.Lock()
		if pr.State == "decided" {
			pr.State = "waiting_approval"
			pr.approved = false
			pr.doneCh = make(chan struct{})
			pr.decided = make(chan bool, 1)
		}
		s.pair.mu.Unlock()
		writeAPIError(w, http.StatusServiceUnavailable, "用户还没填好 Link 组网配置（组网密码、初始节点和 MB 虚拟网监听地址都要先配置），填好并批准后会自动下发，稍后用同一邀请重试")
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeSealedBundle(w, bundle)
}

func writeSealedBundle(w http.ResponseWriter, b *sealedBundle) {
	writeJSON(w, http.StatusOK, map[string]any{
		"approved":         true,
		"ephemeral_pubkey": b.EphemeralPubKey,
		"nonce":            b.Nonce,
		"ciphertext":       b.Ciphertext,
		"key_id":           b.KeyID,
		"issued_at":        b.IssuedAt,
		"bundle_nonce":     b.BundleNonce,
		"signature":        b.Signature,
	})
}

// mbVirtualAddr is MB's own Link address for the bundle, from
// the configured ExtraAddr only.
func (s *Server) mbVirtualAddr() (string, int, bool) {
	host, portStr, err := net.SplitHostPort(s.cfg.ExtraAddr)
	if err != nil || host == "" {
		return "", 0, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return "", 0, false
	}
	return host, port, true
}

// mintBundle creates the account (once), allocates its Link
// virtual IP, and seals the bundle to the bound node key.
func (s *Server) mintBundle(pr *pairRequest, canon string) (*sealedBundle, error) {
	pr.mintMu.Lock()
	defer pr.mintMu.Unlock()
	if pr.Bundle != nil {
		return pr.Bundle, nil
	}
	linkCfg, err := loadLinkConfig(s.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if linkCfg.Secret == "" {
		return nil, errLinkSecretMissing
	}
	if len(linkCfg.Peers) == 0 {
		return nil, errLinkConfigIncomplete
	}
	mbIP, mbPort, ok := s.mbVirtualAddr()
	if !ok {
		return nil, errLinkConfigIncomplete
	}
	accountName := pr.Name
	if pr.ReportedName != "" {
		accountName = pr.ReportedName
	}
	// Reuse the account if a previous mint attempt created it but
	// failed later; never mint two accounts for one invite.
	accountID, accessKey := pr.AccountID, pr.AccessKey
	if accountID == "" {
		tok, plaintext, err := s.tokens.Create(accountName, pr.Scopes, pr.Roots)
		if err != nil {
			return nil, err
		}
		accountID, accessKey = tok.ID, plaintext
		pr.AccountID, pr.AccessKey = accountID, accessKey
		if saved := s.saveAvatar(tok.ID, pr.Avatar); saved != "" {
			_ = s.tokens.SetAvatar(tok.ID, saved)
		}
		if pr.Device != "" {
			_ = s.tokens.SetDevice(tok.ID, pr.Device)
		}
		// Approved v2 onboarding is networking onboarding.
		_ = s.tokens.SetNetworkEnabled(tok.ID, true)
	}
	virtualIP, err := s.tokens.AllocateVirtualIP(accountID, s.reportedVirtualIPs())
	if err != nil {
		return nil, err
	}
	// mbIP/mbPort resolved and validated before account creation
	// above; no compiled-in fallback address.
	plain, err := json.Marshal(map[string]any{
		"access_key":        accessKey,
		"account_id":        accountID,
		"account_name":      accountName,
		"link_network_name": linkCfg.NetworkName,
		"link_secret":       linkCfg.Secret,
		// CIDR form: the node writes this straight into its
		// EasyTier --ipv4, which wants the /24 subnet spelled out
		// (a bare address leaves the route prefix ambiguous).
		// The token record keeps the bare address.
		"virtual_ip":    virtualIP + "/24",
		"peers":         linkCfg.Peers,
		"mb_virtual_ip": mbIP,
		"mb_port":       mbPort,
	})
	if err != nil {
		return nil, err
	}
	bundle, err := sealBundle(plain, canon, pr.NodePubKey)
	if err != nil {
		return nil, err
	}
	// Sign before the bundle can leave: new nodes refuse an
	// unsigned bundle outright, old nodes ignore the extra fields.
	signing, err := s.ensureSigning()
	if err != nil {
		return nil, err
	}
	if err := signing.signBundle(bundle, canon, pr.NodePubKey); err != nil {
		return nil, err
	}
	s.pair.mu.Lock()
	pr.Bundle = bundle
	pr.BundleExpiresAt = time.Now().Add(10 * time.Minute)
	pr.VirtualIP = virtualIP
	pr.State = "done"
	pr.EndedAt = time.Now()
	s.pair.mu.Unlock()
	return bundle, nil
}

// reportedVirtualIPs collects Link addresses live nodes report, so
// allocation skips addresses taken outside the account records.
func (s *Server) reportedVirtualIPs() map[string]bool {
	used := map[string]bool{}
	s.ensureNodes()
	s.nodes.mu.Lock()
	for _, n := range s.nodes.nodes {
		if n.VirtualIP != "" {
			// Nodes report CIDR form (10.0.0.21/24); allocation
			// compares bare addresses.
			used[strings.SplitN(n.VirtualIP, "/", 2)[0]] = true
		}
	}
	s.nodes.mu.Unlock()
	s.pair.mu.Lock()
	for _, pr := range s.pair.byID {
		if pr.VirtualIP != "" {
			used[pr.VirtualIP] = true
		}
	}
	s.pair.mu.Unlock()
	return used
}

// sealBundle encrypts plain to the node public key per protocol
// v2 (see the wire contract above).
func sealBundle(plain []byte, canon string, nodePub []byte) (*sealedBundle, error) {
	nodeKey, err := ecdh.X25519().NewPublicKey(nodePub)
	if err != nil {
		return nil, fmt.Errorf("node public key: %w", err)
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := eph.ECDH(nodeKey)
	if err != nil {
		return nil, fmt.Errorf("node key agreement: %w", err)
	}
	salt := sha256.Sum256([]byte(canon))
	key, err := hkdf.Key(sha256.New, shared, salt[:], "musemesh-pairing-v2", 32)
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
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	aad := append(append([]byte{}, salt[:]...), nodePub...)
	ct := gcm.Seal(nil, nonce, plain, aad)
	return &sealedBundle{
		EphemeralPubKey: base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes()),
		Nonce:           base64.StdEncoding.EncodeToString(nonce),
		Ciphertext:      base64.StdEncoding.EncodeToString(ct),
	}, nil
}
