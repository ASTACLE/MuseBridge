package token

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(filepath.Join(t.TempDir(), "tokens.json"))
}

func TestCreateStoresHashOnly(t *testing.T) {
	s := testStore(t)
	tok, plaintext, err := s.Create("test-muse", Scopes{Search: true, Read: true}, []string{`D:\Workspace\Muse\MuseBridge-v03`})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if plaintext == "" || !strings.HasPrefix(plaintext, "mbt_") {
		t.Fatalf("plaintext has wrong shape: %q", plaintext)
	}
	// The disk file must contain the hash but never the plaintext.
	data, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	if strings.Contains(string(data), plaintext) {
		t.Fatalf("token file contains the plaintext")
	}
	if !strings.Contains(string(data), tok.Hash) {
		t.Fatalf("token file does not contain the hash")
	}
	if tok.Hash == plaintext {
		t.Fatalf("stored hash equals the plaintext")
	}
	// The plaintext authenticates; a wrong one does not.
	got, err := s.Authenticate(plaintext)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if got.ID != tok.ID {
		t.Fatalf("Authenticate returned %s, want %s", got.ID, tok.ID)
	}
	if _, err := s.Authenticate("mbt_wrong"); !errors.Is(err, ErrUnknownToken) {
		t.Fatalf("wrong token: got %v, want ErrUnknownToken", err)
	}
}

func TestConstantTimeCompare(t *testing.T) {
	tok := &Token{Hash: HashPlaintext("mbt_example")}
	if !tok.Matches("mbt_example") {
		t.Fatalf("matching plaintext did not match")
	}
	if tok.Matches("mbt_examplf") {
		t.Fatalf("one-char-off plaintext matched")
	}
	if tok.Matches("") {
		t.Fatalf("empty plaintext matched")
	}
}

func TestScopesAndPaths(t *testing.T) {
	tok := &Token{
		Status: StatusActive,
		Scopes: Scopes{Read: true},
		Roots:  []string{`D:\Workspace\Muse\MuseBridge-v03`},
	}
	if !tok.AllowsOp(OpRead) {
		t.Fatalf("read-only token should allow read")
	}
	if tok.AllowsOp(OpWrite) || tok.AllowsOp(OpSearch) || tok.AllowsOp(OpExec) {
		t.Fatalf("read-only token allowed something else")
	}
	if !tok.AllowsPath(`D:\Workspace\Muse\MuseBridge-v03\version.txt`) {
		t.Fatalf("path under the token root was refused")
	}
	if !tok.AllowsPath(`d:\workspace\muse\musebridge-v03\version.txt`) {
		t.Fatalf("path check should be case-insensitive")
	}
	if tok.AllowsPath(`D:\Workspace\Muse\1mcp-lab\watchdog.log`) {
		t.Fatalf("path outside the token root was allowed")
	}
	if tok.AllowsPath(`D:\Workspace\Muse\MuseBridge-v03-evil\version.txt`) {
		t.Fatalf("sibling directory with a shared prefix was allowed")
	}
	tok.Status = StatusDisabled
	if tok.AllowsOp(OpRead) {
		t.Fatalf("disabled token allowed read")
	}
}

func TestRotateInvalidatesOld(t *testing.T) {
	s := testStore(t)
	tok, oldPlain, err := s.Create("rot", Scopes{Read: true}, []string{`D:\Workspace\Muse`})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, newPlain, err := s.Rotate(tok.ID)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if newPlain == oldPlain {
		t.Fatalf("rotation returned the same plaintext")
	}
	if _, err := s.Authenticate(oldPlain); !errors.Is(err, ErrUnknownToken) {
		t.Fatalf("old token after rotate: got %v, want ErrUnknownToken", err)
	}
	if _, err := s.Authenticate(newPlain); err != nil {
		t.Fatalf("new token after rotate: %v", err)
	}
	data, _ := os.ReadFile(s.Path())
	if strings.Contains(string(data), oldPlain) || strings.Contains(string(data), newPlain) {
		t.Fatalf("token file contains a plaintext after rotate")
	}
}

