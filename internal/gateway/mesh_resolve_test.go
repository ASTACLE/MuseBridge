package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/token"
)

// postNodeStatus reports node status through the real
// nodeStatusHandler (auth included), the way a node tool does.
// Tests must go through it — hand-seeding s.nodes once let the
// node-name branch look green while the handler never stored a
// reported name, so it could never match on a real device.
func postNodeStatus(t *testing.T, s *Server, plain, body string) int {
	t.Helper()
	rec := meshCall(t, s.requireAuth(s.nodeStatusHandler), http.MethodPost,
		"/api/v1/node/status", plain, body)
	return rec.Code
}

// Regression (2026-12-14 real-device): nodes address peers by name
// (muse-vm / 主号 / htch-runtime), but send-file and mesh/submit
// resolved the target with tokens.Get, which only matches the
// account id — every name-addressed job 404'd while local tests,
// which passed ids, stayed green. Target resolution must accept
// account_id, account name, and node registry name alike.
func TestMeshTargetByName(t *testing.T) {
	s, _, aPlain, bID, bPlain := meshServer(t)
	for _, id := range []string{mustID(t, s, aPlain), bID} {
		if err := s.tokens.SetMesh(id, token.MeshPerms{FileTransfer: true}); err != nil {
			t.Fatal(err)
		}
	}

	// send-file addressed by account name.
	content := "by name"
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	send := s.requireAuth(s.meshSendFileHandler)
	rec := meshCall(t, send, http.MethodPost,
		"/api/v1/mesh/send-file?to=B&name=hello.txt&sha256="+sha, aPlain, content)
	if rec.Code != http.StatusOK {
		t.Fatalf("send-file to=B (account name): want 200 got %d %s", rec.Code, rec.Body.String())
	}

	// submit addressed by account name.
	submit := s.requireAuth(s.meshNodeSubmitHandler)
	rec = meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"B","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit to=B (account name): want 200 got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Job meshJob `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Job.ToID != bID {
		t.Fatalf("submit to=B resolved to %s, want %s", out.Job.ToID, bID)
	}

	// submit addressed by node-reported name (the name the node
	// tool reports in its status post, which may differ from the
	// account name). Reported through the real handler, not seeded.
	if code := postNodeStatus(t, s, bPlain,
		`{"name":"muse-vm","version":"v0.3.1","virtual_ip":"10.0.0.21","network_up":true}`); code != http.StatusOK {
		t.Fatalf("node status report: want 200 got %d", code)
	}
	rec = meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"muse-vm","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit to=muse-vm (node name): want 200 got %d %s", rec.Code, rec.Body.String())
	}
}

// mustID resolves a plaintext back to its account id via List order:
// meshServer creates A then B, List is newest first.
func mustID(t *testing.T, s *Server, plain string) string {
	t.Helper()
	list, err := s.tokens.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		tok, err := s.tokens.Get(p.ID)
		if err == nil && tok.Matches(plain) {
			return p.ID
		}
	}
	t.Fatal("plaintext matches no account")
	return ""
}

// A name shared by two accounts must not be guessed: 409 listing
// the candidates (name + id suffix) so the caller can retry with
// the account_id from GET /api/v1/mesh/peers.
func TestMeshTargetAmbiguousName(t *testing.T) {
	s, _, aPlain, bID, _ := meshServer(t)
	dir := s.cfg.DataDir
	c, _, err := s.tokens.Create("B", token.Scopes{Read: true}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	submit := s.requireAuth(s.meshNodeSubmitHandler)
	rec := meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"B","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("ambiguous name: want 409 got %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, id := range []string{bID, c.ID} {
		if !strings.Contains(body, id[len(id)-6:]) {
			t.Fatalf("409 must list candidate id suffix %s: %s", id[len(id)-6:], body)
		}
	}
	// The exact id still resolves unambiguously.
	rec = meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"`+c.ID+`","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit by exact id: want 200 got %d %s", rec.Code, rec.Body.String())
	}
}

// Unknown target: 404 in plain language listing the available
// (active) target names, never hashes or secrets.
func TestMeshTargetNotFoundListsPeers(t *testing.T) {
	s, _, aPlain, bID, _ := meshServer(t)
	submit := s.requireAuth(s.meshNodeSubmitHandler)
	rec := meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"不存在","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown target: want 404 got %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "A") || !strings.Contains(body, "B") {
		t.Fatalf("404 must list available target names: %s", body)
	}
	bTok, err := s.tokens.Get(bID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, bTok.Hash) {
		t.Fatalf("404 leaked a token hash: %s", body)
	}
}

