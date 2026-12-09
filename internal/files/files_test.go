package files

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// These tests run on the PC (Windows paths); they are not expected to
// pass on a Linux VM where D:\Workspace\Muse does not exist.

func TestGuardResolveInside(t *testing.T) {
	g := NewGuard(DefaultRoots(), "")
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
	g := NewGuard(DefaultRoots(), "")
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
	g := NewGuard(DefaultRoots(), `D:\Workspace\Muse\MuseBridge-v03`)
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

func TestParseList(t *testing.T) {
	text := "[FILE] a.txt\n[DIR] sub\n[FILE] b.go                          228 B\n[DIR] empty                            \n"
	entries := ParseList(text)
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(entries))
	}
	if entries[0].Name != "a.txt" || entries[0].Type != "file" {
		t.Fatalf("entry 0 = %+v", entries[0])
	}
	if entries[1].Type != "dir" {
		t.Fatalf("entry 1 = %+v", entries[1])
	}
	if entries[2].Size != 228 {
		t.Fatalf("entry 2 size = %d, want 228", entries[2].Size)
	}
}

func TestMatchName(t *testing.T) {
	// Plain fragment: case-insensitive substring on the name.
	for _, f := range []string{"main.go", "MAIN", "ain.g"} {
		if !matchName("cmd/musebridge/main.go", f) {
			t.Fatalf("matchName should match %q", f)
		}
	}
	if matchName("cmd/musebridge/main.go", "other") {
		t.Fatal("matchName should not match 'other'")
	}
	// Glob: **/*.go matches a .go file at any depth.
	if !matchName("cmd/musebridge/main.go", "**/*.go") {
		t.Fatal("**/*.go should match main.go")
	}
	if matchName("cmd/musebridge/main.go", "**/*.txt") {
		t.Fatal("**/*.txt should not match main.go")
	}
	// Glob against the full relative path.
	if !matchName("cmd/musebridge/main.go", "cmd/musebridge/*.go") {
		t.Fatal("cmd/musebridge/*.go should match")
	}
	if matchName("cmd/musebridge/main.go", "web/*.go") {
		t.Fatal("web/*.go should not match")
	}
	// A directory matches by its own name.
	if !matchName("internal/gateway", "gateway") {
		t.Fatal("dir name should match")
	}
}

func TestLooksBinary(t *testing.T) {
	if looksBinary([]byte("plain text\n")) {
		t.Fatal("plain text should not look binary")
	}
	if looksBinary([]byte("中文 ABC")) {
		t.Fatal("UTF-8 text should not look binary")
	}
	if !looksBinary([]byte("ab\x00cd")) {
		t.Fatal("NUL byte should look binary")
	}
	if !looksBinary([]byte{0xff, 0xfe, 0x41}) {
		t.Fatal("invalid UTF-8 should look binary")
	}
}

func TestIsTextFile(t *testing.T) {
	for _, n := range []string{"a.go", "b.txt", "c.md", "d.json", "e.ps1", "f.py", "LICENSE", "Makefile", "README", ".gitignore", "go.mod"} {
		if !isTextFile(n) {
			t.Fatalf("%q should be a text file", n)
		}
	}
	// The 2026-12-08 backend killer and its neighbours: a Chrome
	// Crashpad .pma, extensionless cache blobs, binaries.
	for _, n := range []string{"a.pma", "b.exe", "c.png", "d.zip", "06755e4a1d4425e97d802e78ece2593b5609da78f3aae2cd524fb0f", "noext", "e.dat", "f.db"} {
		if isTextFile(n) {
			t.Fatalf("%q should NOT be a text file", n)
		}
	}
}

func TestSplitRunes(t *testing.T) {
	// "中文" is 3 bytes per rune; a 4-byte cut must not split a rune.
	b := []byte("ab中文cd")
	parts := splitRunes(b, 4)
	joined := []byte{}
	for _, p := range parts {
		if len(p) > 4 {
			t.Fatalf("chunk too long: %d", len(p))
		}
		joined = append(joined, p...)
	}
	if string(joined) != string(b) {
		t.Fatalf("rejoined = %q, want %q", joined, b)
	}
	for _, p := range parts {
		if !utf8.Valid(p) {
			t.Fatalf("chunk is not valid UTF-8: %q", p)
		}
	}
}

func TestVersion(t *testing.T) {
	if Version([]byte("abc")) != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("SHA-256 mismatch for 'abc'")
	}
}