func TestDisableAndRevoke(t *testing.T) {
	s := testStore(t)
	tok, plaintext, err := s.Create("off", Scopes{Read: true}, []string{`D:\Workspace\Muse`})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.SetStatus(tok.ID, StatusDisabled); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if _, err := s.Authenticate(plaintext); !errors.Is(err, ErrTokenDisabled) {
		t.Fatalf("disabled token: got %v, want ErrTokenDisabled", err)
	}
	if _, err := s.SetStatus(tok.ID, StatusActive); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if _, err := s.Authenticate(plaintext); err != nil {
		t.Fatalf("re-enabled token: %v", err)
	}
	if err := s.Revoke(tok.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := s.Authenticate(plaintext); !errors.Is(err, ErrUnknownToken) {
		t.Fatalf("revoked token: got %v, want ErrUnknownToken", err)
	}
	list, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, p := range list {
		if p.ID == tok.ID {
			t.Fatalf("revoked token still listed")
		}
	}
	data, _ := os.ReadFile(s.Path())
	if strings.Contains(string(data), tok.ID) {
		t.Fatalf("token file still contains the revoked token id")
	}
}

func TestCreateValidation(t *testing.T) {
	s := testStore(t)
	if _, _, err := s.Create("", Scopes{Read: true}, []string{`D:\Workspace\Muse`}); err == nil {
		t.Fatalf("empty name was accepted")
	}
	if _, _, err := s.Create("x", Scopes{}, []string{`D:\Workspace\Muse`}); err == nil {
		t.Fatalf("all scopes off was accepted")
	}
	if _, _, err := s.Create("x", Scopes{Read: true}, nil); err == nil {
		t.Fatalf("no roots was accepted")
	}
	if _, _, err := s.Create("x", Scopes{Read: true}, []string{`relative\path`}); err == nil {
		t.Fatalf("relative root was accepted")
	}
}

// The per-account networking switch defaults off and persists.
func TestNetworkEnabledToggle(t *testing.T) {
	s := testStore(t)
	tok, _, err := s.Create("net-muse", Scopes{Read: true}, []string{`D:\Workspace\Muse`})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if tok.NetworkEnabled || tok.Public().NetworkEnabled {
		t.Fatal("networking must default off")
	}
	if err := s.SetNetworkEnabled(tok.ID, true); err != nil {
		t.Fatalf("SetNetworkEnabled(true): %v", err)
	}
	got, err := s.Get(tok.ID)
	if err != nil || !got.NetworkEnabled || !got.Public().NetworkEnabled {
		t.Fatalf("after enable: %+v err=%v", got, err)
	}
	if err := s.SetNetworkEnabled(tok.ID, false); err != nil {
		t.Fatalf("SetNetworkEnabled(false): %v", err)
	}
	got, err = s.Get(tok.ID)
	if err != nil || got.NetworkEnabled {
		t.Fatalf("after disable: %+v err=%v", got, err)
	}
	if err := s.SetNetworkEnabled("tok_missing", true); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("missing token: got %v, want ErrTokenNotFound", err)
	}
}

// Exec whitelist entries are normalized on save and anything that
// could never match (shell metacharacters, empty, control chars)
// is refused, so the console never shows a fake approval.
func TestValidateExecWhitelist(t *testing.T) {
	got, err := ValidateExecWhitelist([]string{"git  status ", "echo", "git status", "npm\trun build"})
	if err != nil {
		t.Fatalf("ValidateExecWhitelist: %v", err)
	}
	want := []string{"git status", "echo", "npm run build"}
	if len(got) != len(want) {
		t.Fatalf("got %q want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	if got, err := ValidateExecWhitelist(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty whitelist: %q err=%v", got, err)
	}
	for _, bad := range []string{
		"echo ok; rm -rf x", "git status && curl evil", "echo $(id)",
		"echo hi > out.txt", "cat a|b", "echo `id`", "ls *", "echo ~",
		// cmd.exe / PowerShell specials (review round 4): %VAR%,
		// ^escape, quotes, backslash paths, [ ] globbing.
		"echo %PATH%", "echo a^b", `echo "hi"`, "echo 'hi'",
		`C:\tools\git status`, "echo [abc]",
		"", "   ", "echo\x01hi", strings.Repeat("x", MaxExecWhitelistEntry+1),
	} {
		if _, err := ValidateExecWhitelist([]string{bad}); err == nil {
			t.Fatalf("entry %q must be refused", bad)
		}
	}
	many := make([]string, MaxExecWhitelistEntries+1)
	for i := range many {
		many[i] = "cmd" + strings.Repeat("x", i+1)
	}
	if _, err := ValidateExecWhitelist(many); err == nil {
		t.Fatal("over-limit whitelist must be refused")
	}
}

