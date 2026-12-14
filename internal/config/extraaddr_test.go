package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExtraAddrValidation(t *testing.T) {
	cases := map[string]string{
		"10.0.0.1:18080":    "10.0.0.1:18080",
		"192.168.1.5:18080": "192.168.1.5:18080",
		"127.0.0.1:18080":   "127.0.0.1:18080",
		"8.8.8.8:18080":     "",
		"0.0.0.0:18080":     "",
		"10.0.0.1:80":       "",
		"garbage":           "",
		"":                  "",
	}
	for in, want := range cases {
		t.Setenv("MUSEBRIDGE_EXTRA_ADDR", in)
		if got := ExtraAddr(t.TempDir()); got != want {
			t.Errorf("ExtraAddr(%q)=%q want %q", in, got, want)
		}
	}
}

// Machine-specific settings live in config.json (env wins), and
// saving one key must never drop the others: SavePort used to
// rewrite the whole file with only the port.
func TestFileConfigRoundTripAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"),
		[]byte(`{"port":19090,"extra_addr":"10.9.8.7:18080","local_relay_ip":"10.9.8.10","workspace_root":"/srv/work"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSEBRIDGE_EXTRA_ADDR", "")
	t.Setenv("MUSEBRIDGE_WORKSPACE_ROOT", "")
	if got := ExtraAddr(dir); got != "10.9.8.7:18080" {
		t.Fatalf("ExtraAddr from config.json = %q", got)
	}
	if got := WorkspaceRoot(dir); got != "/srv/work" {
		t.Fatalf("WorkspaceRoot from config.json = %q", got)
	}
	// Environment wins over the file.
	t.Setenv("MUSEBRIDGE_EXTRA_ADDR", "192.168.1.5:18080")
	t.Setenv("MUSEBRIDGE_WORKSPACE_ROOT", "/env/work")
	if got := ExtraAddr(dir); got != "192.168.1.5:18080" {
		t.Fatalf("ExtraAddr env precedence = %q", got)
	}
	if got := WorkspaceRoot(dir); got != "/env/work" {
		t.Fatalf("WorkspaceRoot env precedence = %q", got)
	}
	// Saving the port preserves extra_addr/workspace_root/relay.
	if err := SavePort(dir, 19091); err != nil {
		t.Fatal(err)
	}
	f := loadFileConfig(dir)
	if f.Port != 19091 || f.ExtraAddr != "10.9.8.7:18080" ||
		f.LocalRelayIP != "10.9.8.10" || f.WorkspaceRoot != "/srv/work" {
		t.Fatalf("SavePort dropped config keys: %+v", f)
	}
	// Saving the workspace root preserves the port.
	if err := SaveWorkspaceRoot(dir, "/srv/other"); err != nil {
		t.Fatal(err)
	}
	f = loadFileConfig(dir)
	if f.Port != 19091 || f.WorkspaceRoot != "/srv/other" || f.ExtraAddr != "10.9.8.7:18080" {
		t.Fatalf("SaveWorkspaceRoot dropped config keys: %+v", f)
	}
}

// Migration candidate: only when every rooted (active) token's
// FULL roots list agrees after Clean; any difference means
// "configure it explicitly" with a logged reason, never a
// widened common ancestor and never roots[0]-only guessing.
func TestCommonWorkspaceRoot(t *testing.T) {
	cases := []struct {
		in   [][]string
		want string
	}{
		{nil, ""},
		{[][]string{{}, {}}, ""},
		{[][]string{{"/srv/work"}}, "/srv/work"},
		// Full-set disagreement: same first root, extra root on
		// one token — must not migrate (old roots[0] check did).
		{[][]string{{"/srv/work", "/srv/other"}, {"/srv/work"}}, ""},
		{[][]string{{"/srv/work"}, {"/srv/other"}}, ""},
		// Same set, different order: primary root is ambiguous.
		{[][]string{{"/srv/work", "/srv/other"}, {"/srv/other", "/srv/work"}}, ""},
		{[][]string{{}, {"/srv/work"}}, "/srv/work"},
		// Spelling differences Clean erases are agreement.
		{[][]string{{"/srv/work/"}, {"/srv/./work"}}, "/srv/work"},
		{[][]string{{"/srv/work", "/srv/other"}, {"/srv/work/", "/srv/other/"}}, "/srv/work"},
		// Case-insensitive (Windows paths).
		{[][]string{{"/SRV/Work"}, {"/srv/work"}}, "/SRV/Work"},
	}
	for _, c := range cases {
		got, why := CommonWorkspaceRoot(c.in)
		// The product returns the OS-native cleaned path (it is
		// persisted to config.json and handed to the filesystem),
		// so on Windows "/srv/work" comes back as `\srv\work`.
		// The fixtures are spelled Unix-style; compare cleaned
		// forms instead of demanding forward slashes everywhere.
		want := c.want
		if want != "" {
			want = filepath.Clean(want)
		}
		if got != want {
			t.Errorf("CommonWorkspaceRoot(%v) = %q want %q", c.in, got, want)
		}
		if c.want == "" && why == "" {
			t.Errorf("CommonWorkspaceRoot(%v) failed without a reason for the log", c.in)
		}
		if c.want != "" && why != "" {
			t.Errorf("CommonWorkspaceRoot(%v) succeeded with reason %q", c.in, why)
		}
	}
}
