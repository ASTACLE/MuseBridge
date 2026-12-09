package checkpoint

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	// The PC's global git may have core.autocrlf=true, which would
	// rewrite restored files to CRLF and break byte comparisons.
	run("config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
	return dir
}

func TestCheckpointCleanSummaryAndUndo(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	info := Take(ctx, dir)
	if !info.Undoable || info.Kind != "commit" {
		t.Fatalf("clean checkpoint wrong: %+v", info)
	}
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("fresh\n"), 0o644)
	changes, err := Summary(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("want 2 changes, got %+v", changes)
	}
	if err := Undo(ctx, info); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "one\n" {
		t.Fatalf("undo did not restore: %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("undo should remove task-created untracked file")
	}
}

func TestCheckpointDirtyPreservesUserChanges(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	// User's pre-existing uncommitted work + untracked file.
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("user edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("mine\n"), 0o644)
	info := Take(ctx, dir)
	if !info.Undoable || info.Kind != "stash" {
		t.Fatalf("dirty checkpoint wrong: %+v", info)
	}
	// Taking the checkpoint must not move the user's files.
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "user edit\n" {
		t.Fatalf("checkpoint moved user changes: %q", data)
	}
	// Task overwrites and adds files; undo returns to user state.
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("task edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "task.txt"), []byte("task\n"), 0o644)
	if err := Undo(ctx, info); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "user edit\n" {
		t.Fatalf("undo lost user edit: %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "mine.txt")); err != nil {
		t.Fatal("undo deleted pre-existing untracked file")
	}
	if _, err := os.Stat(filepath.Join(dir, "task.txt")); !os.IsNotExist(err) {
		t.Fatal("undo should remove task-created file")
	}
}

func TestCheckpointNonGitNotUndoable(t *testing.T) {
	info := Take(context.Background(), t.TempDir())
	if info.Undoable || info.Kind != "none" || info.Note == "" {
		t.Fatalf("non-git must be plainly not undoable: %+v", info)
	}
}
