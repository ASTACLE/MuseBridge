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