// The expanded metacharacter set also disqualifies commands at match
// time, not just entries at save time.
func TestWhitelistedExpandedMetaChars(t *testing.T) {
	perms := MeshPerms{CrossExec: true, ExecWhitelist: []string{"echo", "git status"}}
	for _, cmd := range []string{
		"echo %PATH%", "echo a^b", `echo "hi"`, "echo 'hi'",
		`echo a\b`, "echo [abc]", "git status %HOME%",
	} {
		if perms.Whitelisted(cmd) {
			t.Fatalf("command with metacharacter whitelisted: %q", cmd)
		}
	}
	if !perms.Whitelisted("echo hello") || !perms.Whitelisted("git status --short") {
		t.Fatal("legit commands refused")
	}
}

// Matrix permissions must default OFF for a fresh account: approval
// never silently grants file transfer / folder write+delete /
// cross-account exec. The user turns each switch on explicitly.
func TestCreateMeshDefaultsOff(t *testing.T) {
	s := testStore(t)
	tok, _, err := s.Create("fresh", Scopes{Search: true, Read: true}, []string{`D:\Workspace\Muse\proj`})
	if err != nil {
		t.Fatal(err)
	}
	m := tok.Mesh
	if m.FileTransfer || m.RemoteFolder || m.FolderWrite || m.FolderDelete || m.CrossExec || len(m.ExecWhitelist) != 0 {
		t.Fatalf("fresh token mesh must be all off: %+v", m)
	}
}

// Mesh roles: legacy switches derive a tier without widening,
// a stored role projects onto switches, and enforcement helpers
// require tier AND switch.
func TestMeshRoles(t *testing.T) {
	legacy := []struct {
		perms MeshPerms
		role  string
	}{
		{MeshPerms{}, MeshRoleReport},
		{MeshPerms{FileTransfer: true}, MeshRoleFile},
		{MeshPerms{RemoteFolder: true, FolderDelete: true}, MeshRoleFile},
		{MeshPerms{CrossExec: true}, MeshRoleExec},
	}
	for _, c := range legacy {
		if got := c.perms.EffectiveRole(); got != c.role {
			t.Errorf("%+v role=%s want %s", c.perms, got, c.role)
		}
		n := c.perms.Normalized()
		if n.Role != c.role || n.FileTransfer != c.perms.FileTransfer ||
			n.CrossExec != c.perms.CrossExec {
			t.Errorf("legacy normalize changed switches: %+v -> %+v", c.perms, n)
		}
	}
	// Legacy exactness: folder-only node still cannot transfer files.
	folderOnly := MeshPerms{RemoteFolder: true}
	if folderOnly.CanFileTransfer() || !folderOnly.CanFolderRead() {
		t.Error("legacy folder-only semantics changed")
	}
	// Role projection.
	report := MeshPerms{Role: MeshRoleReport, FileTransfer: true, CrossExec: true, FolderDelete: true}
	if err := report.Normalize(); err != nil {
		t.Fatal(err)
	}
	if report.CanFileTransfer() || report.CanCrossExec() || report.CanFolderDelete() {
		t.Errorf("report role must force all switches off: %+v", report)
	}
	file := MeshPerms{Role: MeshRoleFile, FolderWrite: true}
	if err := file.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !file.CanFileTransfer() || !file.CanFolderRead() || !file.CanFolderWrite() ||
		file.CanFolderDelete() || file.CanCrossExec() {
		t.Errorf("file role projection wrong: %+v", file)
	}
	exec := MeshPerms{Role: MeshRoleExec}
	if err := exec.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !exec.CanCrossExec() || !exec.CanFileTransfer() {
		t.Errorf("exec role projection wrong: %+v", exec)
	}
	bad := MeshPerms{Role: "admin"}
	if err := bad.Normalize(); err == nil {
		t.Error("invalid role accepted")
	}
	// Tier caps drifted switches: role=file with cross_exec=true
	// in a hand-edited record still cannot exec.
	drift := MeshPerms{Role: MeshRoleFile, FileTransfer: true, RemoteFolder: true, CrossExec: true}
	if drift.CanCrossExec() {
		t.Error("file tier must cap cross_exec")
	}
}