// GET /api/v1/mesh/peers is the node-facing directory: every
// account with account_id/name/online/virtual_ip/network_up/
// version, self marked, and never a hash or secret.
func TestMeshPeersDirectory(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	if code := postNodeStatus(t, s, bPlain,
		`{"name":"muse-vm","version":"v0.3.1","virtual_ip":"10.0.0.21","network_up":true}`); code != http.StatusOK {
		t.Fatalf("node status report: want 200 got %d", code)
	}

	peers := s.requireAuth(s.meshPeersHandler)
	rec := meshCall(t, peers, http.MethodGet, "/api/v1/mesh/peers", aPlain, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("peers: want 200 got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Peers []meshPeer `json:"peers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Peers) != 2 {
		t.Fatalf("want 2 peers got %+v", out.Peers)
	}
	byID := map[string]meshPeer{}
	for _, p := range out.Peers {
		byID[p.AccountID] = p
	}
	self, ok := byID[aID]
	if !ok || !self.Self || self.Name != "A" || self.Online {
		t.Fatalf("self peer wrong: %+v", self)
	}
	other, ok := byID[bID]
	if !ok || other.Self || other.Name != "B" || other.NodeName != "muse-vm" ||
		!other.Online || !other.NetworkUp || other.VirtualIP != "10.0.0.21" || other.Version != "v0.3.1" {
		t.Fatalf("reported peer wrong: %+v", other)
	}
	bTok, err := s.tokens.Get(bID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Body.String(), bTok.Hash) || strings.Contains(rec.Body.String(), `"hash"`) {
		t.Fatalf("peers leaked hash material: %s", rec.Body.String())
	}
	// Unauthenticated callers get nothing.
	rec = meshCall(t, peers, http.MethodGet, "/api/v1/mesh/peers", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("peers without auth: want 401 got %d", rec.Code)
	}
}

// A plan report without project/title (node tools lead with
// doing) gets a readable task name from 账号名+doing instead of
// showing 未命名 on the task page.
func TestReportEmptyProjectGetsFallbackName(t *testing.T) {
	s, _, aPlain, _, _ := meshServer(t)
	report := s.requireAuth(s.reportHandler)
	rec := meshCall(t, report, http.MethodPost, "/api/v1/report", aPlain,
		`{"plan":["第一步","第二步"],"doing":"正在修文件互传的目标解析","purpose":"让节点能按名字发文件"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("report without project: want 200 got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Task struct {
			Project string `json:"project"`
		} `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Task.Project != "A：正在修文件互传的目标解析" {
		t.Fatalf("fallback task name: got %q", out.Task.Project)
	}
}

// Regression (re-review): node-name resolution was dead code —
// nodeStatusHandler hard-coded the registry name to the account
// name and nodes never reported one, so the node-name branch of
// resolveMeshTarget could never match on a real device, while the
// old test hand-seeded the registry and stayed green. The reported
// name must flow handler -> registry -> send-file/submit/peers.
func TestMeshNodeReportedNameEndToEnd(t *testing.T) {
	s, _, aPlain, bID, bPlain := meshServer(t)
	for _, id := range []string{mustID(t, s, aPlain), bID} {
		if err := s.tokens.SetMesh(id, token.MeshPerms{FileTransfer: true}); err != nil {
			t.Fatal(err)
		}
	}

	// No name reported (older node tool): registry falls back to
	// the account name, and peers node_name says so.
	if code := postNodeStatus(t, s, bPlain, `{"version":"v0.3.1"}`); code != http.StatusOK {
		t.Fatalf("nameless status report: want 200 got %d", code)
	}
	peers := s.requireAuth(s.meshPeersHandler)
	rec := meshCall(t, peers, http.MethodGet, "/api/v1/mesh/peers", aPlain, "")
	if !strings.Contains(rec.Body.String(), `"node_name":"B"`) {
		t.Fatalf("peers node_name must fall back to account name: %s", rec.Body.String())
	}

	// Reported name is trimmed and stored; peers shows it.
	if code := postNodeStatus(t, s, bPlain, `{"name":"  node-b  ","version":"v0.3.1"}`); code != http.StatusOK {
		t.Fatalf("named status report: want 200 got %d", code)
	}
	rec = meshCall(t, peers, http.MethodGet, "/api/v1/mesh/peers", aPlain, "")
	if !strings.Contains(rec.Body.String(), `"node_name":"node-b"`) {
		t.Fatalf("peers node_name must be the reported name: %s", rec.Body.String())
	}

	// Over-long name (>64) is refused and must not clobber the
	// stored name.
	if code := postNodeStatus(t, s, bPlain,
		`{"name":"`+strings.Repeat("x", 65)+`"}`); code != http.StatusBadRequest {
		t.Fatalf("over-long node name: want 400 got %d", code)
	}

	// send-file addressed by the reported node name.
	content := "by node name"
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	send := s.requireAuth(s.meshSendFileHandler)
	rec = meshCall(t, send, http.MethodPost,
		"/api/v1/mesh/send-file?to=node-b&name=hello.txt&sha256="+sha, aPlain, content)
	if rec.Code != http.StatusOK {
		t.Fatalf("send-file to=node-b: want 200 got %d %s", rec.Code, rec.Body.String())
	}

	// submit addressed by the reported node name, landing on B.
	submit := s.requireAuth(s.meshNodeSubmitHandler)
	rec = meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"node-b","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit to=node-b: want 200 got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Job meshJob `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Job.ToID != bID {
		t.Fatalf("submit to=node-b resolved to %s, want %s", out.Job.ToID, bID)
	}

	// 404 available list carries both spellings of B.
	rec = meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"不存在","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown target: want 404 got %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "B") || !strings.Contains(body, "node-b") {
		t.Fatalf("404 must list account name and node name: %s", body)
	}
}

