//go:build windows

package files

import (
	"strings"
	"testing"
)

// These tests use a real Windows path as the configured-root fixture.

func TestGuardResolveInside(t *testing.T) {
	g := NewGuard(NewRoots(`D:\Workspace\Muse`), "")
	abs, err := g.Resolve("muse", `MuseBridge-v03\README.md`)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !strings.HasSuffix(abs, `MuseBridge-v03\README.md`) {
		t.Fatalf("unexpected resolved path %q", abs)
	}
	// Root itself.
	abs, err = g.Resolve("muse", "")
	if err != nil {
		t.Fatalf("Resolve root: %v", err)
	}
	if !strings.EqualFold(abs, `D:\Workspace\Muse`) {
		t.Fatalf("root resolved to %q", abs)
	}
	// ".." that stays inside is fine.
	if _, err := g.Resolve("muse", `MuseBridge-v03\..\MuseBridge-v03`); err != nil {
		t.Fatalf("Resolve dotdot-inside: %v", err)
	}
}

func TestGuardResolveEscape(t *testing.T) {
	g := NewGuard(NewRoots(`D:\Workspace\Muse`), "")
	cases := []string{
		`..\MuseBridge-v03`,
		`MuseBridge-v03\..\..\Windows`,
		`..\..\Windows\System32`,
		`C:\Windows`,
		`\Windows`,
		`D:\Workspace\MuseBridge-v03`,
	}
	for _, rel := range cases {
		if _, err := g.Resolve("muse", rel); err == nil {
			t.Fatalf("Resolve(%q) should have failed", rel)
		}
	}
	if _, err := g.Resolve("nope", "x"); err == nil {
		t.Fatal("unknown root should have failed")
	}
	if _, err := g.Resolve("muse", "a\x00b"); err == nil {
		t.Fatal("NUL path should have failed")
	}
}

func TestGuardWriteProtected(t *testing.T) {
	g := NewGuard(NewRoots(`D:\Workspace\Muse`), `D:\Workspace\Muse\MuseBridge-v03`)
	abs, err := g.Resolve("muse", `MuseBridge-v03\evil.txt`)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := g.CheckWrite(abs); err == nil {
		t.Fatal("write into the program directory should be refused")
	}
	abs, err = g.Resolve("muse", `other\ok.txt`)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := g.CheckWrite(abs); err != nil {
		t.Fatalf("write outside the program directory should pass: %v", err)
	}
}
