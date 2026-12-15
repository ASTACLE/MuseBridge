package token

import (
	"path/filepath"
	"testing"
)

func TestReviewerRoleForcedEmptyAndPublic(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "tokens.json"))
	// Caller passes full scopes + roots: reviewer must still be
	// minted with everything off and no workspace.
	tok, plain, err := s.CreateWithRole("云端独立审查进程",
		Scopes{Search: true, Read: true, Write: true, Exec: true},
		[]string{`D:\Workspace\Muse`}, RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	if tok.EffectiveRole() != RoleReviewer || tok.Scopes.Any() || len(tok.Roots) != 0 {
		t.Fatalf("reviewer widened at create: %+v", tok)
	}
	if tok.Public().Role != RoleReviewer {
		t.Fatalf("public role = %q", tok.Public().Role)
	}
	if tok.AllowsOp(OpExec) || tok.AllowsOp(OpRead) {
		t.Fatal("reviewer must allow no operation")
	}
	got, err := s.Authenticate(plain)
	if err != nil || got.ID != tok.ID {
		t.Fatalf("authenticate reviewer: %v %+v", err, got)
	}
	// Worker default + invalid role.
	w, _, err := s.Create("w", Scopes{Read: true}, []string{`D:\Workspace\Muse`})
	if err != nil || w.EffectiveRole() != RoleWorker || w.Public().Role != RoleWorker {
		t.Fatalf("worker default: %v %+v", err, w)
	}
	if _, _, err := s.CreateWithRole("x", Scopes{}, nil, "admin"); err == nil {
		t.Fatal("invalid role must be refused")
	}
	// Update cannot widen a reviewer.
	up, err := s.Update(tok.ID, "审查者改名", Scopes{Exec: true}, []string{`D:\Workspace\Muse`})
	if err != nil {
		t.Fatal(err)
	}
	if up.Scopes.Any() || len(up.Roots) != 0 || up.Name != "审查者改名" {
		t.Fatalf("reviewer widened at update: %+v", up)
	}
}

func TestCreateOrRotateReviewerSingleLive(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "tokens.json"))
	// A stray second reviewer (e.g. minted via local tokens API)
	// must be disabled by provision rotation: one live reviewer.
	stray, strayPlain, err := s.CreateWithRole("stray", Scopes{}, nil, RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	first, firstPlain, created, err := s.CreateOrRotateReviewer("云端独立审查进程")
	if err != nil || created {
		t.Fatalf("first provision should rotate existing: created=%v err=%v", created, err)
	}
	if first.ID != stray.ID {
		t.Fatalf("rotate must keep identity: %s vs %s", first.ID, stray.ID)
	}
	if _, err := s.Authenticate(strayPlain); err == nil {
		t.Fatal("old reviewer plaintext must die on rotate")
	}
	second, secondPlain, created, err := s.CreateOrRotateReviewer("云端独立审查进程")
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("second provision: created=%v err=%v", created, err)
	}
	if _, err := s.Authenticate(firstPlain); err == nil {
		t.Fatal("previous reviewer plaintext must die on re-provision")
	}
	if _, err := s.Authenticate(secondPlain); err != nil {
		t.Fatalf("new reviewer plaintext must work: %v", err)
	}
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	live := 0
	for _, p := range list {
		if p.Role == RoleReviewer && p.Status == StatusActive {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("live reviewers = %d, want 1", live)
	}
}

func TestReviewerSingleLiveOnCreateAndEnable(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "tokens.json"))
	first, firstPlain, err := s.CreateWithRole("rev-1", Scopes{}, nil, RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	// Minting a second reviewer disables the first: one live.
	second, secondPlain, err := s.CreateWithRole("rev-2", Scopes{}, nil, RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(firstPlain); err == nil {
		t.Fatal("first reviewer must be disabled when a second is minted")
	}
	if _, err := s.Authenticate(secondPlain); err != nil {
		t.Fatalf("second reviewer must be live: %v", err)
	}
	// Re-enabling the first disables the second atomically.
	if _, err := s.SetStatus(first.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(firstPlain); err != nil {
		t.Fatalf("re-enabled reviewer must be live: %v", err)
	}
	if _, err := s.Authenticate(secondPlain); err == nil {
		t.Fatal("enabling one reviewer must disable the other")
	}
	_ = second
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	live := 0
	for _, p := range list {
		if p.Role == RoleReviewer && p.Status == StatusActive {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("live reviewers = %d, want 1", live)
	}
}

func TestReviewerCannotHoldNetworkOrMesh(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "tokens.json"))
	rev, _, err := s.CreateWithRole("rev", Scopes{}, nil, RoleReviewer)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNetworkEnabled(rev.ID, true); err == nil {
		t.Fatal("reviewer must not enable networking")
	}
	if err := s.SetMesh(rev.ID, MeshPerms{Role: MeshRoleFile}.Normalized()); err == nil {
		t.Fatal("reviewer must not hold mesh permissions")
	}
	if err := s.SetVirtualIP(rev.ID, "10.0.0.99"); err == nil {
		t.Fatal("reviewer must not hold a virtual IP")
	}
	if _, err := s.AllocateVirtualIP(rev.ID, nil); err == nil {
		t.Fatal("reviewer must not be allocated a virtual IP")
	}
	// Clearing stays allowed (heals legacy widened state).
	if err := s.SetNetworkEnabled(rev.ID, false); err != nil {
		t.Fatalf("clearing network must stay allowed: %v", err)
	}
	if err := s.SetMesh(rev.ID, MeshPerms{Role: MeshRoleReport}.Normalized()); err != nil {
		t.Fatalf("clearing mesh must stay allowed: %v", err)
	}
	got, err := s.Get(rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NetworkEnabled || got.VirtualIP != "" || !got.Mesh.Empty() {
		t.Fatalf("reviewer widened: %+v", got)
	}
	// Public projection never advertises widened reviewer state,
	// even for a hand-edited record.
	widened := &Token{ID: rev.ID, Role: RoleReviewer, Scopes: Scopes{Exec: true},
		Roots: []string{`D:\x`}, NetworkEnabled: true, VirtualIP: "10.0.0.99",
		Mesh: MeshPerms{Role: MeshRoleExec}.Normalized()}
	pub := widened.Public()
	if pub.Scopes.Any() || len(pub.Roots) != 0 || pub.NetworkEnabled || pub.VirtualIP != "" || !pub.Mesh.Empty() {
		t.Fatalf("reviewer public projection widened: %+v", pub)
	}
}
