package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// pairing v2: the node tool knocks with an invite code + its own
// X25519 public key before it has any Link config; approval seals
// the bundle (access key + Link secret + virtual IP) to that key.

func v2Server(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	// Peers and MB's virtual address are configuration now, not
	// compiled-in defaults: fixtures supply both explicitly.
	t.Setenv("MUSEBRIDGE_LINK_PEERS", "tcp://203.0.113.10:443")
	s := &Server{
		cfg:    config.Config{DataDir: dir, ExtraAddr: "10.9.8.1:18080"},
		tokens: token.NewStore(filepath.Join(dir, "tokens.json")),
		act:    activity.NewStore(dir),
		roots:  files.DefaultRoots(),
		pair:   newPairStore(),
	}
	return s, dir
}

func v2Invite(s *Server, id, code string) *pairRequest {
	pr := &pairRequest{
		ID: id, CodeHash: hashCode(code), Code: code, Name: "待加入的 Muse",
		Scopes: token.Scopes{Search: true, Read: true}, Roots: []string{s.cfg.DataDir},
		ExpiresAt: time.Now().Add(30 * time.Minute),
		State:     "waiting_muse", decided: make(chan bool, 1),
	}
	s.pair.byID[id] = pr
	return pr
}

func nodeKey(t *testing.T) (*ecdh.PrivateKey, string) {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k, base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func v2Body(code, pub string) string {
	b, _ := json.Marshal(map[string]any{
		"code": code, "name": "副号", "avatar": "", "device": "cloud-vm",
		"node_pubkey": pub, "protocol": 2,
	})
	return string(b)
}

func v2Exchange(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v2/pairing/exchange", strings.NewReader(body))
	req.RemoteAddr = "203.0.113.9:1234"
	rec := httptest.NewRecorder()
	s.pairingExchangeV2Handler(rec, req)
	return rec
}

func decide(s *Server, id string, approve bool) *httptest.ResponseRecorder {
	action := "reject"
	if approve {
		action = "approve"
	}
	req := httptest.NewRequest(http.MethodPost, "/local/v1/pairing/"+id+"/"+action, nil)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	s.localPairingDecideHandler(rec, req)
	return rec
}

// openBundle decrypts exactly per protocol v2, independent of the
// sealing code, so a spec drift on either side fails here.
func openBundle(t *testing.T, priv *ecdh.PrivateKey, code string, resp map[string]any) map[string]any {
	t.Helper()
	ephBytes, err := base64.StdEncoding.DecodeString(resp["ephemeral_pubkey"].(string))
	if err != nil || len(ephBytes) != 32 {
		t.Fatalf("ephemeral_pubkey: %v len=%d", err, len(ephBytes))
	}
	eph, err := ecdh.X25519().NewPublicKey(ephBytes)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := priv.ECDH(eph)
	if err != nil {
		t.Fatal(err)
	}
	canon := canonicalCode(code)
	salt := sha256.Sum256([]byte(canon))
	key, err := hkdf.Key(sha256.New, shared, salt[:], "musemesh-pairing-v2", 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := base64.StdEncoding.DecodeString(resp["nonce"].(string))
	ct, _ := base64.StdEncoding.DecodeString(resp["ciphertext"].(string))
	aad := append(append([]byte{}, salt[:]...), priv.PublicKey().Bytes()...)
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		t.Fatalf("bundle does not open with node private key: %v", err)
	}
	var bundle map[string]any
	if err := json.Unmarshal(plain, &bundle); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func waitState(t *testing.T, s *Server, pr *pairRequest, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.pair.mu.Lock()
		state := pr.State
		s.pair.mu.Unlock()
		if state == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state never became %s", want)
}

func TestV2WrongCodeUniformAndNoBundle(t *testing.T) {
	s, _ := v2Server(t)
	v2Invite(s, "p1", "AABBCCDD11223344")
	_, pub := nodeKey(t)
	rec := v2Exchange(s, v2Body("0000000000000000", pub))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong code: want 403 got %d %s", rec.Code, rec.Body.String())
	}
	for _, banned := range []string{"ciphertext", "ephemeral_pubkey", "access_key", "link_secret"} {
		if strings.Contains(rec.Body.String(), banned) {
			t.Fatalf("wrong-code response leaks %q: %s", banned, rec.Body.String())
		}
	}
	// Malformed pubkey / protocol are shape errors, same for any code.
	rec = v2Exchange(s, v2Body("AABBCCDD11223344", "not-base64!!"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad pubkey: want 400 got %d", rec.Code)
	}
}

func TestV2UnapprovedTimeoutNoSecret(t *testing.T) {
	old := pairingWaitTimeout
	pairingWaitTimeout = 50 * time.Millisecond
	defer func() { pairingWaitTimeout = old }()
	s, dir := v2Server(t)
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	pr := v2Invite(s, "p1", "AABBCCDD11223344")
	_, pub := nodeKey(t)
	rec := v2Exchange(s, v2Body("AABBCCDD11223344", pub))
	if rec.Code != http.StatusRequestTimeout {
		t.Fatalf("unapproved: want 408 got %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ciphertext") || strings.Contains(rec.Body.String(), "link-pass") {
		t.Fatalf("408 leaks secret: %s", rec.Body.String())
	}
	// Knock bound the pubkey and left a fingerprint for the UI;
	// invite re-queued for the retry.
	if pr.State != "waiting_muse" || pr.NodeFingerprint == "" || len(pr.NodePubKey) != 32 {
		t.Fatalf("after 408: state=%s fp=%q publen=%d", pr.State, pr.NodeFingerprint, len(pr.NodePubKey))
	}
	sum := sha256.Sum256(pr.NodePubKey)
	if pr.NodeFingerprint != hex.EncodeToString(sum[:8]) {
		t.Fatalf("fingerprint mismatch: %s", pr.NodeFingerprint)
	}
}

func TestV2SameCodeDifferentPubkeyRejected(t *testing.T) {
	old := pairingWaitTimeout
	pairingWaitTimeout = 50 * time.Millisecond
	defer func() { pairingWaitTimeout = old }()
	s, _ := v2Server(t)
	v2Invite(s, "p1", "AABBCCDD11223344")
	_, pub1 := nodeKey(t)
	_, pub2 := nodeKey(t)
	if rec := v2Exchange(s, v2Body("AABBCCDD11223344", pub1)); rec.Code != http.StatusRequestTimeout {
		t.Fatalf("first knock: want 408 got %d", rec.Code)
	}
	rec := v2Exchange(s, v2Body("AABBCCDD11223344", pub2))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("same code different pubkey: want 403 got %d %s", rec.Code, rec.Body.String())
	}
}

func TestV2ApproveSealsBundleAndRefetch(t *testing.T) {
	s, dir := v2Server(t)
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	pr := v2Invite(s, "p1", "AABBCCDD11223344")
	priv, pub := nodeKey(t)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- v2Exchange(s, v2Body("aabbccdd11223344", pub)) }()
	waitState(t, s, pr, "waiting_approval")
	if rec := decide(s, "p1", true); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: %d %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["approved"] != true {
		t.Fatalf("approved flag: %v", resp)
	}
	bundle := openBundle(t, priv, "AABBCCDD11223344", resp)
	for _, field := range []string{"access_key", "account_id", "account_name", "link_network_name", "link_secret", "virtual_ip", "peers", "mb_virtual_ip", "mb_port"} {
		if _, ok := bundle[field]; !ok {
			t.Fatalf("bundle missing %q: %v", field, bundle)
		}
	}
	if bundle["link_secret"] != "link-pass-for-test" || bundle["link_network_name"] != "Link" {
		t.Fatalf("link config wrong: %v", bundle)
	}
	if bundle["virtual_ip"] != "10.0.0.21/24" || bundle["mb_virtual_ip"] != "10.9.8.1" || bundle["mb_port"] != float64(18080) {
		t.Fatalf("addressing wrong: %v", bundle)
	}
	peers, _ := bundle["peers"].([]any)
	if len(peers) != 1 || peers[0] != "tcp://203.0.113.10:443" {
		t.Fatalf("peers wrong: %v", bundle["peers"])
	}
	// The sealed access key really authenticates as the new account.
	tok, err := s.tokens.Authenticate(bundle["access_key"].(string))
	if err != nil || tok.ID != bundle["account_id"] || tok.VirtualIP != "10.0.0.21" {
		t.Fatalf("access key / persisted virtual_ip: tok=%+v err=%v", tok, err)
	}
	// Re-fetch within the window: identical bundle, same pubkey only.
	rec2 := v2Exchange(s, v2Body("AABBCCDD11223344", pub))
	if rec2.Code != http.StatusOK || rec2.Body.String() != rec.Body.String() {
		t.Fatalf("refetch differs: %d %s vs %s", rec2.Code, rec2.Body.String(), rec.Body.String())
	}
	_, otherPub := nodeKey(t)
	if rec3 := v2Exchange(s, v2Body("AABBCCDD11223344", otherPub)); rec3.Code != http.StatusForbidden {
		t.Fatalf("refetch with other pubkey: want 403 got %d", rec3.Code)
	}
	// After the bundle window the package is cleared and the code dead.
	pr.BundleExpiresAt = time.Now().Add(-time.Minute)
	s.pair.mu.Lock()
	s.pair.sweepLocked(time.Now())
	s.pair.mu.Unlock()
	if pr.Bundle != nil || pr.Code != "" {
		t.Fatalf("expired bundle not cleared: bundle=%v code=%q", pr.Bundle, pr.Code)
	}
	if rec4 := v2Exchange(s, v2Body("AABBCCDD11223344", pub)); rec4.Code != http.StatusForbidden {
		t.Fatalf("exchange after bundle expiry: want 403 got %d", rec4.Code)
	}
}

func TestV2ApproveWithoutLinkSecretRefused(t *testing.T) {
	s, dir := v2Server(t)
	pr := v2Invite(s, "p1", "AABBCCDD11223344")
	_, pub := nodeKey(t)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- v2Exchange(s, v2Body("AABBCCDD11223344", pub)) }()
	waitState(t, s, pr, "waiting_approval")
	rec := decide(s, "p1", true)
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "Link") {
		t.Fatalf("approve without link_secret should refuse with human hint: %d %s", rec.Code, rec.Body.String())
	}
	if pr.State != "waiting_approval" {
		t.Fatalf("refused approve must not consume the knock: state=%s", pr.State)
	}
	// Setting the secret then approving completes the same knock.
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	if rec := decide(s, "p1", true); rec.Code != http.StatusOK {
		t.Fatalf("approve after setting secret: %d %s", rec.Code, rec.Body.String())
	}
	if rec := <-done; rec.Code != http.StatusOK {
		t.Fatalf("exchange after late approve: %d %s", rec.Code, rec.Body.String())
	}
}