// Two nodes reporting the same node name: 409 candidates are
// labelled 账号名/节点名 so the caller can see the collision is on
// the node name, not the account name.
func TestMeshAmbiguousNodeNameLabelsCandidates(t *testing.T) {
	s, _, aPlain, bID, bPlain := meshServer(t)
	c, cPlain, err := s.tokens.Create("C", token.Scopes{Read: true}, []string{s.cfg.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{bPlain, cPlain} {
		if code := postNodeStatus(t, s, plain, `{"name":"dup-node"}`); code != http.StatusOK {
			t.Fatalf("status report: want 200 got %d", code)
		}
	}
	submit := s.requireAuth(s.meshNodeSubmitHandler)
	rec := meshCall(t, submit, http.MethodPost, "/api/v1/mesh/submit", aPlain,
		`{"to":"dup-node","kind":"task","title":"hi"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("ambiguous node name: want 409 got %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"账号名 B / 节点名 dup-node（…" + bID[len(bID)-6:] + "）",
		"账号名 C / 节点名 dup-node（…" + c.ID[len(c.ID)-6:] + "）",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("409 must label candidate %q: %s", want, body)
		}
	}
}

// send-file to a disabled account by account_id says the account
// is disabled — a different fix from flipping the file-transfer
// switch, so the wording must not blame the switch.
func TestMeshSendFileDisabledAccountWording(t *testing.T) {
	s, _, aPlain, bID, _ := meshServer(t)
	for _, id := range []string{mustID(t, s, aPlain), bID} {
		if err := s.tokens.SetMesh(id, token.MeshPerms{FileTransfer: true}); err != nil {
			t.Fatal(err)
		}
	}
	content := "x"
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	send := s.requireAuth(s.meshSendFileHandler)
	target := "/api/v1/mesh/send-file?to=" + bID + "&name=hello.txt&sha256=" + sha

	if _, err := s.tokens.SetStatus(bID, token.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	rec := meshCall(t, send, http.MethodPost, target, aPlain, content)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("send-file to disabled account: want 403 got %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "账号已停用") ||
		strings.Contains(body, "switch is off") {
		t.Fatalf("disabled wording must name the disabled account, not the switch: %s", body)
	}

	// Re-enabled but switch off: the switch wording, no 停用.
	if _, err := s.tokens.SetStatus(bID, token.StatusActive); err != nil {
		t.Fatal(err)
	}
	if err := s.tokens.SetMesh(bID, token.MeshPerms{}); err != nil {
		t.Fatal(err)
	}
	rec = meshCall(t, send, http.MethodPost, target, aPlain, content)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("send-file switch off: want 403 got %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "switch is off") ||
		strings.Contains(body, "已停用") {
		t.Fatalf("switch-off wording must not claim the account is disabled: %s", body)
	}
}
