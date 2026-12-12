package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Guard: version.txt is the single version source. The binary
// gets it injected by scripts/build.ps1 (Version=="dev" in a
// plain `go build`/`go test`), and web/package.json must match
// it — the three used to drift apart silently (v0.4.34 /
// v0.4.18 / 0.4.27 at once).
func TestVersionSingleSource(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "version.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(raw))
	if want == "" || !strings.HasPrefix(want, "v") {
		t.Fatalf("version.txt malformed: %q", want)
	}
	if Version != "dev" && Version != want {
		t.Fatalf("injected Version %q != version.txt %q", Version, want)
	}
	pkgRaw, err := os.ReadFile(filepath.Join(root, "web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		t.Fatal(err)
	}
	if "v"+pkg.Version != want {
		t.Fatalf("web/package.json version %q != version.txt %q; bump both together", pkg.Version, want)
	}
}
