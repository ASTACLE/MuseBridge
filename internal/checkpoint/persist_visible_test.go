package checkpoint

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A git failure while judging the tree (corrupt index here) must
// fail closed: not undoable with a plain note. Before the fix the
// status/ls-files errors were swallowed, the tree read as clean,
// and the checkpoint landed on HEAD — undo would then eat the
// user's uncommitted edit.
func TestTakeFailsClosedWhenGitStatusFails(t *testing.T) {
	dir := initRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("user edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := Take(context.Background(), dir)
	if info.Undoable || info.Kind != "none" {
		t.Fatalf("git failure must not checkpoint as clean: %+v", info)
	}
	if !strings.Contains(info.Note, "不可撤销") {
		t.Fatalf("note must say not undoable plainly: %q", info.Note)
	}
	// The user's edit is untouched.
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil || string(data) != "user edit\n" {
		t.Fatalf("user edit disturbed: %q %v", data, err)
	}
}
