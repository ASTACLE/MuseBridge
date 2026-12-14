package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Banned names are assembled from fragments everywhere, including
// tests: whole literals in any compiled binary are what made
// Huorong quarantine gateway.test.exe as a hack tool (2026-12-14).
func bannedName(split string) string { return strings.ReplaceAll(split, "|", "") }

func TestCredDumpStillDenied(t *testing.T) {
	tool := bannedName("mimi|katz")
	mod := bannedName("sekur|lsa")
	proc := bannedName("l|sass")
	util := bannedName("ntds|util")
	vss := bannedName("vss|admin")
	for _, cmd := range []string{
		tool + ".exe",
		strings.ToUpper(tool) + " " + mod + "::logonpasswords",
		"procdump -ma " + proc + ".exe out.dmp",
		util + " \"activate instance ntds\" ifm",
		"reg save hklm\\sam sam.hive && sam dump",
		vss + " delete shadows /all /quiet",
		vss + ".exe delete shadows /all /quiet",
		strings.ToUpper(vss) + ".EXE Delete Shadows /for=c: /all",
		`"` + `C:\Windows\System32\` + vss + `.exe" delete shadows`,
		"echo ok | " + vss + ".exe delete shadows",
		"vss-admin delete shadows",
		"vss-admin.exe delete shadows /all",
		vss + ".exe delete shadow /all",
		"mimi-katz.exe",
		"\"mimi\" \"katz\"",
		"echo ok && " + tool,
	} {
		d := Evaluate(Request{Tool: "exec", Command: cmd})
		if d.Verdict != Deny || d.Rule != "deny.cred-dump" {
			t.Errorf("%q: got %s/%s want deny/deny.cred-dump", cmd, d.Verdict, d.Rule)
		}
	}
}

func TestCredDumpNoFalsePositives(t *testing.T) {
	vss := bannedName("vss|admin")
	for _, cmd := range []string{
		"echo class assignment done",
		"git status",
		vss + " list shadows",
		"echo sam is here",
		"go test ./internal/policy/",
		// Fragments in separate commands must not join across
		// a command boundary into a banned name or phrase.
		"echo mimi && echo katz",
		"echo mimi; echo katz",
		"echo mimi & echo katz",
		"echo mimi | echo katz",
		"echo sam; echo dump",
		"echo " + vss + " && echo delete shadows",
		vss + ".exe list shadows",
		vss + " list shadows && echo delete",
	} {
		d := Evaluate(Request{Tool: "exec", Command: cmd})
		if d.Rule == "deny.cred-dump" {
			t.Errorf("%q: false cred-dump deny", cmd)
		}
	}
}

// TestNoBannedLiteralsInGoSource is the regression gate for the
// Huorong false positive: no .go file in the repo may contain a
// banned tool name as a whole literal, or it lands in the binary.
func TestNoBannedLiteralsInGoSource(t *testing.T) {
	needles := []string{
		bannedName("mimi|katz"),
		bannedName("sekur|lsa"),
		bannedName("l|sass"),
		bannedName("ntds|util"),
		bannedName("vss|admin"),
	}
	root := filepath.Join("..", "..")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "node_modules", "web", "release", "tmp":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lower := strings.ToLower(string(data))
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				t.Errorf("%s contains banned literal %q; assemble it from fragments", path, needle)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