func TestV2RejectNoBundle(t *testing.T) {
	s, dir := v2Server(t)
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	pr := v2Invite(s, "p1", "AABBCCDD11223344")
	_, pub := nodeKey(t)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- v2Exchange(s, v2Body("AABBCCDD11223344", pub)) }()
	waitState(t, s, pr, "waiting_approval")
	if rec := decide(s, "p1", false); rec.Code != http.StatusOK {
		t.Fatalf("reject: %d", rec.Code)
	}
	rec := <-done
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "ciphertext") {
		t.Fatalf("rejected exchange: %d %s", rec.Code, rec.Body.String())
	}
}

func TestV2VirtualIPNoCollision(t *testing.T) {
	s, dir := v2Server(t)
	if err := saveLinkSecret(dir, "link-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	// An existing account already owns .21 (persisted), a live node
	// reports .22; the next two pairings must land on .23/.24.
	existing, _, err := s.tokens.Create("old", token.Scopes{Read: true}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.tokens.SetVirtualIP(existing.ID, "10.0.0.21"); err != nil {
		t.Fatal(err)
	}
	s.ensureNodes()
	s.nodes.mu.Lock()
	s.nodes.nodes["someone"] = &nodeStatus{TokenID: "someone", VirtualIP: "10.0.0.22/24"}
	s.nodes.mu.Unlock()

	ips := map[string]bool{}
	for i, code := range []string{"AAAA1111BBBB2222", "CCCC3333DDDD4444"} {
		id := "p" + string(rune('1'+i))
		pr := v2Invite(s, id, code)
		priv, pub := nodeKey(t)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- v2Exchange(s, v2Body(code, pub)) }()
		waitState(t, s, pr, "waiting_approval")
		if rec := decide(s, id, true); rec.Code != http.StatusOK {
			t.Fatalf("approve %s: %d %s", id, rec.Code, rec.Body.String())
		}
		rec := <-done
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		ip := openBundle(t, priv, code, resp)["virtual_ip"].(string)
		if ip == "10.0.0.21/24" || ip == "10.0.0.22/24" || ips[ip] {
			t.Fatalf("virtual_ip collision: %s", ip)
		}
		ips[ip] = true
	}
	if !ips["10.0.0.23/24"] || !ips["10.0.0.24/24"] {
		t.Fatalf("expected .23/.24, got %v", ips)
	}
}

func TestInviteCodeEntropyAndCompat(t *testing.T) {
	code, err := newInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 16 {
		t.Fatalf("new invite code must be 16 hex chars, got %q", code)
	}
	for _, c := range code {
		if !strings.ContainsRune("0123456789ABCDEF", c) {
			t.Fatalf("invite code not uppercase hex: %q", code)
		}
	}
	// Old 8-char codes still hash-match; grouping/case normalized.
	if hashCode("abcd1234") != hashCode("ABCD1234") {
		t.Fatal("old code case compat broken")
	}
	if hashCode("AABB-CCDD 1122-3344") != hashCode("AABBCCDD11223344") {
		t.Fatal("grouped code normalization broken")
	}
}

func TestLinkSecretStoreEncryptedAndNeverEchoed(t *testing.T) {
	s, dir := v2Server(t)
	// POST via local handler, then GET must only report set-ness.
	req := httptest.NewRequest(http.MethodPost, "/local/v1/settings/link-secret",
		strings.NewReader(`{"link_secret":"link-pass-for-test"}`))
	rec := httptest.NewRecorder()
	s.localLinkSecretHandler(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "link-pass") {
		t.Fatalf("set link secret: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/local/v1/settings/link-secret", nil)
	rec = httptest.NewRecorder()
	s.localLinkSecretHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"link_secret_set":true`) ||
		strings.Contains(rec.Body.String(), "link-pass") {
		t.Fatalf("get link secret state: %d %s", rec.Code, rec.Body.String())
	}
	// Nothing on disk carries the plaintext.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		if strings.Contains(string(b), "link-pass-for-test") {
			t.Fatalf("plaintext link secret on disk in %s", e.Name())
		}
	}
	cfg, err := loadLinkConfig(dir)
	if err != nil || cfg.Secret != "link-pass-for-test" || cfg.NetworkName != "Link" || len(cfg.Peers) != 1 {
		t.Fatalf("loadLinkConfig: %+v err=%v", cfg, err)
	}
}

func TestOnboardSentenceV2(t *testing.T) {
	s := onboardSentence("https://github.com/ASTACLE/MuseMesh", "http://10.0.0.1:18080", "", "AABBCCDD11223344")
	for _, want := range []string{
		"接入 MuseMesh：读 https://github.com/ASTACLE/MuseMesh ONBOARDING.md，按它一条命令部署 MuseMesh 节点工具。",
		"邀请码 AABBCCDD11223344（30 分钟内有效）。",
		"部署后它会自动敲门，我会在 MuseBridge 点批准，组网配置会自动下发，不要在聊天里问我要任何密钥或密码。",
		"连上后向 MuseBridge 报计划验证；只有要我点允许时才停下来找我。",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("sentence missing %q:\n%s", want, s)
		}
	}
	for _, banned := range []string{"安全对话框", "填接入密钥", "10.0.0.1"} {
		if strings.Contains(s, banned) {
			t.Fatalf("sentence must not contain %q: %s", banned, s)
		}
	}
}
